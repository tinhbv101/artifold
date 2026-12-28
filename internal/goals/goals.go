// Package goals keeps the goals of a quarter: their key results, where each number comes from, who may see it and how it went.
package goals

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// Limits of one goal, of one author in a quarter and of one answer to a reader.
const (
	MaxTitle    = 200
	MaxNote     = 2000
	MaxUnit     = 20
	MaxResults  = 10
	MaxOwn      = 200
	MaxAhead    = 4
	MaxCheckIns = 500
	MaxListed   = 200
	MaxShown    = 100
	Reopening   = 24 * time.Hour

	readAgain = time.Minute
)

// Path is the app path of the list of goals.
const Path = notify.GoalsPath

// How a goal is going, as a check-in says.
const (
	OnTrack  = "on_track"
	AtRisk   = "at_risk"
	OffTrack = "off_track"
)

// Statuses are the answers a check-in may give.
var Statuses = []string{OnTrack, AtRisk, OffTrack}

// Why a bound result shows no number: its place holds none or one too large; the page is of another kind; the cell with its
// row, column and tab, the summed column, the view or what the view filters by is gone; or the access of the person who
// bound it has ended. Only Slow leaves a number, the last one that could be read.
const (
	Empty      = "none"
	TooLarge   = "too_large"
	Unreadable = "unreadable"
	CellGone   = "cell_gone"
	ColumnGone = "column_gone"
	ViewGone   = "view_gone"
	FilterGone = "filter_gone"
	Stopped    = "stopped"
	Slow       = "slow"
)

const (
	undecided = iota
	kept
	stopped
)

// ErrStale refuses a change made from an older version of the goal.
var ErrStale = errors.New("the goal has changed since it was read")

// Live reads live pages with the access of a user.
type Live interface {
	View(ctx context.Context, userID int64, pageID, kind string) (live.View, error)
}

// Deps are what the service needs. Quarters and days follow the time zone of Now. Push sends notes that are already stored.
type Deps struct {
	DB         *sql.DB
	Pages      *pages.Service
	Live       Live
	Notify     *notify.Store
	AdminEmail string
	Now        func() time.Time
	Audit      func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	Push       func([]notify.Note)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Quarter is the running quarter.
func (s *Service) Quarter() string { return quarterOf(s.d.Now()) }

// Person is a member of the team.
type Person struct {
	ID          int64
	Name, Email string
}

// Point is the number a result had at the end of a day.
type Point struct {
	Day   string  `json:"day"`
	Value float64 `json:"value"`
}

// Result is a key result as one reader may see it. Bound says that the number comes from a page Binder chose; PageID,
// PageTitle and Place are empty when the reader cannot open that page. State says why a bound result has no number. Kept
// says that the quarter ended with this number, which no longer depends on the page or on Binder.
type Result struct {
	ID            string
	Title, Unit   string
	Start, Target float64
	Value         *float64
	Bound         bool
	State         string
	Binder        string
	PageID        string
	PageTitle     string
	Place         Place
	ReadAt        time.Time
	Points        []Point
	CanUnbind     bool
	Kept          bool

	goalID  string
	binder  int64
	boundTo int64
	bind    string
	readAt  int64
	triedAt int64
	kept    int
	opens   bool
	shown   bool
}

// Percent is how far the result has come; nil when its number cannot be shown.
func (r Result) Percent() *int {
	p, _ := progress([]Result{r})
	return p
}

// CheckIn is what the owner said about a goal at one moment.
type CheckIn struct {
	Status, Note, Author string
	At                   time.Time
}

// Goal is a goal as one reader may see it. Progress is the mean of the results that have a number, nil when none has;
// LeftOut counts the others. CheckIns is filled only by Get, the newest first. A goal whose quarter is Past is Closed unless
// it was reopened, until ReopenedUntil.
type Goal struct {
	ID            string
	Title, Note   string
	Quarter       string
	WorkspaceID   int64
	WorkspaceName string
	Owner         Person
	Author        string
	Results       []Result
	Progress      *int
	LeftOut       int
	Latest        *CheckIn
	CheckIns      []CheckIn
	MoreCheckIns  bool
	Past          bool
	Closed        bool
	ReopenedUntil time.Time
	CanReopen     bool
	CanEdit       bool
	CanDelete     bool
	Version       int64
	authorID      int64
}

// Path is the app path of the goal.
func (g Goal) Path() string { return Path + "/" + g.ID }

// Querier is the database or a transaction on it.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const (
	isMember    = `(m.email = ?2 OR m.email IN (SELECT email FROM allowed_emails)) AND m.id NOT IN (SELECT user_id FROM guest_users)`
	visible     = `EXISTS (SELECT 1 FROM users m WHERE m.id = ?1 AND ` + isMember + `) AND EXISTS (SELECT 1 FROM goal_access a WHERE a.goal_id = g.id AND a.user_id = ?1)`
	binderOpens = `(EXISTS (SELECT 1 FROM users m WHERE m.id = r.bound_by AND ` + isMember + `)
		AND EXISTS (SELECT 1 FROM goal_access a WHERE a.goal_id = g.id AND a.user_id = r.bound_by)
		AND r.bound_to IN (0, COALESCE(g.workspace_id, 0))
		AND EXISTS (SELECT 1 FROM pages p JOIN page_access a ON a.page_id = p.id WHERE p.id = r.page_id AND p.deleted_at IS NULL AND a.user_id = r.bound_by))`
	selectGoals = `SELECT g.id, g.title, g.note, g.quarter, COALESCE(g.workspace_id, 0), COALESCE(w.name, ''),
			COALESCE(g.owner_id, 0), COALESCE(NULLIF(o.name, ''), o.email, ''), COALESCE(o.email, ''), COALESCE(g.author_id, 0), COALESCE(NULLIF(u.name, ''), u.email, ''), g.version, g.reopened
		FROM goals g LEFT JOIN workspaces w ON w.id = g.workspace_id LEFT JOIN users o ON o.id = g.owner_id LEFT JOIN users u ON u.id = g.author_id WHERE ` + visible
	selectResults = `SELECT r.id, r.goal_id, r.title, r.unit, r.start, r.target, r.value, r.bound, COALESCE(r.page_id, ''), r.place, COALESCE(r.bound_by, 0),
			COALESCE(NULLIF(b.name, ''), (SELECT m.email FROM users m WHERE m.id = r.bound_by AND ` + isMember + `), ''), r.bound_to, r.bind, r.state, r.read_at, r.tried_at, r.kept, g.quarter, ` + binderOpens + `
		FROM goal_results r JOIN goals g ON g.id = r.goal_id LEFT JOIN users b ON b.id = r.bound_by WHERE ?1 = ?1 AND `
)

func (s *Service) load(ctx context.Context, q Querier, u auth.User, where string, args ...any) ([]Goal, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	out, err := s.readGoals(ctx, q, u, where, args)
	if err != nil || len(out) == 0 {
		return out, err
	}
	at, ids := map[string]int{}, make([]string, len(out))
	for i, g := range out {
		at[g.ID], ids[i] = i, g.ID
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	results, err := s.readResults(ctx, q, `r.goal_id IN (SELECT value FROM json_each(?3)) ORDER BY r.pos, r.id`, string(list))
	if err != nil {
		return nil, err
	}
	for _, r := range results {
		g := &out[at[r.goalID]]
		r.CanUnbind = r.Bound && (g.CanEdit || r.binder == u.ID && !g.Past)
		g.Results = append(g.Results, r)
	}
	for i := range out {
		out[i].Progress, out[i].LeftOut = progress(out[i].Results)
	}
	return out, nil
}

func (s *Service) readGoals(ctx context.Context, q Querier, u auth.User, where string, args []any) ([]Goal, error) {
	rows, err := q.QueryContext(ctx, selectGoals+where, append([]any{u.ID, s.d.AdminEmail}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.d.Now()
	out := []Goal{}
	for rows.Next() {
		var g Goal
		var reopened int64
		if err := rows.Scan(&g.ID, &g.Title, &g.Note, &g.Quarter, &g.WorkspaceID, &g.WorkspaceName, &g.Owner.ID, &g.Owner.Name, &g.Owner.Email, &g.authorID, &g.Author, &g.Version, &reopened); err != nil {
			return nil, err
		}
		g.Past = g.Quarter < quarterOf(now)
		if g.Closed = g.Past && now.Unix() >= reopened; g.Past && !g.Closed {
			g.ReopenedUntil = time.Unix(reopened, 0).UTC()
		}
		g.CanDelete = u.IsAdmin || g.authorID == u.ID || g.Owner.ID == u.ID
		g.CanEdit = g.CanDelete && !g.Closed
		g.CanReopen = g.Closed && (u.IsAdmin || g.authorID == u.ID)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Service) readResults(ctx context.Context, q Querier, where string, args ...any) ([]Result, error) {
	rows, err := q.QueryContext(ctx, selectResults+where, append([]any{0, s.d.AdminEmail}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.Quarter()
	var out []Result
	for rows.Next() {
		var r Result
		var place, quarter string
		if err := rows.Scan(&r.ID, &r.goalID, &r.Title, &r.Unit, &r.Start, &r.Target, &r.Value, &r.Bound, &r.PageID, &place, &r.binder, &r.Binder, &r.boundTo, &r.bind, &r.State, &r.readAt, &r.triedAt, &r.kept, &quarter, &r.opens); err != nil {
			return nil, err
		}
		if r.Bound {
			if err := json.Unmarshal([]byte(place), &r.Place); err != nil {
				return nil, err
			}
			r.ReadAt = time.Unix(r.readAt, 0).UTC()
			over := quarter < now && r.kept == kept
			r.Kept = over && r.Value != nil
			if r.shown = over || r.opens && r.kept != stopped; !r.shown {
				r.Value, r.State, r.ReadAt = nil, Stopped, time.Time{}
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) titles(ctx context.Context, u auth.User, list []Goal) error {
	var ids []string
	for _, g := range list {
		for _, r := range g.Results {
			if r.PageID != "" && !slices.Contains(ids, r.PageID) {
				ids = append(ids, r.PageID)
			}
		}
	}
	open := map[string]string{}
	if len(ids) > 0 {
		var err error
		if open, err = s.d.Pages.VisibleTitles(ctx, u, ids); err != nil {
			return err
		}
	}
	for _, g := range list {
		for i := range g.Results {
			r := &g.Results[i]
			title, ok := open[r.PageID]
			if r.PageTitle = title; !ok {
				r.PageID, r.Place = "", Place{}
			}
		}
	}
	return nil
}

// Query narrows a list to one quarter, the running one when empty, to one workspace, to the goals of the whole team, or to
// those the reader is in charge of.
type Query struct {
	Quarter   string
	Workspace int64
	Team      bool
	Mine      bool
}

// Listing is the goals of a quarter. Partial tells that there are more.
type Listing struct {
	Quarter string
	Goals   []Goal
	Partial bool
}

// List returns the goals of a quarter that u may see, the oldest first.
func (s *Service) List(ctx context.Context, u auth.User, q Query) (Listing, error) {
	out := Listing{Quarter: q.Quarter}
	if out.Quarter == "" {
		out.Quarter = s.Quarter()
	}
	if _, _, ok := Days(out.Quarter); !ok {
		return Listing{}, badQuarter()
	}
	list, err := s.load(ctx, s.d.DB, u, ` AND g.quarter = ?3 AND (?4 = 0 OR g.workspace_id = ?4) AND (NOT ?5 OR g.workspace_id IS NULL) AND (NOT ?6 OR g.owner_id = ?1)
		ORDER BY g.created_at, g.rowid LIMIT ?7`, out.Quarter, q.Workspace, q.Team, q.Mine, MaxListed+1)
	if err != nil {
		return Listing{}, err
	}
	if out.Partial = len(list) > MaxListed; out.Partial {
		list = list[:MaxListed]
	}
	out.Goals = list
	if err := s.latest(ctx, list); err != nil {
		return Listing{}, err
	}
	return out, s.titles(ctx, u, list)
}

const selectCheckIns = `SELECT c.goal_id, c.status, c.note, COALESCE(NULLIF(u.name, ''), u.email, ''), c.at FROM goal_checkins c LEFT JOIN users u ON u.id = c.author_id WHERE `

func (s *Service) checkIns(ctx context.Context, where string, each func(goal string, c CheckIn), args ...any) error {
	rows, err := s.d.DB.QueryContext(ctx, selectCheckIns+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var goal string
		var c CheckIn
		var at int64
		if err := rows.Scan(&goal, &c.Status, &c.Note, &c.Author, &at); err != nil {
			return err
		}
		c.At = time.Unix(at, 0).UTC()
		each(goal, c)
	}
	return rows.Err()
}

func (s *Service) latest(ctx context.Context, list []Goal) error {
	at, ids := map[string]int{}, []string{}
	for i, g := range list {
		at[g.ID], ids = i, append(ids, g.ID)
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return s.checkIns(ctx, `c.id IN (SELECT max(id) FROM goal_checkins WHERE goal_id IN (SELECT value FROM json_each(?)) GROUP BY goal_id)`,
		func(goal string, c CheckIn) { list[at[goal]].Latest = &c }, string(b))
}

func (s *Service) find(ctx context.Context, q Querier, u auth.User, id string) (Goal, error) {
	list, err := s.load(ctx, q, u, ` AND g.id = ?3`, id)
	if err != nil {
		return Goal{}, err
	}
	if len(list) == 0 {
		return Goal{}, pages.ErrNotFound
	}
	return list[0], nil
}

// Get returns a goal with its check-ins and the daily numbers of its results. Numbers taken from pages are read again when
// they are older than a minute, while the quarter is not over.
func (s *Service) Get(ctx context.Context, u auth.User, id string) (Goal, error) {
	g, err := s.find(ctx, s.d.DB, u, id)
	if err != nil {
		return Goal{}, err
	}
	if s.refresh(ctx, g) {
		if g, err = s.find(ctx, s.d.DB, u, id); err != nil {
			return Goal{}, err
		}
	}
	if err := s.points(ctx, &g); err != nil {
		return Goal{}, err
	}
	if err := s.checkIns(ctx, `c.goal_id = ? ORDER BY c.id DESC LIMIT ?`, func(_ string, c CheckIn) { g.CheckIns = append(g.CheckIns, c) }, id, MaxShown+1); err != nil {
		return Goal{}, err
	}
	if g.MoreCheckIns = len(g.CheckIns) > MaxShown; g.MoreCheckIns {
		g.CheckIns = g.CheckIns[:MaxShown]
	}
	if len(g.CheckIns) > 0 {
		g.Latest = &g.CheckIns[0]
	}
	return g, s.titles(ctx, u, []Goal{g})
}

func (s *Service) points(ctx context.Context, g *Goal) error {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT p.result_id, p.day, p.value FROM goal_points p JOIN goal_results r ON r.id = p.result_id WHERE r.goal_id = ? ORDER BY p.day`, g.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p Point
		if err := rows.Scan(&id, &p.Day, &p.Value); err != nil {
			return err
		}
		if i := slices.IndexFunc(g.Results, func(r Result) bool { return r.ID == id && (!r.Bound || r.shown) }); i >= 0 {
			g.Results[i].Points = append(g.Results[i].Points, p)
		}
	}
	return rows.Err()
}

// People lists the members of the team, any of whom may be in charge of a goal they can see.
func (s *Service) People(ctx context.Context, u auth.User) ([]Person, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	return s.persons(ctx, `?1 = ?1 ORDER BY 2, 3`, u.ID)
}

func (s *Service) persons(ctx context.Context, where string, arg any) ([]Person, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email FROM users m WHERE `+isMember+` AND `+where, arg, s.d.AdminEmail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) personID(ctx context.Context, email string) (int64, error) {
	found, err := s.persons(ctx, `m.email = ?1`, auth.NormalizeEmail(email))
	if err != nil {
		return 0, err
	}
	if len(found) == 0 {
		return 0, i18n.Wrap(pages.ErrInvalid, "không có thành viên nào dùng email {0}", strings.TrimSpace(email))
	}
	return found[0].ID, nil
}

func badQuarter() error { return i18n.Wrap(pages.ErrInvalid, "quý phải viết dạng 2027-Q1") }

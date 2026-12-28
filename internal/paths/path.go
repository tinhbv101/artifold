// Package paths keeps reading paths: ordered lists of pages that people are asked to read or to pass as a quiz.
package paths

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

// Limits of a path, of one list, and of the notices one person sends in 24 hours: in all, and to the same person.
const (
	MaxTitle  = 200
	MaxNote   = 2000
	MaxSteps  = 50
	MaxLeads  = 10
	MaxPeople = 500
	MaxOwn    = 200
	MaxListed = 200
	MaxAhead  = 366

	MaxTold       = 1000
	MaxSamePerson = 10
)

// Step is a page of a path as its reader may see it. While they cannot open the page, whatever the reason, only ID is
// set. Marked means that only a passed quiz finishes the step; Ticked and Done are the reader's own.
type Step struct {
	ID                        string
	Open                      bool
	PageID, Title, Kind, Note string
	Quiz, Marked              bool
	Ticked, Done              bool
	at, since                 int64
}

func (s Step) shownFrom(day int64) bool { return s.Done && s.at >= max(s.since, day) }

// Person is someone a path names.
type Person struct {
	ID          int64
	Name, Email string
}

// Progress is how far a person is, counted over the steps that both they and the reader can open. Left names what is not
// done yet, Blocked the steps the reader can open and the person cannot. What the person did before they were assigned, before
// the step was added or became a quiz step, or before an administrator named the reader, counts as not done until the person shows it with ShowEarlier.
type Progress struct {
	Person
	Due           string
	Overdue       bool
	Done, Total   int
	Left, Blocked []string
}

// Path is a reading path as its reader may see it. Mine, Due, Done and Total are about the reader, over the steps they can
// open; Locked counts the others, and Hidden the done steps that someone who sees everyone's progress sees as not done
// yet. Author and Leads are only named to people on the path and to those who may change it,
// and People is only filled by Get for the author and those in charge.
type Path struct {
	ID, Title, Note     string
	WorkspaceID         int64
	WorkspaceName       string
	Author              string
	Leads               []Person
	Steps               []Step
	StepCount           int
	Version             int64
	CanEdit, CanManage  bool
	CanLead, CanDelete  bool
	Mine, Overdue       bool
	Due                 string
	Done, Total, Locked int
	Hidden              []Step
	People              []Progress
	authorID            int64
	lead, watch         sql.NullInt64
}

// PathOf is the app path of the reading path id.
func PathOf(id string) string { return notify.ReadingPath(id) }

// Path is the app path of p.
func (p Path) Path() string { return PathOf(p.ID) }

// Deps are what the service needs. Now also gives the time zone that days are meant in. Push sends notes that are already
// stored.
type Deps struct {
	DB         *sql.DB
	Pages      *pages.Service
	Events     *teamevents.Service
	Notify     *notify.Store
	AdminEmail string
	Now        func() time.Time
	Audit      func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	Push       func([]notify.Note)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Today is the current day of the service's clock.
func (s *Service) Today() string { return s.d.Now().Format(time.DateOnly) }

const (
	isMember    = `(m.email = ?2 OR m.email IN (SELECT email FROM allowed_emails)) AND m.id NOT IN (SELECT user_id FROM guest_users)`
	selectPaths = `SELECT p.id, p.title, p.note, COALESCE(p.workspace_id, 0), COALESCE(w.name, ''), COALESCE(p.author_id, 0), COALESCE(NULLIF(a.name, ''), a.email, ''), p.version,
		(SELECT count(*) FROM path_steps s WHERE s.path_id = p.id), mine.user_id IS NOT NULL, COALESCE(mine.due, ''),
		(SELECT l.since FROM path_leads l WHERE l.path_id = p.id AND l.user_id = ?1), (SELECT max(l.since) FROM path_leads l WHERE l.path_id = p.id AND l.user_id <> ?1)
	FROM paths p LEFT JOIN workspaces w ON w.id = p.workspace_id LEFT JOIN users a ON a.id = p.author_id
		LEFT JOIN path_people mine ON mine.path_id = p.id AND mine.user_id = ?1
	WHERE EXISTS (SELECT 1 FROM users m WHERE m.id = ?1 AND ` + isMember + `) AND EXISTS (SELECT 1 FROM path_access x WHERE x.path_id = p.id AND x.user_id = ?1) `
	byDue = `ORDER BY mine.user_id IS NULL, COALESCE(mine.due, '') = '', mine.due, p.title COLLATE NOCASE, p.id LIMIT ?3`
)

func list[T any](ids []T) string {
	b, err := json.Marshal(append([]T{}, ids...))
	if err != nil {
		panic(err)
	}
	return string(b)
}

func rowsOf[T any](ctx context.Context, q teamevents.Querier, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) load(ctx context.Context, q teamevents.Querier, u auth.User, where string, args ...any) ([]Path, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	return rowsOf(ctx, q, func(rows *sql.Rows) (Path, error) {
		var p Path
		err := rows.Scan(&p.ID, &p.Title, &p.Note, &p.WorkspaceID, &p.WorkspaceName, &p.authorID, &p.Author, &p.Version, &p.StepCount, &p.Mine, &p.Due, &p.lead, &p.watch)
		p.CanManage = p.authorID == u.ID || p.lead.Valid
		p.watch.Valid = p.watch.Valid || p.authorID != 0 && p.authorID != u.ID
		p.CanDelete = p.authorID == u.ID || u.IsAdmin
		p.CanLead = p.authorID == u.ID || u.IsAdmin && p.authorID == 0
		p.CanEdit = p.CanManage || u.IsAdmin
		if !p.CanEdit && !p.Mine {
			p.Author = ""
		}
		return p, err
	}, selectPaths+where, append([]any{u.ID, s.d.AdminEmail}, args...)...)
}

type stepState struct {
	path string
	user int64
	Step
}

const openSteps = `WITH st AS MATERIALIZED (SELECT s.id, s.path_id, s.page_id, s.note, s.quiz, s.since, p.title, p.live_kind,
		s.quiz = 1 AND p.live_kind = 'form' AND EXISTS (SELECT 1 FROM form_quizzes z WHERE z.form_id = s.page_id AND z.is_on = 1) AS marked,
		(SELECT r.id FROM read_rounds r WHERE r.page_id = s.page_id AND ` + pages.ReadStands + `) AS round
		FROM path_steps s JOIN pages p ON p.id = s.page_id WHERE p.deleted_at IS NULL AND s.path_id IN (SELECT value FROM json_each(?2))),
	can AS MATERIALIZED (SELECT DISTINCT a.page_id, a.user_id FROM page_access a
		WHERE a.page_id IN (SELECT page_id FROM st) AND a.user_id IN (SELECT value FROM json_each(?1)))
	SELECT st.path_id, can.user_id, st.id, st.page_id, st.title, st.live_kind, st.note, st.quiz, st.marked,
		COALESCE((SELECT t.at FROM path_ticks t WHERE t.step_id = st.id AND t.user_id = can.user_id AND st.marked = 0), 0),
		COALESCE((SELECT c.confirmed_at FROM read_recipients c WHERE c.round_id = st.round AND c.user_id = can.user_id AND st.marked = 0), 0),
		COALESCE((SELECT max(z.created_at) FROM form_quiz_results z WHERE z.user_id = can.user_id AND z.form_id = st.page_id AND z.status = ?3 AND st.quiz = 1), 0),
		COALESCE((SELECT h.at FROM path_shown h WHERE h.step_id = st.id AND h.user_id = can.user_id), 0), max(st.since, COALESCE(x.since, 0))
	FROM st CROSS JOIN can ON can.page_id = st.page_id LEFT JOIN path_people x ON x.path_id = st.path_id AND x.user_id = can.user_id`

func openTo(ctx context.Context, q teamevents.Querier, users []int64, paths []string) (map[int64]map[string]Step, error) {
	found, err := rowsOf(ctx, q, func(rows *sql.Rows) (stepState, error) {
		x := stepState{Step: Step{Open: true}}
		var ticked, confirmed, passed, shown int64
		err := rows.Scan(&x.path, &x.user, &x.ID, &x.PageID, &x.Title, &x.Kind, &x.Note, &x.Quiz, &x.Marked, &ticked, &confirmed, &passed, &shown, &x.since)
		x.Ticked, x.Done, x.at = ticked > 0, max(ticked, confirmed, passed) > 0, max(ticked, confirmed, passed, shown)
		return x, err
	}, openSteps, list(users), list(paths), form.ResultPassed)
	out := make(map[int64]map[string]Step, len(users))
	for _, x := range found {
		if out[x.user] == nil {
			out[x.user] = map[string]Step{}
		}
		out[x.user][x.ID] = x.Step
	}
	return out, err
}

func (s *Service) fill(ctx context.Context, q teamevents.Querier, u auth.User, found []Path) error {
	ids := make([]string, len(found))
	at := map[string]int{}
	for i, p := range found {
		ids[i], at[p.ID] = p.ID, i
	}
	open, err := openTo(ctx, q, []int64{u.ID}, ids)
	if err != nil {
		return err
	}
	steps, err := rowsOf(ctx, q, func(rows *sql.Rows) (x stepState, err error) { return x, rows.Scan(&x.path, &x.ID) },
		`SELECT path_id, id FROM path_steps WHERE path_id IN (SELECT value FROM json_each(?)) ORDER BY path_id, pos, id`, list(ids))
	if err != nil {
		return err
	}
	for _, x := range steps {
		p := &found[at[x.path]]
		step, ok := open[u.ID][x.ID]
		if !ok {
			step = Step{ID: x.ID}
			p.Locked++
		}
		if !p.Mine {
			step.Ticked, step.Done = false, false
		}
		p.Steps = append(p.Steps, step)
		if p.Mine && ok {
			p.Total++
			if step.Done {
				p.Done++
			}
			if step.Done && p.watch.Valid && !step.shownFrom(p.watch.Int64) {
				p.Hidden = append(p.Hidden, step)
			}
		}
	}
	for i := range found {
		p := &found[i]
		p.Overdue = p.Due != "" && p.Due < s.Today() && p.Done < p.Total
	}
	return nil
}

func (s *Service) one(ctx context.Context, q teamevents.Querier, u auth.User, id string) (Path, error) {
	found, err := s.load(ctx, q, u, `AND p.id = ?3`, id)
	if err == nil && len(found) == 0 {
		err = pages.ErrNotFound
	}
	if err == nil {
		err = s.fill(ctx, q, u, found)
	}
	if err != nil {
		return Path{}, err
	}
	return found[0], nil
}

// List returns the paths u can see, their own ones first and those with the nearest day at the top, without steps or
// people. More tells that there are others after the last one.
func (s *Service) List(ctx context.Context, u auth.User) (out []Path, more bool, err error) {
	if out, err = s.load(ctx, s.d.DB, u, byDue, MaxListed+1); err != nil {
		return nil, false, err
	}
	if more = len(out) > MaxListed; more {
		out = out[:MaxListed]
	}
	mine := slices.IndexFunc(out, func(p Path) bool { return !p.Mine })
	if mine < 0 {
		mine = len(out)
	}
	if err := s.fill(ctx, s.d.DB, u, out[:mine]); err != nil {
		return nil, false, err
	}
	for i := range out {
		out[i].Steps = nil
	}
	return out, more, nil
}

func scanPerson(rows *sql.Rows) (p Person, err error) {
	return p, rows.Scan(&p.ID, &p.Name, &p.Email)
}

// Get returns a path with its steps, and for the author and those in charge with everyone's progress.
func (s *Service) Get(ctx context.Context, u auth.User, id string) (Path, error) {
	p, err := s.one(ctx, s.d.DB, u, id)
	if err != nil {
		return Path{}, err
	}
	if p.CanEdit || p.Mine {
		if p.Leads, err = rowsOf(ctx, s.d.DB, scanPerson, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email FROM path_leads l JOIN users m ON m.id = l.user_id WHERE l.path_id = ? ORDER BY 2, 3`, id); err != nil {
			return Path{}, err
		}
	}
	if p.CanManage {
		p.People, err = s.progress(ctx, p)
	}
	return p, err
}

func (s *Service) progress(ctx context.Context, p Path) ([]Progress, error) {
	out, err := rowsOf(ctx, s.d.DB, func(rows *sql.Rows) (x Progress, err error) {
		return x, rows.Scan(&x.ID, &x.Name, &x.Email, &x.Due)
	}, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email, x.due FROM path_people x JOIN users m ON m.id = x.user_id WHERE x.path_id = ? ORDER BY 2 COLLATE NOCASE, 3`, p.ID)
	if err != nil || len(out) == 0 {
		return []Progress{}, err
	}
	ids := make([]int64, len(out))
	for i, x := range out {
		ids[i] = x.ID
	}
	open, err := openTo(ctx, s.d.DB, ids, []string{p.ID})
	if err != nil {
		return nil, err
	}
	for i := range out {
		x := &out[i]
		for _, seen := range p.Steps {
			if !seen.Open {
				continue
			}
			step, ok := open[x.ID][seen.ID]
			if !ok {
				x.Blocked = append(x.Blocked, seen.Title)
				continue
			}
			if x.Total++; step.shownFrom(p.lead.Int64) {
				x.Done++
			} else {
				x.Left = append(x.Left, seen.Title)
			}
		}
		x.Overdue = x.Due != "" && x.Due < s.Today() && x.Done < x.Total
	}
	return out, nil
}

// Bar is what a page shows someone who is on a path with it. Prev and Next are the nearest steps they can open.
type Bar struct {
	Path       Path
	Step       Step
	Prev, Next *Step
	Others     []Path
}

// OnPage returns the bar of the page for u, or nil when none of their paths has it. When several have it, prefer names the
// one to show; otherwise it is the one with the nearest day.
func (s *Service) OnPage(ctx context.Context, u auth.User, page, prefer string) (*Bar, error) {
	ids, err := rowsOf(ctx, s.d.DB, func(rows *sql.Rows) (id string, err error) { return id, rows.Scan(&id) },
		`SELECT x.path_id FROM path_people x JOIN path_steps s ON s.path_id = x.path_id WHERE x.user_id = ? AND s.page_id = ?`, u.ID, page)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	found, err := s.load(ctx, s.d.DB, u, `AND mine.user_id IS NOT NULL AND p.id IN (SELECT value FROM json_each(?4)) `+byDue, MaxListed, list(ids))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	if err := s.fill(ctx, s.d.DB, u, found); err != nil {
		return nil, err
	}
	at := max(0, slices.IndexFunc(found, func(p Path) bool { return p.ID == prefer }))
	b := &Bar{Path: found[at], Others: slices.Delete(slices.Clone(found), at, at+1)}
	here := slices.IndexFunc(b.Path.Steps, func(x Step) bool { return x.Open && x.PageID == page })
	if here < 0 {
		return nil, nil
	}
	b.Step = b.Path.Steps[here]
	for i := range b.Path.Steps {
		x := &b.Path.Steps[i]
		switch {
		case !x.Open || i == here:
		case i < here:
			b.Prev = x
		case b.Next == nil:
			b.Next = x
		}
	}
	return b, nil
}

// Unfinished lists the paths of u that have a step they can open and have not done. More tells that there are others.
func (s *Service) Unfinished(ctx context.Context, u auth.User) ([]Path, bool, error) {
	if u.External {
		return nil, false, nil
	}
	found, err := s.load(ctx, s.d.DB, u, `AND mine.user_id IS NOT NULL `+byDue, -1)
	if err == nil {
		err = s.fill(ctx, s.d.DB, u, found)
	}
	found = slices.DeleteFunc(found, func(p Path) bool { return p.Done >= p.Total })
	return found[:min(len(found), MaxListed)], len(found) > MaxListed, err
}

// Members lists who can be chosen for p: the members of the team or of its workspace.
func (s *Service) Members(ctx context.Context, u auth.User, workspace int64) ([]Person, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	return rowsOf(ctx, s.d.DB, scanPerson, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email FROM users m WHERE `+isMember+`
		AND (?3 = 0 OR m.id IN (SELECT user_id FROM workspace_users WHERE workspace_id = ?3)) ORDER BY 2 COLLATE NOCASE, 3`, u.ID, s.d.AdminEmail, workspace)
}

// LastDay is the last day a path can be due when it is assigned today.
func (s *Service) LastDay() string {
	return s.d.Now().AddDate(0, 0, MaxAhead).Format(time.DateOnly)
}

// N is the number of a bar's step on its path, from 1.
func (b *Bar) N() int {
	return 1 + slices.IndexFunc(b.Path.Steps, func(x Step) bool { return x.ID == b.Step.ID })
}

// Package teamevents keeps the events of a team: who sees them, when each one takes place, who comes and who is told.
package teamevents

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// Limits of one event, of one author and of one answer to a reader.
const (
	MaxTitle  = 200
	MaxPlace  = 300
	MaxNote   = 4000
	MaxPeople = 500
	MaxTimes  = 1000
	MaxYears  = 10
	MaxDays   = 31
	MaxOwn    = 1000
	MaxListed = 500
	MaxRange  = 366
)

// What a person answers to an invitation; "" while they have not.
const (
	Yes   = "yes"
	No    = "no"
	Maybe = "maybe"
)

// What a change of a repeating event reaches.
const (
	One       = "one"
	Following = "following"
)

// Reminds are the minutes before the start a reminder may go out; 0 is none.
var Reminds = []int{0, 10, 60, 1440}

// ErrStale refuses a change made from an older version of the event.
var ErrStale = errors.New("the event has changed since it was read")

// Repeat says how an event comes back: Every is "" for once. On holds weekdays (sun to sat) of a weekly event. It ends on
// the day Until or after a number of Times.
type Repeat struct {
	Every string   `json:"every" jsonschema:"daily, weekly, monthly, or empty for once"`
	On    []string `json:"on,omitempty" jsonschema:"for weekly: sun, mon, tue, wed, thu, fri, sat; the weekday of the start when left out"`
	Until string   `json:"until,omitempty" jsonschema:"the last day it may fall on, YYYY-MM-DD"`
	Times int      `json:"times,omitempty" jsonschema:"how many times in all, instead of until"`
}

// Person is someone who takes part in an event.
type Person struct {
	ID     int64  `json:"-"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Answer string `json:"answer"`
}

// Event is one occurrence of an event as a given reader may see it. Day names the occurrence: the day it was planned for,
// which stays when it is moved. A whole-day event has Start and End at midnight UTC of its days, the end not included.
// FromDay and ToDay are its days in the time zone of the Query, or in the event's own from Get. The page fields are empty when the reader cannot open the page.
type Event struct {
	ID            string
	Day           string
	Title         string
	Place         string
	Note          string
	Start, End    time.Time
	FromDay       string
	ToDay         string
	AllDay        bool
	Moved         bool
	Zone          string
	Repeat        Repeat
	Remind        int
	Private       bool
	WorkspaceID   int64
	WorkspaceName string
	PageID        string
	PageTitle     string
	Author        string
	CanEdit       bool
	Invited       bool
	Answer        string
	People        []Person
	Version       int64
	authorID      int64
	remindAt      int64
	rule          *rule
}

// Link is the place as a web address; "" when it is anything but an http or https one.
func (e Event) Link() string {
	u, err := url.Parse(e.Place)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || strings.ContainsFunc(e.Place, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsGraphic(r) }) {
		return ""
	}
	return u.String()
}

// Remaining counts the days planned from this occurrence on, itself included.
func (e Event) Remaining() int {
	n := 0
	for d := parseDay(e.Day); !d.After(e.rule.last); d = d.AddDate(0, 0, 1) {
		if e.rule.occursOn(d) {
			n++
		}
	}
	return n
}

// Planned is the occurrence as the series has it, before it was moved.
func (e Event) Planned() Event { return e.at(e.rule.planned(parseDay(e.Day)), e.rule.loc) }

// First reports whether this is the first day of the event, so that a change from here on is a change of all of it.
func (e Event) First() bool { return e.Day == e.rule.first.Format(time.DateOnly) }

func (e Event) at(s slot, viewer *time.Location) Event {
	e.Day, e.Start, e.End, e.Moved = s.day, s.start.UTC(), s.end.UTC(), s.moved
	e.FromDay, e.ToDay = s.civil(viewer)
	return e
}

func parseDay(s string) time.Time {
	d, _ := time.Parse(time.DateOnly, s)
	return d
}

// Deps are what the service needs. Push sends notes that are already stored; Audit never gets a private event.
type Deps struct {
	DB         *sql.DB
	Pages      *pages.Service
	Notify     *notify.Store
	AdminEmail string
	Now        func() time.Time
	Audit      func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	Push       func([]notify.Note)
}

type Service struct {
	d      Deps
	pushes pushLimit
}

func New(d Deps) *Service { return &Service{d: d} }

// Now is the service's clock.
func (s *Service) Now() time.Time { return s.d.Now() }

// Querier is the database or a transaction on it.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const (
	isMember = `(m.email = ?2 OR m.email IN (SELECT email FROM allowed_emails)) AND m.id NOT IN (SELECT user_id FROM guest_users)`
	visible  = `EXISTS (SELECT 1 FROM users m WHERE m.id = ?1 AND ` + isMember + `)
		AND EXISTS (SELECT 1 FROM team_event_access a WHERE a.event_id = e.id AND a.user_id = ?1)`
	pageOpen     = `EXISTS (SELECT 1 FROM pages g JOIN page_access a ON a.page_id = g.id WHERE g.id = e.page_id AND g.deleted_at IS NULL AND a.user_id = ?1)`
	selectEvents = `SELECT e.id, e.clock, e.close, e.title, e.place, e.note, e.private, COALESCE(e.workspace_id, 0), COALESCE(w.name, ''), COALESCE(e.page_id, ''),
			COALESCE(e.author_id, 0), COALESCE(NULLIF(u.name, ''), u.email, ''), e.all_day, e.zone, e.start_at, e.end_at,
			e.repeat, e.weekdays, e.month_day, e.until_day, e.times, e.last_day, e.remind, COALESCE(e.remind_at, 0), e.version,
			p.user_id IS NOT NULL, COALESCE(p.answer, '')
		FROM team_events e LEFT JOIN workspaces w ON w.id = e.workspace_id LEFT JOIN users u ON u.id = e.author_id
			LEFT JOIN team_event_people p ON p.event_id = e.id AND p.user_id = ?1 `
)

func (s *Service) load(ctx context.Context, q Querier, u auth.User, where string, args ...any) ([]Event, error) {
	if u.External {
		return nil, nil
	}
	return s.read(ctx, q, u, `WHERE `+visible+where, append([]any{u.ID, s.d.AdminEmail}, args...))
}

func (s *Service) read(ctx context.Context, q Querier, u auth.User, where string, args []any) ([]Event, error) {
	rows, err := q.QueryContext(ctx, selectEvents+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	zones := map[string]*time.Location{}
	for rows.Next() {
		var e Event
		var start, end, clock, closing int64
		var last string
		r := &rule{}
		if err := rows.Scan(&e.ID, &clock, &closing, &e.Title, &e.Place, &e.Note, &e.Private, &e.WorkspaceID, &e.WorkspaceName, &e.PageID, &e.authorID, &e.Author,
			&e.AllDay, &e.Zone, &start, &end, &r.every, &r.weekdays, &r.monthDay, &e.Repeat.Until, &e.Repeat.Times, &last, &e.Remind, &e.remindAt, &e.Version,
			&e.Invited, &e.Answer); err != nil {
			log.Printf("team event %s left out: %v", e.ID, err)
			continue
		}
		loc := zones[e.Zone]
		if loc == nil {
			var ok bool
			if loc, ok = Zone(e.Zone); !ok {
				log.Printf("team event %s left out: unknown time zone %q", e.ID, e.Zone)
				continue
			}
			zones[e.Zone] = loc
		}
		r.set(time.Unix(start, 0), time.Unix(end, 0), e.AllDay, loc)
		r.clock, r.close, r.last = time.Duration(clock)*time.Second, time.Duration(closing)*time.Second, parseDay(last)
		e.Repeat.Every, e.Repeat.On, e.rule = r.every, weekdayNames(r.weekdays), r
		e.CanEdit = u.IsAdmin || e.authorID == u.ID
		out = append(out, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return out, loadChanges(ctx, q, out)
}

func loadChanges(ctx context.Context, q Querier, list []Event) error {
	rules := map[string]*rule{}
	var ids []string
	for _, e := range list {
		if e.rule.every != "" {
			rules[e.ID], ids = e.rule, append(ids, e.ID)
			e.rule.changes = map[string]change{}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `SELECT event_id, day, COALESCE(start_at, 0), COALESCE(end_at, 0), start_at IS NULL
		FROM team_event_changes WHERE event_id IN (SELECT value FROM json_each(?))`, string(b))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, day string
		var start, end int64
		var c change
		if err := rows.Scan(&id, &day, &start, &end, &c.cancelled); err != nil {
			log.Printf("change of team event %s left out: %v", id, err)
			continue
		}
		c.start, c.end = time.Unix(start, 0).UTC(), time.Unix(end, 0).UTC()
		rules[id].changes[day] = c
	}
	return rows.Err()
}

// Query asks for the occurrences on the days From to To of the time zone Zone. Page keeps the events linked to one page.
// Mine keeps what the reader takes part in and did not decline; SkipDeclined only drops what they declined.
type Query struct {
	From, To     string
	Zone         *time.Location
	Page         string
	Mine         bool
	SkipDeclined bool
}

// List returns the occurrences u may see, the earliest first. More tells that there are others after the last one.
func (s *Service) List(ctx context.Context, u auth.User, q Query) (out []Event, more bool, err error) {
	from, errFrom := time.Parse(time.DateOnly, q.From)
	to, errTo := time.Parse(time.DateOnly, q.To)
	switch {
	case errFrom != nil || errTo != nil || to.Before(from):
		return nil, false, i18n.Wrap(pages.ErrInvalid, "khoảng ngày không hợp lệ, hãy viết ngày dạng YYYY-MM-DD")
	case to.Sub(from) >= MaxRange*day:
		return nil, false, i18n.Wrap(pages.ErrInvalid, "mỗi lần chỉ xem được tối đa {0} ngày", MaxRange)
	}
	viewer := cmp.Or(q.Zone, time.UTC)
	list, err := s.load(ctx, s.d.DB, u, ` AND e.seen_to >= ?3 AND e.seen_from <= ?4 AND (?5 = '' OR e.page_id = ?5 AND `+pageOpen+`) AND (NOT ?6 OR p.user_id IS NOT NULL) AND (NOT ?7 OR COALESCE(p.answer, '') <> 'no')`,
		from.Add(-2*day).Unix(), to.Add(3*day).Unix(), q.Page, q.Mine, q.Mine || q.SkipDeclined)
	if err != nil {
		return nil, false, err
	}
	out, more = earliest(list, MaxListed, viewer, func(e Event) []slot {
		return e.rule.between(from, to, func(s slot) bool { return s.inDays(from, to, viewer) })
	})
	return out, more, s.titles(ctx, u, out)
}

func earliest(list []Event, limit int, viewer *time.Location, slots func(Event) []slot) (out []Event, more bool) {
	cut := func() {
		slices.SortFunc(out, func(a, b Event) int {
			return cmp.Or(cmp.Compare(a.FromDay, b.FromDay), -compareBool(a.AllDay, b.AllDay), a.Start.Compare(b.Start), cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
		})
		if len(out) > limit {
			out, more = out[:limit], true
		}
	}
	out = []Event{}
	for _, e := range list {
		for _, s := range slots(e) {
			out = append(out, e.at(s, viewer))
		}
		if len(out) > 4*limit {
			cut()
		}
	}
	cut()
	return out, more
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func (s *Service) titles(ctx context.Context, u auth.User, list []Event) error {
	var ids []string
	for _, e := range list {
		if e.PageID != "" && !slices.Contains(ids, e.PageID) {
			ids = append(ids, e.PageID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	titles, err := s.d.Pages.VisibleTitles(ctx, u, ids)
	if err != nil {
		return err
	}
	for i := range list {
		title, open := titles[list[i].PageID]
		if list[i].PageTitle = title; !open {
			list[i].PageID = ""
		}
	}
	return nil
}

// Get returns the occurrence of an event planned for day with its people. Without a day it is the next one, or the last
// one once all are over.
func (s *Service) Get(ctx context.Context, u auth.User, id, day string) (Event, error) {
	list, err := s.load(ctx, s.d.DB, u, ` AND e.id = ?3`, id)
	if err != nil {
		return Event{}, err
	}
	if len(list) == 0 {
		return Event{}, pages.ErrNotFound
	}
	e, ok := list[0].on(day, s.d.Now())
	if !ok {
		return Event{}, pages.ErrNotFound
	}
	if e.People, err = s.people(ctx, e.ID); err != nil {
		return Event{}, err
	}
	one := []Event{e}
	err = s.titles(ctx, u, one)
	return one[0], err
}

func (e Event) on(day string, now time.Time) (Event, bool) {
	r := e.rule
	if day != "" {
		d, err := time.Parse(time.DateOnly, day)
		if err != nil {
			return Event{}, false
		}
		s, ok := r.slot(d)
		return e.at(s, r.loc), ok
	}
	s, ok := r.upcoming(now)
	if !ok {
		all := r.between(r.first, r.last, func(slot) bool { return true })
		if len(all) == 0 {
			return Event{}, false
		}
		s = all[len(all)-1]
	}
	return e.at(s, r.loc), true
}

func (s *Service) people(ctx context.Context, id string) ([]Person, error) {
	return s.persons(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email, p.answer FROM team_event_people p JOIN users m ON m.id = p.user_id
		JOIN team_event_access a ON a.event_id = p.event_id AND a.user_id = p.user_id
		WHERE p.event_id = ?1 AND `+isMember+` ORDER BY 2, 3`, id)
}

// People lists the members of the team, whom anyone may invite.
func (s *Service) People(ctx context.Context, u auth.User) ([]Person, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	return s.persons(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email, '' FROM users m WHERE m.id <> ?1 AND `+isMember+` ORDER BY 2, 3`, u.ID)
}

func (s *Service) persons(ctx context.Context, query string, first any) ([]Person, error) {
	rows, err := s.d.DB.QueryContext(ctx, query, first, s.d.AdminEmail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &p.Answer); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// IDs finds members by e-mail. An address that is not a member's is refused, whoever it belongs to.
func (s *Service) IDs(ctx context.Context, emails []string) ([]int64, error) {
	out := make([]int64, 0, len(emails))
	for _, email := range emails {
		found, err := s.persons(ctx, `SELECT m.id, m.name, m.email, '' FROM users m WHERE m.email = ?1 AND `+isMember, auth.NormalizeEmail(email))
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, i18n.Wrap(pages.ErrInvalid, "không mời được {0}: địa chỉ này không phải của thành viên nào", strings.TrimSpace(email))
		}
		out = append(out, found[0].ID)
	}
	return out, nil
}

// Eligible keeps the people of ids who are members now and, unless workspace is 0, belong to that workspace.
func (s *Service) Eligible(ctx context.Context, q Querier, workspace int64, ids []int64) ([]int64, error) {
	b, err := json.Marshal(append([]int64{}, ids...))
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT m.id FROM users m WHERE m.id IN (SELECT value FROM json_each(?1)) AND `+isMember+`
		AND (?3 = 0 OR m.id IN (SELECT user_id FROM workspace_users WHERE workspace_id = ?3)) ORDER BY m.id`, string(b), s.d.AdminEmail, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Span is a time a person is taken, or with Unknown a time that an event may take which cannot be read. It never says by what.
type Span struct {
	Start, End time.Time
	AllDay     bool
	Unknown    bool
}

// Busy returns when a member takes part in events between two instants at most MaxRange days apart, the earliest first; q
// may be the caller's transaction. An unanswered invitation and a "maybe" count, a declined one does not. Private events
// count too, so the answer is for that person alone or for telling free from taken. Until is where the knowledge ends: to,
// or an earlier instant when there is too much, and then the last span covers all the rest as taken. Spans of events that
// cannot be read come at the end.
func (s *Service) Busy(ctx context.Context, q Querier, userID int64, from, to time.Time) (out []Span, until time.Time, err error) {
	if to.Sub(from) > MaxRange*day {
		return nil, from, i18n.Wrap(pages.ErrInvalid, "mỗi lần chỉ xem được tối đa {0} ngày", MaxRange)
	}
	first, last := from.Add(-2*day).Unix(), to.Add(2*day).Unix()
	list, err := s.load(ctx, q, auth.User{ID: userID}, ` AND p.user_id IS NOT NULL AND p.answer <> 'no' AND e.seen_to >= ?3 AND e.seen_from <= ?4`, first, last)
	if err != nil {
		return nil, from, err
	}
	unknown, err := s.unread(ctx, q, userID, list, first, last)
	if err != nil {
		return nil, from, err
	}
	until = to
	cut := func() {
		slices.SortFunc(out, func(a, b Span) int { return cmp.Or(a.Start.Compare(b.Start), a.End.Compare(b.End)) })
		if len(out) > MaxListed {
			if out[MaxListed].Start.Before(until) {
				until = out[MaxListed].Start
			}
			out = out[:MaxListed]
		}
	}
	for _, e := range list {
		for _, x := range e.rule.between(civilDay(from.UTC()), civilDay(to.UTC()), func(x slot) bool {
			start, end := x.instants(e.rule.loc)
			return start.Before(to) && end.After(from)
		}) {
			start, end := x.instants(e.rule.loc)
			out = append(out, Span{Start: start, End: end, AllDay: e.AllDay})
		}
		if len(out) > 4*MaxListed {
			cut()
		}
	}
	if cut(); until.Before(to) {
		out = append(out, Span{Start: until, End: to})
	}
	for _, x := range unknown {
		if x.Start.Before(to) && x.End.After(from) {
			out = append(out, x)
		}
	}
	return out, until, nil
}

func (s *Service) unread(ctx context.Context, q Querier, userID int64, read []Event, first, last int64) ([]Span, error) {
	ids := make([]string, len(read))
	for i, e := range read {
		ids[i] = e.ID
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT CAST(e.seen_from AS INTEGER), CAST(e.seen_to AS INTEGER) FROM team_event_people p JOIN team_events e ON e.id = p.event_id
		WHERE p.user_id = ?1 AND `+visible+` AND p.answer <> 'no' AND e.seen_to >= ?3 AND e.seen_from <= ?4 AND e.id NOT IN (SELECT value FROM json_each(?5))`,
		userID, s.d.AdminEmail, first, last, string(b))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Span
	for rows.Next() {
		var from, to int64
		if err := rows.Scan(&from, &to); err != nil {
			return nil, err
		}
		out = append(out, Span{Start: time.Unix(from, 0).UTC(), End: time.Unix(to, 0).UTC(), Unknown: true})
	}
	return out, rows.Err()
}

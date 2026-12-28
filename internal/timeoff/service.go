package timeoff

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// Limits of one entry, of one person, of the list of holidays and of one answer to a reader.
const (
	MaxDays     = 366
	MaxOwn      = 300
	MaxHolidays = 300
	MaxName     = 80
	MaxListed   = 500
	MaxRange    = 800

	firstYear = 2000
	lastYear  = 2100
	openEnd   = "9999-12-31"
)

// Path is the app path of the screen with a person's own days.
const Path = notify.TimeOffPath

// PathOf is the app path where an administrator changes someone's days.
func PathOf(person int64) string { return Path + "?person=" + strconv.FormatInt(person, 10) }

// Deps are what the service needs. Push sends notes that are already stored. The day and its halves follow the time zone
// of Now.
type Deps struct {
	DB         *sql.DB
	AdminEmail string
	Now        func() time.Time
	Notify     *notify.Store
	Audit      func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	Push       func([]notify.Note)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Today is the current day of the team.
func (s *Service) Today() string { return s.d.Now().Format(time.DateOnly) }

// Entry is a stretch of days a member is away; Part holds for each of them.
type Entry struct {
	ID       int64
	UserID   int64
	Name     string
	Email    string
	From, To string
	Part     Part
	CanEdit  bool
	// Left tells that the person is no longer in the team; only an administrator gets such an entry.
	Left bool
}

// Holiday is a stretch of whole days off for the team.
type Holiday struct {
	ID       int64
	From, To string
	Name     string
}

// Person is a member, or someone who Left the team and still has days here.
type Person struct {
	ID          int64
	Name, Email string
	Left        bool
}

// Input adds an entry, or changes the one with ID, where an empty field stays as it is. Person is whose days they are, the user's own when 0; a change
// never moves an entry to someone else.
type Input struct {
	ID, Person int64
	From, To   string
	Part       Part
}

// Query narrows a list to days that meet From to To, where an empty end is open, and to one Person.
type Query struct {
	From, To string
	Person   int64
}

// Querier is the database or a transaction on it.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const (
	isMember = `(m.email = ?1 OR m.email IN (SELECT email FROM allowed_emails)) AND m.id NOT IN (SELECT user_id FROM guest_users)`
	nameOf   = `COALESCE(NULLIF(m.name, ''), m.email)`
)

func collect[T any](rows *sql.Rows, err error, scan func(*T) []any) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var x T
		if err := rows.Scan(scan(&x)...); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Service) people(ctx context.Context, q Querier, left bool, where string, args ...any) ([]Person, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, `+nameOf+`, m.email, NOT (`+isMember+`) FROM users m
		WHERE (`+isMember+` OR ?2 AND m.id IN (SELECT user_id FROM time_off))`+where+` ORDER BY 2, 3`, append([]any{s.d.AdminEmail, left}, args...)...)
	return collect(rows, err, func(p *Person) []any { return []any{&p.ID, &p.Name, &p.Email, &p.Left} })
}

func (s *Service) member(ctx context.Context, q Querier, u auth.User) error {
	if u.External {
		return pages.ErrNotFound
	}
	_, err := s.person(ctx, q, u.ID)
	return err
}

func (s *Service) person(ctx context.Context, q Querier, id int64) (Person, error) {
	found, err := s.people(ctx, q, false, ` AND m.id = ?3`, id)
	if err == nil && len(found) == 0 {
		err = pages.ErrNotFound
	}
	if err != nil {
		return Person{}, err
	}
	return found[0], nil
}

// Members lists everyone who may have days here.
func (s *Service) Members(ctx context.Context, u auth.User) ([]Person, error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return nil, err
	}
	return s.people(ctx, s.d.DB, false, "")
}

// People lists whose days u may change: their own, or for an administrator everyone's, with those who left and still have days.
func (s *Service) People(ctx context.Context, u auth.User) ([]Person, error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return nil, err
	}
	return s.people(ctx, s.d.DB, u.IsAdmin, ` AND (?2 OR m.id = ?3)`, u.ID)
}

func (s *Service) entries(ctx context.Context, q Querier, u auth.User, where string, args ...any) ([]Entry, error) {
	rows, err := q.QueryContext(ctx, `SELECT o.id, m.id, `+nameOf+`, m.email, o.from_day, o.to_day, o.part, ?2 OR m.id = ?3, NOT (`+isMember+`) FROM time_off o JOIN users m ON m.id = o.user_id
		WHERE (`+isMember+` OR ?2)`+where, append([]any{s.d.AdminEmail, u.IsAdmin, u.ID}, args...)...)
	return collect(rows, err, func(e *Entry) []any {
		return []any{&e.ID, &e.UserID, &e.Name, &e.Email, &e.From, &e.To, &e.Part, &e.CanEdit, &e.Left}
	})
}

func (q Query) bounds() (from, to string, err error) {
	from, to = q.From, q.To
	for _, day := range []string{from, to} {
		if _, bad := time.Parse(time.DateOnly, day); day != "" && bad != nil {
			return "", "", badDays()
		}
	}
	if to == "" {
		to = openEnd
	}
	if from > to {
		return "", "", badDays()
	}
	return from, to, nil
}

func badDays() error {
	return i18n.Wrap(pages.ErrInvalid, "hãy chọn ngày đầu, và ngày cuối không được trước ngày đầu (ngày viết dạng YYYY-MM-DD)")
}

// List returns the days members are away, the earliest first; an administrator who asks for one Person also gets those of someone who left. More tells that there are others after the last one.
func (s *Service) List(ctx context.Context, u auth.User, q Query) (out []Entry, more bool, err error) {
	from, to, err := q.bounds()
	if err == nil {
		err = s.member(ctx, s.d.DB, u)
	}
	if err != nil {
		return nil, false, err
	}
	out, err = s.entries(ctx, s.d.DB, u, ` AND o.to_day >= ?4 AND o.from_day <= ?5 AND (m.id = ?6 OR ?6 = 0 AND `+isMember+`) ORDER BY o.from_day, o.to_day, 3, o.id LIMIT ?7`, from, to, q.Person, MaxListed+1)
	if len(out) > MaxListed {
		return out[:MaxListed], true, err
	}
	return out, false, err
}

// Holidays returns the team's holidays that meet the days from to to, where an empty end is open.
func (s *Service) Holidays(ctx context.Context, u auth.User, from, to string) ([]Holiday, error) {
	from, to, err := Query{From: from, To: to}.bounds()
	if err == nil {
		err = s.member(ctx, s.d.DB, u)
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.d.DB.QueryContext(ctx, `SELECT id, from_day, to_day, name FROM team_holidays WHERE to_day >= ? AND from_day <= ? ORDER BY from_day, to_day, name`, from, to)
	return collect(rows, err, func(h *Holiday) []any { return []any{&h.ID, &h.From, &h.To, &h.Name} })
}

func (s *Service) span(q Querier, from, to string) (Querier, error) {
	first, errFrom := time.Parse(time.DateOnly, from)
	last, errTo := time.Parse(time.DateOnly, to)
	if errFrom != nil || errTo != nil || last.Before(first) {
		return nil, badDays()
	}
	if last.Sub(first) >= MaxRange*24*time.Hour {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi lần chỉ xem được tối đa {0} ngày", MaxRange)
	}
	if q == nil {
		return s.d.DB, nil
	}
	return q, nil
}

// TeamDays returns the team's holidays between two days, both included, as the days off of anyone. q is as for Away.
func (s *Service) TeamDays(ctx context.Context, q Querier, from, to string) (Days, error) {
	q, err := s.span(q, from, to)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT max(from_day, ?1), min(to_day, ?2) FROM team_holidays WHERE to_day >= ?1 AND from_day <= ?2 ORDER BY 1`, from, to)
	list, err := collect(rows, err, func(h *Holiday) []any { return []any{&h.From, &h.To} })
	out, done := Days{}, ""
	for _, h := range list {
		if h.To > done {
			out.add(max(h.From, done), h.To, Whole)
			done = h.To
		}
	}
	return out, err
}

// Away returns which of these people are away between two days of the team's time zone, both included, and on which halves
// of which days, with the team's holidays counted in. It refuses more than MaxRange days. Whoever is not away at all is
// missing from the answer, as is anyone who is not a member now. For a moment or a day of another time zone use AwayAt.
// q is the transaction to read in, or a plain nil outside one, never a nil *sql.Tx. It does not ask who wants to know: give
// the answer only to members.
func (s *Service) Away(ctx context.Context, q Querier, people []int64, from, to string) (map[int64]Days, error) {
	q, err := s.span(q, from, to)
	if err != nil {
		return nil, err
	}
	team, err := s.TeamDays(ctx, q, from, to)
	if err != nil {
		return nil, err
	}
	ids, err := json.Marshal(append([]int64{}, people...))
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT m.id, COALESCE(max(o.from_day, ?3), ''), COALESCE(min(o.to_day, ?4), ''), COALESCE(o.part, 0) FROM users m
		LEFT JOIN time_off o ON o.user_id = m.id AND o.to_day >= ?3 AND o.from_day <= ?4
		WHERE m.id IN (SELECT value FROM json_each(?2)) AND `+isMember, s.d.AdminEmail, string(ids), from, to)
	list, err := collect(rows, err, func(e *Entry) []any { return []any{&e.UserID, &e.From, &e.To, &e.Part} })
	out := map[int64]Days{}
	for _, e := range list {
		if out[e.UserID] == nil && len(team)+int(e.Part) > 0 {
			out[e.UserID] = maps.Clone(team)
		}
		out[e.UserID].add(e.From, e.To, e.Part)
	}
	return out, err
}

// AwayAt is Away between two instants: a half day counts when the time from start to end touches it in the team's time zone.
func (s *Service) AwayAt(ctx context.Context, q Querier, people []int64, start, end time.Time) (map[int64]Days, error) {
	loc := s.d.Now().Location()
	from, to := start.In(loc).Format(time.DateOnly), end.In(loc).Format(time.DateOnly)
	found, err := s.Away(ctx, q, people, from, max(from, to))
	if err != nil {
		return nil, err
	}
	asked, out := halvesOf(start, end, loc), map[int64]Days{}
	for id, days := range found {
		for day, part := range days {
			if part &= asked[day]; part == 0 {
				continue
			}
			if out[id] == nil {
				out[id] = Days{}
			}
			out[id][day] = part
		}
	}
	return out, nil
}

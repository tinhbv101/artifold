// Package timelog keeps the hours people write down for cards of task boards. Hours are personal: only the person and the
// present owner of the board ever see them, and only the person learns that a clock is running. What was written before an
// administrator handed the board over is sealed: no owner sees it, only the person.
package timelog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/workload"
)

// Limits of one entry in hundredths of an hour, of its note, of one day, of a clock and of one list.
const (
	MinHours  workload.Hours = 25
	MaxHours  workload.Hours = 2400
	MaxNote                  = 300
	MaxPerDay                = 50
	MaxListed                = 500
	MaxClock                 = 12 * time.Hour

	firstDay = "2000-01-01"
	lastDay  = "2100-12-31"
)

// Path is the app path of the screen with a person's own hours.
const Path = "/hours"

// Deps are what the service needs. Days follow the time zone of Now. People names those the owner of a board sees.
type Deps struct {
	DB     *sql.DB
	Live   *live.Server
	People func(ctx context.Context, ids []int64) (map[int64]workload.Person, error)
	Now    func() time.Time
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Today is the current day of the team.
func (s *Service) Today() string { return s.d.Now().Format(time.DateOnly) }

// Entry is time someone spent on a card. Page, Board, Card and Title are empty unless the reader can Open the board now;
// Title is also empty when the card is deleted. ID is empty for the owner of the board, who cannot change it.
type Entry struct {
	ID          string
	Day         string
	Hours       workload.Hours
	Note        string
	Open        bool
	Page, Board string
	Card, Title string

	user int64
	at   int64
}

// Clock is the running clock of a person. Asks tells that it ran too long or too short to be written as it is, so that
// stopping it takes a duration.
type Clock struct {
	ID          string
	Open        bool
	Page, Board string
	Card, Title string
	Started     time.Time
	Ran         workload.Hours
	Asks        bool
}

// Long tells that the clock ran past the limit, not merely too short.
func (c Clock) Long() bool { return c.Asks && c.Ran >= MinHours }

// Week is what a person wrote down from a Monday to a Sunday, the newest first. More tells that Entries was cut; the sums
// always count everything.
type Week struct {
	From, To, Current string
	Days              [7]workload.Hours
	Total             workload.Hours
	Entries           []Entry
	More              bool
	Clock             *Clock
}

// CardLog is what a person wrote down for one card.
type CardLog struct {
	Page, Card, Title string
	Total             workload.Hours
	Entries           []Entry
	More              bool
	Clock             *Clock
}

// PersonLog is what one person wrote down on a board.
type PersonLog struct {
	Person  workload.Person
	Total   workload.Hours
	Entries []Entry
}

// Report is a week of a board by person, for its owner.
type Report struct {
	Page, Title       string
	From, To, Current string
	Total             workload.Hours
	People            []PersonLog
	More              bool
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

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

const (
	isBoard   = `p.deleted_at IS NULL AND p.live_kind = 'tasks'`
	cardOf    = ` LEFT JOIN live_records r ON r.page_id = o.id AND r.coll = 'cards' AND r.id = l.card_id AND r.deleted = 0`
	cardTitle = `COALESCE(json_extract(r.data, '$.title'), '')`
	ownLog    = `SELECT id, page_id, card_id, day, hours, note, created_at FROM time_log WHERE user_id = ?1`
	ownCard   = ownLog + ` AND page_id = ?2 AND card_id = ?3`
	cardSum   = `SELECT COALESCE(sum(hours), 0) FROM time_log WHERE user_id = ?1 AND page_id = ?2 AND card_id = ?3`
	boardLog  = ` FROM pages o LEFT JOIN time_log l ON l.page_id = o.id AND l.sealed = 0 AND l.day BETWEEN ?3 AND ?4`
	boardOf   = ` WHERE o.id = ?1 AND o.owner_id = ?2 AND o.deleted_at IS NULL AND o.live_kind = 'tasks'`
	boardSums = `SELECT o.title, COALESCE(l.user_id, 0), COALESCE(sum(l.hours), 0)` + boardLog + boardOf + ` GROUP BY l.user_id`
	ownClock  = `SELECT id, page_id, card_id, '' AS day, 0 AS hours, '' AS note, started_at AS created_at FROM time_clocks WHERE user_id = ?1`
)

func ownQuery(source string) string {
	return `WITH mine AS MATERIALIZED (` + source + `), open AS MATERIALIZED (SELECT p.id, p.title FROM pages p
			WHERE p.id IN (SELECT page_id FROM mine) AND ` + isBoard + ` AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?1))
		SELECT l.id, l.day, l.hours, l.note, l.created_at, o.id IS NOT NULL, COALESCE(o.id, ''), COALESCE(o.title, ''), CASE WHEN o.id IS NULL THEN '' ELSE l.card_id END, ` + cardTitle + `
		FROM mine l LEFT JOIN open o ON o.id = l.page_id` + cardOf + ` ORDER BY l.day DESC, l.created_at DESC, l.id LIMIT ` + fmt.Sprint(MaxListed+1)
}

func (s *Service) own(ctx context.Context, q querier, u auth.User, source string, args ...any) ([]Entry, bool, error) {
	rows, err := q.QueryContext(ctx, ownQuery(source), append([]any{u.ID}, args...)...)
	out, err := collect(rows, err, func(x *Entry) []any {
		return []any{&x.ID, &x.Day, &x.Hours, &x.Note, &x.at, &x.Open, &x.Page, &x.Board, &x.Card, &x.Title}
	})
	if len(out) > MaxListed {
		return out[:MaxListed], true, err
	}
	return out, false, err
}

func (s *Service) entry(ctx context.Context, q querier, u auth.User, id string) (Entry, error) {
	found, _, err := s.own(ctx, q, u, ownLog+` AND id = ?2`, id)
	if err == nil && len(found) == 0 {
		err = pages.ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	return found[0], nil
}

// Get returns one of the person's own entries.
func (s *Service) Get(ctx context.Context, u auth.User, id string) (Entry, error) {
	if u.External {
		return Entry{}, pages.ErrNotFound
	}
	return s.entry(ctx, s.d.DB, u, id)
}

func (s *Service) clock(ctx context.Context, q querier, u auth.User) (*Clock, error) {
	found, _, err := s.own(ctx, q, u, ownClock)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	x, now := found[0], s.d.Now()
	c := &Clock{ID: x.ID, Open: x.Open, Page: x.Page, Board: x.Board, Card: x.Card, Title: x.Title, Started: time.Unix(x.at, 0).In(now.Location())}
	ran := now.Unix() - x.at
	c.Ran = workload.Hours(max(ran+18, 0) / 36)
	c.Asks = ran > int64(MaxClock/time.Second) || c.Ran < MinHours
	return c, nil
}

// Clock returns the person's running clock, or nil.
func (s *Service) Clock(ctx context.Context, u auth.User) (*Clock, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	return s.clock(ctx, s.d.DB, u)
}

func badDay() error {
	return i18n.Wrap(pages.ErrInvalid, "ngày phải viết dạng YYYY-MM-DD, từ năm 2000")
}

func (s *Service) weekOf(day string) (from, to, current string, err error) {
	monday := func(t time.Time) time.Time { return t.AddDate(0, 0, -(int(t.Weekday())+6)%7) }
	today, err := time.Parse(time.DateOnly, s.Today())
	if err != nil {
		return "", "", "", err
	}
	first := today
	if day != "" {
		if first, err = time.Parse(time.DateOnly, day); err != nil || day < firstDay || day > lastDay {
			return "", "", "", badDay()
		}
	}
	first = monday(first)
	return first.Format(time.DateOnly), first.AddDate(0, 0, 6).Format(time.DateOnly), monday(today).Format(time.DateOnly), nil
}

// Week returns the person's own hours of the week that holds day, this week when it is empty.
func (s *Service) Week(ctx context.Context, u auth.User, day string) (Week, error) {
	if u.External {
		return Week{}, pages.ErrNotFound
	}
	from, to, current, err := s.weekOf(day)
	if err != nil {
		return Week{}, err
	}
	w := Week{From: from, To: to, Current: current}
	rows, err := s.d.DB.QueryContext(ctx, `SELECT day, sum(hours) FROM time_log WHERE user_id = ? AND day BETWEEN ? AND ? GROUP BY day`, u.ID, from, to)
	sums, err := collect(rows, err, func(x *Entry) []any { return []any{&x.Day, &x.Hours} })
	if err != nil {
		return Week{}, err
	}
	for _, x := range sums {
		t, err := time.Parse(time.DateOnly, x.Day)
		if err != nil {
			return Week{}, err
		}
		w.Days[(int(t.Weekday())+6)%7] = x.Hours
		w.Total += x.Hours
	}
	if w.Entries, w.More, err = s.own(ctx, s.d.DB, u, ownLog+` AND day BETWEEN ?2 AND ?3`, from, to); err != nil {
		return Week{}, err
	}
	w.Clock, err = s.clock(ctx, s.d.DB, u)
	return w, err
}

// Card returns what the person wrote down for a card, for whoever may log on it.
func (s *Service) Card(ctx context.Context, u auth.User, page, card string) (CardLog, error) {
	if err := s.seen(ctx, u, page); err != nil {
		return CardLog{}, err
	}
	title, err := s.mayLog(ctx, s.d.DB, u, page, card)
	if err != nil {
		return CardLog{}, err
	}
	c := CardLog{Page: page, Card: card, Title: title}
	if err := s.d.DB.QueryRowContext(ctx, cardSum, u.ID, page, card).Scan(&c.Total); err != nil {
		return CardLog{}, err
	}
	if c.Entries, c.More, err = s.own(ctx, s.d.DB, u, ownCard, page, card); err != nil {
		return CardLog{}, err
	}
	c.Clock, err = s.clock(ctx, s.d.DB, u)
	return c, err
}

// Board returns the hours of everyone on a board in the week that holds day, without those written before an administrator
// gave the board to someone else. Anyone but its present owner gets
// pages.ErrNotFound, an administrator too, whether or not there are hours.
func (s *Service) Board(ctx context.Context, u auth.User, page, day string) (Report, error) {
	if u.External {
		return Report{}, pages.ErrNotFound
	}
	from, to, current, err := s.weekOf(day)
	if err != nil {
		from, to = firstDay, firstDay
	}
	r := Report{Page: page, From: from, To: to, Current: current}
	rows, queryErr := s.d.DB.QueryContext(ctx, boardSums, page, u.ID, from, to)
	sums, queryErr := collect(rows, queryErr, func(x *Entry) []any { return []any{&x.Board, &x.user, &x.Hours} })
	if queryErr != nil {
		return Report{}, queryErr
	}
	if len(sums) == 0 {
		return Report{}, pages.ErrNotFound
	}
	if err != nil {
		return Report{}, err
	}
	rows, err = s.d.DB.QueryContext(ctx, `SELECT l.user_id, l.day, l.hours, l.note, o.id, o.title, l.card_id, `+cardTitle+boardLog+cardOf+boardOf+` AND l.id IS NOT NULL
		ORDER BY l.day DESC, l.created_at DESC, l.id LIMIT ?5`, page, u.ID, from, to, MaxListed+1)
	list, err := collect(rows, err, func(x *Entry) []any {
		x.Open = true
		return []any{&x.user, &x.Day, &x.Hours, &x.Note, &x.Page, &x.Board, &x.Card, &x.Title}
	})
	if err != nil {
		return Report{}, err
	}
	if r.More = len(list) > MaxListed; r.More {
		list = list[:MaxListed]
	}
	r.Title = sums[0].Board
	var ids []int64
	for _, x := range sums {
		if x.user != 0 {
			ids = append(ids, x.user)
		}
	}
	names, err := s.d.People(ctx, ids)
	if err != nil {
		return Report{}, err
	}
	for _, x := range sums {
		if x.user == 0 {
			continue
		}
		p := PersonLog{Person: names[x.user], Total: x.Hours}
		for _, e := range list {
			if e.user == x.user {
				p.Entries = append(p.Entries, e)
			}
		}
		r.People = append(r.People, p)
		r.Total += x.Hours
	}
	slices.SortStableFunc(r.People, func(a, b PersonLog) int {
		return strings.Compare(strings.ToLower(a.Person.Name), strings.ToLower(b.Person.Name))
	})
	return r, nil
}

// seen tells whether the person may open the board now, and makes sure that a new board has its records.
func (s *Service) seen(ctx context.Context, u auth.User, page string) error {
	if u.External {
		return pages.ErrNotFound
	}
	_, _, err := s.d.Live.Visible(ctx, u.ID, page, tasks.Kind.Name)
	if errors.Is(err, live.ErrNotLive) {
		return pages.ErrNotFound
	}
	return err
}

func (s *Service) mayLog(ctx context.Context, q querier, u auth.User, page, card string) (title string, err error) {
	var rank pages.Role
	var assigned bool
	err = q.QueryRowContext(ctx, `SELECT `+cardTitle+`, COALESCE((SELECT max(a.rank) FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?1), 0),
			EXISTS (SELECT 1 FROM json_each(r.data, '$.assignees') WHERE value = ?1)
		FROM pages p JOIN live_records r ON r.page_id = p.id AND r.coll = 'cards' AND r.id = ?3 AND r.deleted = 0
		WHERE p.id = ?2 AND `+isBoard, u.ID, page, card).Scan(&title, &rank, &assigned)
	switch {
	case errors.Is(err, sql.ErrNoRows), err == nil && rank == pages.RoleNone:
		return "", pages.ErrNotFound
	case err != nil:
		return "", err
	case rank < pages.RoleEdit && !assigned:
		return "", pages.ErrForbidden
	}
	return title, nil
}

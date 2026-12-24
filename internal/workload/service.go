// Package workload adds up the estimated hours of open cards per person and week, over the task boards a member can open.
package workload

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const (
	Weeks        = 6
	DefaultHours = 40
	MaxHours     = 168
	// Unassigned is the person filter for cards nobody is assigned to.
	Unassigned = "none"

	maxRecords = 20000
	maxListed  = 100
	maxShift   = 53 * 7
)

// States of a person: a member, a guest, someone who may no longer sign in, or nobody.
const (
	StateMember = "member"
	StateGuest  = "guest"
	StateFormer = "former"
	StateNone   = "none"
)

var stateOrder = []string{StateMember, StateGuest, StateFormer, StateNone}

type Service struct {
	db    *sql.DB
	users *auth.Store
	now   func() time.Time
}

// New builds the service; now's own time zone decides which day and week it is, as for due reminders.
func New(db *sql.DB, users *auth.Store, now func() time.Time) *Service {
	return &Service{db: db, users: users, now: now}
}

// Query chooses what to show; every field may stay empty. Week and Who pick the cell whose cards are listed.
type Query struct {
	From, Board, Person string
	Week                string
	Who                 int64
}

type Board struct{ ID, Title string }

// Person is an assignee; ID 0 stands for cards nobody is assigned to. Limit is meaningful only with HasLimit.
type Person struct {
	ID       int64
	Name     string
	State    string
	Limit    Hours
	HasLimit bool
}

type Cell struct {
	Week                 string
	Hours, Overdue, Over Hours
}

type Row struct {
	Person
	Cells []Cell
}

// Card is an open card of a board the viewer can open.
type Card struct {
	Page, Board       string
	ID, Title         string
	Start, Due        string
	Estimate          Hours
	Assignees         []int64
	NoDue, NoEstimate bool
}

// Item is a card with the hours one person has on it in one week.
type Item struct {
	Card
	Hours   Hours
	Overdue bool
}

type View struct {
	Weeks         []string
	Current       string
	Boards        []Board
	People        []Person
	Rows          []Row
	Picked        *Person
	Items         []Item
	ItemsMore     int
	Unplanned     []Card
	UnplannedMore int
	// Partial says that there were too many cards to read and some boards were left out.
	Partial bool
	// Mine is the viewer's own weekly hours.
	Mine Hours
}

// View adds up the hours of the boards u can open now; a board filter u cannot open gives pages.ErrNotFound.
func (s *Service) View(ctx context.Context, u auth.User, q Query) (View, error) {
	if u.External {
		return View{}, pages.ErrNotFound
	}
	today, _ := dayOf(s.now().Format(tasks.DateLayout))
	weeks := weeksFrom(q.From, monday(today))
	v := View{Current: dateOf(monday(today))}
	for _, w := range weeks {
		v.Weeks = append(v.Weeks, dateOf(w))
	}
	var err error
	if v.Boards, err = s.boards(ctx, u.ID); err != nil {
		return View{}, err
	}
	if q.Board != "" && !slices.ContainsFunc(v.Boards, func(b Board) bool { return b.ID == q.Board }) {
		return View{}, pages.ErrNotFound
	}
	cards, partial, err := s.cards(ctx, u.ID, q.Board)
	if err != nil {
		return View{}, err
	}
	v.Partial = partial
	filtered, _ := strconv.ParseInt(q.Person, 10, 64)
	people, err := s.people(ctx, append(assignees(cards), u.ID, filtered))
	if err != nil {
		return View{}, err
	}
	v.Mine = people[u.ID].Limit
	v.fill(cards, people, weeks, today, q)
	return v, nil
}

func weeksFrom(from string, current int64) []int64 {
	first := current
	if d, ok := dayOf(from); ok && d >= current-maxShift && d <= current+maxShift {
		first = monday(d)
	}
	out := make([]int64, Weeks)
	for i := range out {
		out[i] = first + int64(i)*7
	}
	return out
}

const openBoards = `SELECT p.id FROM pages p JOIN live_stores s ON s.page_id = p.id AND s.kind = p.live_kind
	WHERE p.live_kind = 'tasks' AND p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?)`

func (s *Service) boards(ctx context.Context, uid int64) ([]Board, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title FROM pages WHERE id IN (`+openBoards+`) ORDER BY title, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Board
	for rows.Next() {
		var b Board
		if err := rows.Scan(&b.ID, &b.Title); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// cards reads open cards board by board, whole boards only; access is checked again in the query itself.
func (s *Service) cards(ctx context.Context, uid int64, board string) (out []Card, partial bool, err error) {
	rows, err := s.db.QueryContext(ctx, `WITH mine AS MATERIALIZED (`+openBoards+` AND (? = '' OR p.id = ?))
		SELECT p.id, p.title, r.coll, r.id, r.data FROM mine CROSS JOIN pages p ON p.id = mine.id CROSS JOIN live_records r ON r.page_id = p.id
		WHERE r.coll IN ('cards', 'columns') AND r.deleted = 0 ORDER BY p.id LIMIT ?`, uid, board, board, maxRecords+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	type boardRecords struct {
		Board
		recs []live.Record
	}
	var read []boardRecords
	n := 0
	for rows.Next() {
		var b Board
		var r live.Record
		var data string
		if err := rows.Scan(&b.ID, &b.Title, &r.Coll, &r.ID, &data); err != nil {
			return nil, false, err
		}
		if len(read) == 0 || b.ID != read[len(read)-1].ID {
			read = append(read, boardRecords{Board: b})
		}
		last := &read[len(read)-1]
		if n++; n > maxRecords {
			partial, last.recs = true, nil
			break
		}
		r.Data = json.RawMessage(data)
		last.recs = append(last.recs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	for _, b := range read {
		out = append(out, openCards(b.Board, b.recs)...)
	}
	slices.SortStableFunc(out, func(a, b Card) int { return cmp.Or(strings.Compare(a.Board, b.Board), strings.Compare(a.Page, b.Page)) })
	return out, partial, nil
}

func openCards(page Board, recs []live.Record) []Card {
	b := tasks.Load(recs)
	var out []Card
	for _, col := range b.Columns() {
		if col.IsDone() {
			continue
		}
		for _, c := range b.Cards(col.ID) {
			out = append(out, Card{Page: page.ID, Board: page.Title, ID: c.ID, Title: c.Title, Start: c.Start, Due: c.Due,
				Estimate: toHours(c.Estimate), Assignees: c.Assignees, NoDue: c.Due == "", NoEstimate: c.Estimate == 0})
		}
	}
	return out
}

func assignees(cards []Card) []int64 {
	var ids []int64
	for _, c := range cards {
		ids = append(ids, c.Assignees...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *Service) people(ctx context.Context, ids []int64) (map[int64]Person, error) {
	out := map[int64]Person{0: {State: StateNone}}
	for _, id := range ids {
		if id != 0 {
			out[id] = Person{ID: id, State: StateFormer}
		}
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.name, u.email, COALESCE(w.hours, ?) FROM users u LEFT JOIN weekly_hours w ON w.user_id = u.id
		WHERE u.id IN (SELECT value FROM json_each(?))`, DefaultHours, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	emails := map[int64]string{}
	for rows.Next() {
		p := Person{HasLimit: true}
		var email string
		var hours float64
		if err := rows.Scan(&p.ID, &p.Name, &email, &hours); err != nil {
			return nil, err
		}
		p.Limit = toHours(hours)
		out[p.ID], emails[p.ID] = p, email
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for id, email := range emails {
		member, guest, err := s.users.Admit(ctx, email)
		if err != nil {
			return nil, err
		}
		out[id] = out[id].as(member, guest, email)
	}
	return out, nil
}

func (p Person) as(member, guest bool, email string) Person {
	if member {
		p.State, p.Name = StateMember, cmp.Or(p.Name, email)
		return p
	}
	p.State = StateFormer
	if guest {
		p.State = StateGuest
	} else {
		p.Limit, p.HasLimit = 0, false
	}
	if strings.Contains(p.Name, "@") {
		p.Name = ""
	}
	return p
}

func comparePeople(a, b Person) int {
	return cmp.Or(cmp.Compare(slices.Index(stateOrder, a.State), slices.Index(stateOrder, b.State)),
		strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
}

func (q Query) wants(id int64) bool {
	return q.Person == "" || q.Person == Unassigned && id == 0 || q.Person == strconv.FormatInt(id, 10) && id != 0
}

func (v *View) fill(cards []Card, people map[int64]Person, weeks []int64, today int64, q Query) {
	rows, seen := map[int64]*Row{}, map[int64]bool{}
	picked, pick := dayOf(q.Week)
	for _, c := range cards {
		who := c.Assignees
		if len(who) == 0 {
			who = []int64{0}
		}
		late := c.overdue(today)
		wanted := false
		for i, id := range who {
			seen[id] = true
			if !q.wants(id) {
				continue
			}
			wanted = true
			if c.NoDue || c.NoEstimate {
				continue
			}
			if rows[id] == nil {
				rows[id] = &Row{Person: people[id], Cells: make([]Cell, len(weeks))}
			}
			part := share(c.Estimate, len(who), i)
			for j, w := range weeks {
				h := c.in(part, w, today)
				rows[id].Cells[j].Hours += h
				if late {
					rows[id].Cells[j].Overdue += h
				}
				if pick && picked == w && q.Who == id && h > 0 {
					v.Items = append(v.Items, Item{Card: c, Hours: h, Overdue: late})
				}
			}
		}
		if wanted && (c.NoDue || c.NoEstimate) {
			v.Unplanned = append(v.Unplanned, c)
		}
	}
	for id, p := range people {
		if q.wants(id) && q.Person != "" && (p.State == StateMember || p.State == StateNone) {
			seen[id] = true
		}
	}
	for id := range seen {
		v.People = append(v.People, people[id])
	}
	slices.SortFunc(v.People, comparePeople)
	for _, r := range rows {
		for j := range r.Cells {
			c := &r.Cells[j]
			c.Week = v.Weeks[j]
			if r.HasLimit {
				c.Over = max(c.Hours-r.Limit, 0)
			}
		}
		v.Rows = append(v.Rows, *r)
	}
	slices.SortFunc(v.Rows, func(a, b Row) int { return comparePeople(a.Person, b.Person) })
	if r := rows[q.Who]; r != nil && slices.Contains(v.Weeks, q.Week) {
		v.Picked = &r.Person
	}
	slices.SortStableFunc(v.Items, func(a, b Item) int { return cmp.Or(strings.Compare(a.Due, b.Due), strings.Compare(a.Title, b.Title)) })
	v.Items, v.ItemsMore = cut(v.Items)
	v.Unplanned, v.UnplannedMore = cut(v.Unplanned)
}

func cut[T any](list []T) ([]T, int) {
	n := min(len(list), maxListed)
	return list[:n], len(list) - n
}

// Members lists every member with their weekly hours, for an administrator to choose from.
func (s *Service) Members(ctx context.Context, u auth.User) ([]Person, error) {
	if !u.IsAdmin {
		return nil, pages.ErrForbidden
	}
	var list string
	if err := s.db.QueryRowContext(ctx, `SELECT json_group_array(id) FROM users WHERE id = ? OR email IN (SELECT email FROM allowed_emails)`, u.ID).Scan(&list); err != nil {
		return nil, err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(list), &ids); err != nil {
		return nil, err
	}
	people, err := s.people(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []Person
	for _, id := range ids {
		out = append(out, people[id])
	}
	slices.SortFunc(out, comparePeople)
	return out, nil
}

// SetHours sets a member's weekly hours, or takes them back to the default when hours is nil. Members set their own;
// an administrator sets anyone's.
func (s *Service) SetHours(ctx context.Context, actor auth.User, person int64, hours *float64) error {
	if actor.External || person != actor.ID && !actor.IsAdmin {
		return pages.ErrForbidden
	}
	if hours != nil && !(*hours >= 0 && *hours <= MaxHours && *hours*4 == math.Trunc(*hours*4)) {
		return i18n.Wrap(pages.ErrInvalid, "giờ làm mỗi tuần từ 0 đến 168, theo bước 0.25")
	}
	people, err := s.people(ctx, []int64{person})
	if err != nil {
		return err
	}
	if people[person].State != StateMember {
		return pages.ErrNotFound
	}
	if hours == nil {
		_, err = s.db.ExecContext(ctx, `DELETE FROM weekly_hours WHERE user_id = ?`, person)
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO weekly_hours(user_id, hours) VALUES (?, ?) ON CONFLICT(user_id) DO UPDATE SET hours = excluded.hours`, person, *hours)
	return err
}

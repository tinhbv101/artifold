package workload

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/timeoff"
)

type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Email, err
}

type env struct {
	*Service
	off   *timeoff.Service
	t     *testing.T
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
}

var ctx = context.Background()

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{tasks.Kind}
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), time.Now)
	srv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps, users}, []byte("test signing key"), kinds, time.Now)
	now := time.Date(2026, 12, 23, 0, 30, 0, 0, time.FixedZone("ICT", 7*3600))
	clock := func() time.Time { return now }
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: "admin@example.com", Now: clock, Audit: func(context.Context, int64, string, string, map[string]any) {}})
	return &env{Service: New(d, users, off, clock), off: off, t: t, users: users, ps: ps, live: srv}
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) user(email, name string) auth.User {
	e.t.Helper()
	e.check(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, name, "")
	e.check(err)
	return u
}

func (e *env) board(owner auth.User, title string, cards ...string) string {
	e.t.Helper()
	p, err := e.ps.Create(ctx, owner, title, templates.Shell(tasks.Kind.Name, title, []byte(`{"columns":[{"title":"Cần làm"},{"title":"Xong"}]}`)))
	e.check(err)
	e.add(owner, p.ID, cards...)
	return p.ID
}

func (e *env) add(by auth.User, board string, cards ...string) {
	e.t.Helper()
	if len(cards) == 0 {
		return
	}
	_, err := e.live.Update(ctx, by.ID, board, tasks.Kind.Name, len(cards), func(int64, []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for i, c := range cards {
			ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: fmt.Sprint("k", i), Data: []byte(`{"at":"a` + fmt.Sprint(i) + `",` + c + `}`)})
		}
		return ops, nil
	})
	e.check(err)
}

func card(title, column, rest string, who ...auth.User) string {
	ids := make([]string, len(who))
	for i, u := range who {
		ids[i] = fmt.Sprint(u.ID)
	}
	out := fmt.Sprintf(`"title":%q,"column":%q`, title, column)
	if rest != "" {
		out += "," + rest
	}
	if len(ids) > 0 {
		out += `,"assignees":[` + strings.Join(ids, ",") + `]`
	}
	return out
}

func (e *env) view(u auth.User, q Query) View {
	e.t.Helper()
	v, err := e.View(ctx, u, q)
	e.check(err)
	return v
}

func table(v View) string {
	var out []string
	for _, r := range v.Rows {
		line := r.State + " " + r.Name + ":"
		for _, c := range r.Cells {
			line += " " + c.Hours.String()
			if c.Overdue > 0 {
				line += "!" + c.Overdue.String()
			}
			if c.Over > 0 {
				line += "+" + c.Over.String()
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func TestTableOfHours(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com", "An"), e.user("binh@example.com", "")
	id := e.board(an, "Dự án")
	e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	e.add(an, id,
		card("Chung", "col1", `"start":"2026-12-24","due":"2026-12-30","estimate":10`, an, binh),
		card("Lớn", "col1", `"due":"2026-12-25","estimate":45`, an),
		card("Trễ", "col1", `"due":"2026-12-11","estimate":1.5`, binh),
		card("Xong rồi", "col2", `"due":"2026-12-25","estimate":100`, an),
		card("Chưa giao", "col1", `"due":"2027-01-06","estimate":0.25`),
		card("Không hạn", "col1", `"estimate":3`, an),
		card("Chỉ có ngày bắt đầu", "col1", `"start":"2026-12-24","estimate":3`, an),
		card("Không ước lượng", "col1", `"due":"2026-12-25"`, binh),
	)
	v := e.view(binh, Query{})
	if v.Current != "2026-12-21" || strings.Join(v.Weeks, " ") != "2026-12-21 2026-12-28 2027-01-04 2027-01-11 2027-01-18 2027-01-25" {
		t.Errorf("weeks = %s, now %s", v.Weeks, v.Current)
	}
	want := "member An: 47+7 3 0 0 0 0\nmember binh@example.com: 3.5!1.5 3 0 0 0 0\nnone : 0 0 0.25 0 0 0"
	expect(t, "table", table(v), want)
	var loose []string
	for _, c := range v.Unplanned {
		loose = append(loose, fmt.Sprint(c.Title, " ", c.NoDue, " ", c.NoEstimate))
	}
	expect(t, "unplanned", strings.Join(loose, "\n"), "Không hạn true false\nChỉ có ngày bắt đầu true false\nKhông ước lượng false true")
	if v.UnplannedMore != 0 || v.Partial {
		t.Errorf("more = %d partial = %v", v.UnplannedMore, v.Partial)
	}

	v = e.view(binh, Query{Week: "2026-12-21", Who: an.ID})
	var sum Hours
	var titles []string
	for _, it := range v.Items {
		sum += it.Hours
		titles = append(titles, it.Title+" "+it.Hours.String()+"/"+it.Estimate.String()+" "+it.Board)
	}
	expect(t, "cell", strings.Join(titles, "\n"), "Lớn 45/45 Dự án\nChung 2/10 Dự án")
	if v.Picked == nil || v.Picked.Name != "An" || sum != v.Rows[0].Cells[0].Hours {
		t.Errorf("picked = %+v, sum %s", v.Picked, sum)
	}
	if v = e.view(binh, Query{Week: "2027-01-04", Who: 0}); len(v.Items) != 1 || v.Items[0].Title != "Chưa giao" {
		t.Errorf("unassigned cell = %+v", v.Items)
	}
	if v = e.view(binh, Query{From: "2026-12-10"}); v.Weeks[0] != "2026-12-07" {
		t.Errorf("earlier weeks = %s", v.Weeks)
	}
	for _, from := range []string{"x", "0001-01-01", "9999-12-31"} {
		if v = e.view(binh, Query{From: from}); v.Weeks[0] != v.Current {
			t.Errorf("from %s = %s", from, v.Weeks)
		}
	}
	expect(t, "one person", table(e.view(binh, Query{Person: fmt.Sprint(an.ID)})), "member An: 47+7 3 0 0 0 0")
	v = e.view(binh, Query{Person: Unassigned})
	expect(t, "nobody", table(v), "none : 0 0 0.25 0 0 0")
	if len(v.People) != 3 || len(v.Unplanned) != 0 {
		t.Errorf("filters under a filter: %+v %+v", v.People, v.Unplanned)
	}
}

func TestOnlyBoardsTheViewerCanOpenNow(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com", "An"), e.user("binh@example.com", "Bình")
	work := card("Việc", "col1", `"due":"2026-12-25","estimate":1`, an)
	shared, secret, team := e.board(an, "Chia sẻ", work), e.board(an, "Kín", work, card("Lỏng", "col1", "", an)), e.board(an, "Cả đội", work)
	e.check(e.ps.SetShare(ctx, an, shared, binh.Email, pages.RoleView))
	e.check(e.ps.SetTeamAccess(ctx, an, team, pages.RoleView))
	names := func(v View) string {
		var out []string
		for _, b := range v.Boards {
			out = append(out, b.Title)
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	v := e.view(binh, Query{})
	expect(t, "shared", table(v), "member An: 2 0 0 0 0 0")
	expect(t, "boards", names(v), "Chia sẻ,Cả đội")
	if len(v.Unplanned) != 0 {
		t.Errorf("sees %+v", v.Unplanned)
	}
	expect(t, "owner", table(e.view(an, Query{})), "member An: 3 0 0 0 0 0")
	expect(t, "one board", table(e.view(an, Query{Board: secret})), "member An: 1 0 0 0 0 0")
	for _, board := range []string{secret, "0f8fad5b-d9cb-469f-a165-70867728950e"} {
		if _, err := e.View(ctx, binh, Query{Board: board}); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("board %s = %v", board, err)
		}
	}
	e.check(e.ps.Delete(ctx, an, team))
	expect(t, "trash", table(e.view(binh, Query{})), "member An: 1 0 0 0 0 0")
	e.check(e.ps.RemoveShare(ctx, an, shared, binh.Email))
	if v = e.view(binh, Query{}); len(v.Rows)+len(v.Boards) != 0 {
		t.Errorf("after losing access: %+v", v)
	}
	if _, err := e.View(ctx, auth.User{ID: binh.ID, External: true}, Query{}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("guest = %v", err)
	}
}

func TestPeopleWhoLeftAreShownWithoutTheirEmail(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com", "An")
	gone, blank, mail := e.user("gone@example.com", "Cũ"), e.user("blank@example.com", ""), e.user("mail@example.com", "mail@example.com")
	admin, err := e.users.UpsertUser(ctx, "admin@example.com", "Quản trị", "")
	e.check(err)
	all := []auth.User{gone, blank, mail, admin}
	id := e.board(an, "Bảng")
	for _, u := range all {
		e.check(e.ps.SetShare(ctx, an, id, u.Email, pages.RoleView))
	}
	e.add(an, id, card("Việc", "col1", `"due":"2026-12-25","estimate":4`, all...))
	for _, u := range all[:3] {
		e.check(e.users.RemoveAllowed(ctx, u.Email))
	}
	v := e.view(an, Query{})
	expect(t, "table", table(v), "member Quản trị: 1 0 0 0 0 0\nformer : 1 0 0 0 0 0\nformer : 1 0 0 0 0 0\nformer Cũ: 1 0 0 0 0 0")
	if s := fmt.Sprintf("%+v", v); strings.Contains(s, "@") {
		t.Errorf("an email in %s", s)
	}
	for _, r := range v.Rows[1:] {
		if r.HasLimit {
			t.Errorf("a former member has a limit: %+v", r)
		}
	}
}

func TestWeeklyHours(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com", "An"), e.user("binh@example.com", "Bình")
	admin, err := e.users.UpsertUser(ctx, "admin@example.com", "Quản trị", "")
	e.check(err)
	e.board(an, "Bảng", card("Việc", "col1", `"due":"2026-12-25","estimate":8`, an))
	hours := func(h float64) *float64 { return &h }
	limit := func(want string) {
		t.Helper()
		if v := e.view(an, Query{}); v.Rows[0].Limit.String() != want || v.Mine.String() != want {
			t.Errorf("limit = %s mine = %s, want %s", v.Rows[0].Limit, v.Mine, want)
		}
	}
	limit("40")
	e.check(e.SetHours(ctx, an, an.ID, hours(7.5)))
	limit("7.5")
	expect(t, "over", table(e.view(an, Query{})), "member An: 8+0.5 0 0 0 0 0")
	e.check(e.SetHours(ctx, admin, an.ID, hours(0)))
	limit("0")
	expect(t, "away", table(e.view(an, Query{})), "member An: 8+8 0 0 0 0 0")
	for _, id := range []int64{an.ID, 9999} {
		if err := e.SetHours(ctx, binh, id, hours(1)); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("someone else set %d: %v", id, err)
		}
	}
	for _, h := range []float64{-1, 168.25, 7.3, math.NaN(), math.Inf(1)} {
		if err := e.SetHours(ctx, an, an.ID, &h); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%v hours = %v", h, err)
		}
	}
	limit("0")
	e.check(e.SetHours(ctx, an, an.ID, nil))
	limit("40")
	e.check(e.users.RemoveAllowed(ctx, binh.Email))
	for _, id := range []int64{binh.ID, 9999} {
		if err := e.SetHours(ctx, admin, id, hours(1)); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("not a member %d = %v", id, err)
		}
	}
	members, err := e.Members(ctx, admin)
	if err != nil || len(members) != 2 || members[0].Name != "An" || members[1].Name != "Quản trị" {
		t.Errorf("members = %+v %v", members, err)
	}
	if _, err := e.Members(ctx, an); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("members for a member = %v", err)
	}
}

func (e *env) fill(boards, cards int, owner auth.User) {
	e.t.Helper()
	desc := strings.Repeat("mô tả dài ", 40)
	tx, err := e.db.Begin()
	e.check(err)
	for b := range boards {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", b)
		_, err := tx.Exec(`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES (?, ?, ?, 1, 1, 1, 'tasks')`, id, fmt.Sprint("Bảng ", b), owner.ID)
		e.check(err)
		_, err = tx.Exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?, 1, 1, 1, 'tasks')`, id)
		e.check(err)
		_, err = tx.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1)`, id)
		e.check(err)
		_, err = tx.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at)
			SELECT ?, 'cards', 'k' || i, json_object('column', 'c', 'at', 'a0', 'title', 'Việc ' || i, 'due', '2026-12-25', 'estimate', 0.25, 'assignees', json_array(?), 'desc', json_array(json_object('t', ?))), 1, 1, 1 FROM n`,
			cards, id, owner.ID, desc)
		e.check(err)
	}
	e.check(tx.Commit())
}

func TestManyBoardsWithManyCards(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com", "An")
	const boards, cards = 240, 99
	e.fill(boards, cards, an)
	start := time.Now()
	v := e.view(an, Query{})
	t.Logf("%d boards, %d cards: %v", boards, boards*cards, time.Since(start))
	kept := maxRecords / (cards + 1)
	if !v.Partial || len(v.Boards) != boards {
		t.Fatalf("partial = %v, boards = %d", v.Partial, len(v.Boards))
	}
	if want := Hours(kept * cards * 25); v.Rows[0].Cells[0].Hours != want {
		t.Errorf("hours = %s, want %s", v.Rows[0].Cells[0].Hours, want)
	}
	last := v.Boards[len(v.Boards)-1].ID
	if v = e.view(an, Query{Board: last}); v.Partial || v.Rows[0].Cells[0].Hours != cards*25 {
		t.Errorf("one board of a large set = %+v", v.Rows)
	}
}

func TestLongListsAreCut(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com", "An")
	e.fill(1, 250, an)
	if v := e.view(an, Query{Week: "2026-12-21", Who: an.ID}); len(v.Items) != maxListed || v.ItemsMore != 250-maxListed {
		t.Errorf("items = %d, more = %d", len(v.Items), v.ItemsMore)
	}
	_, err := e.db.Exec(`UPDATE live_records SET data = json_remove(data, '$.due') WHERE coll = 'cards'`)
	e.check(err)
	if v := e.view(an, Query{}); len(v.Unplanned) != maxListed || v.UnplannedMore != 250-maxListed {
		t.Errorf("unplanned = %d, more = %d", len(v.Unplanned), v.UnplannedMore)
	}
}

func TestAFilterStaysInTheListWithoutCards(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@x.com", "An"), e.user("binh@x.com", "Bình")
	left := e.user("cu@x.com", "Người cũ")
	e.check(e.users.RemoveAllowed(ctx, left.Email))
	empty := e.board(an, "Trống")
	names := func(q Query) (out []string) {
		for _, p := range e.view(an, q).People {
			out = append(out, p.State+" "+p.Name)
		}
		return out
	}
	for person, want := range map[string][]string{
		fmt.Sprint(binh.ID): {"member Bình"}, Unassigned: {"none "}, "": nil, fmt.Sprint(left.ID): nil, "999": nil, "x": nil, "0": nil,
	} {
		if got := names(Query{Board: empty, Person: person}); !slices.Equal(got, want) {
			t.Errorf("person %q: list = %q, want %q", person, got, want)
		}
	}
}

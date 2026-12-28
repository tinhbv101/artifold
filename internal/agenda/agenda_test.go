package agenda

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/timeoff"
)

type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type env struct {
	*Service
	t     *testing.T
	d     *sql.DB
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	notes *notify.Store
	meets *teamevents.Service
	off   *timeoff.Service
	now   time.Time

	reading *paths.Service
}

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, now: time.Date(2026, 12, 23, 9, 0, 0, 0, ict)}
	clock := func() time.Time { return e.now }
	e.users = auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{tasks.Kind, livedb.Kind, doc.Kind}
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), clock)
	e.live = live.NewServer(live.NewStore(d, clock), live.NewHub(), liveAccess{e.ps, e.users}, []byte("test signing key"), kinds, clock)
	e.notes = notify.NewStore(d, clock)
	e.meets = teamevents.New(teamevents.Deps{DB: d, Pages: e.ps, Notify: e.notes, AdminEmail: "admin@example.com", Now: clock,
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func([]notify.Note) {}})
	e.off = timeoff.New(timeoff.Deps{DB: d, AdminEmail: "admin@example.com", Now: clock, Audit: func(context.Context, int64, string, string, map[string]any) {}})
	e.reading = paths.New(paths.Deps{DB: d, Events: e.meets, Pages: e.ps, Notify: e.notes, AdminEmail: "admin@example.com", Now: clock,
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func([]notify.Note) {}})
	e.Service = New(Deps{DB: d, Pages: e.ps, Live: e.live, Tasks: doc.NewTaskIndex(d), Notify: e.notes, Events: e.meets, TimeOff: e.off, Paths: e.reading, Now: clock})
	return e
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) user(email string) auth.User {
	e.t.Helper()
	e.check(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
	e.check(err)
	return u
}

func (e *env) page(owner auth.User, kind, title, seed string) string {
	e.t.Helper()
	files := []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}}
	if kind != "" {
		files = templates.Shell(kind, title, []byte(seed))
	}
	p, err := e.ps.Create(ctx, owner, title, files)
	e.check(err)
	if kind != "" {
		_, err = e.live.View(ctx, owner.ID, p.ID, kind)
		e.check(err)
	}
	return p.ID
}

func (e *env) set(by auth.User, page, kind, coll string, records ...string) {
	e.t.Helper()
	_, err := e.live.Update(ctx, by.ID, page, kind, len(records), func(int64, []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for _, r := range records {
			id, data, _ := strings.Cut(r, " ")
			ops = append(ops, live.Op{Op: "set", Coll: coll, ID: id, Data: []byte(data)})
		}
		return ops, nil
	})
	e.check(err)
}

const columns = `{"columns":[{"title":"Cần làm"},{"title":"Xong"}]}`

func (e *env) board(owner auth.User, title string, cards ...string) string {
	e.t.Helper()
	id := e.page(owner, "tasks", title, columns)
	if len(cards) > 0 {
		e.set(owner, id, "tasks", "cards", cards...)
	}
	return id
}

func card(id, column, due string, who ...auth.User) string {
	s := fmt.Sprintf(`%s {"at":"a0","title":"thẻ %s","column":"%s"`, id, id, column)
	if due != "" {
		s += `,"due":"` + due + `"`
	}
	if len(who) > 0 {
		s += `,"assignees":[` + ids(who) + `]`
	}
	return s + "}"
}

func ids(who []auth.User) string {
	var out []string
	for _, u := range who {
		out = append(out, fmt.Sprint(u.ID))
	}
	return strings.Join(out, ",")
}

func task(id, text, due string, who auth.User) string {
	return fmt.Sprintf(`%s {"type":"check","at":"a%s","runs":[{"t":"%s"}],"due":"%s","who":%d}`, id, id[1:], text, due, who.ID)
}

func (e *env) mine(u auth.User) List {
	e.t.Helper()
	l, err := e.Mine(ctx, u, "", ict)
	e.check(err)
	return l
}

func (e *env) span(u auth.User, q Range) List {
	e.t.Helper()
	if q.Zone == nil {
		q.Zone = ict
	}
	l, err := e.Range(ctx, u, q)
	e.check(err)
	return l
}

func lines(l List) string {
	var out []string
	for _, x := range l.Entries {
		s := x.Day + " " + x.Kind + " " + x.Title
		if x.Done {
			s += " done"
		}
		if x.CanTick {
			s += " tick"
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func TestMyWorkHoldsWhatWaitsForThePersonOnly(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	board := e.board(an, "Bảng")
	text := e.page(an, "doc", "Biên bản", `{"markdown":"mở đầu"}`)
	e.check(e.ps.SetShare(ctx, an, board, binh.Email, pages.RoleView))
	e.check(e.ps.SetShare(ctx, an, text, binh.Email, pages.RoleEdit))
	e.set(an, board, "tasks", "cards", card("k1", "col1", "2026-12-20", binh), card("k2", "col1", "", an, binh), card("k3", "col1", "2026-12-25", an), card("k4", "col2", "2026-12-20", binh))
	e.set(an, text, "doc", "blocks", task("b1", "gửi thư", "2026-12-23", binh), task("b2", "việc của An", "2026-12-23", an))
	plain := e.page(an, "", "Quy trình", "")
	e.check(e.ps.SetShare(ctx, an, plain, binh.Email, pages.RoleView))
	_, err := e.ps.RequestReview(ctx, an, plain, []string{binh.Email}, "")
	e.check(err)
	_, err = e.ps.AskRead(ctx, an, plain, pages.ReadAsk{Emails: []string{binh.Email}, Due: "2026-12-24"})
	e.check(err)
	e.check(e.ps.SetFreshness(ctx, an, plain, pages.FreshnessPlan{Person: binh.Email, Day: "2026-12-29"}))
	_, err = e.notes.AddReminder(ctx, e.ps, binh.ID, notify.Reminder{PageID: plain, Note: "gọi An", At: e.now.Add(time.Hour)})
	e.check(err)
	l := e.mine(binh)
	expect(t, "binh", lines(l), `2026-12-20 card thẻ k1
2026-12-23 doc_task gửi thư tick
2026-12-23 reminder gọi An
2026-12-24 read Quy trình
2026-12-29 review_day Quy trình
 card thẻ k2
 review Quy trình`)
	var groups []string
	for _, x := range l.Entries {
		groups = append(groups, x.Group(l.Today))
	}
	expect(t, "groups", strings.Join(groups, " "), "overdue today today week later none none")
	expect(t, "owner", lines(e.mine(an)), "2026-12-23 doc_task việc của An tick\n2026-12-25 card thẻ k3 tick\n card thẻ k2 tick")
	for _, x := range l.Entries {
		if x.Kind == KindCard && x.Path != "/a/"+board+"#card="+x.ID || x.Kind == KindTask && x.Path != "/a/"+text+"#block=b1" {
			t.Errorf("link of %s = %s", x.Title, x.Path)
		}
	}
	only, err := e.Mine(ctx, binh, KindRead, ict)
	e.check(err)
	expect(t, "one kind", lines(only), "2026-12-24 read Quy trình")
	if _, err := e.Mine(ctx, binh, "row", ict); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("unknown kind = %v", err)
	}
	e.check(e.ps.Lock(ctx, an, board))
	e.check(e.ps.Lock(ctx, an, text))
	if s := lines(e.mine(an)); strings.Contains(s, "tick") {
		t.Errorf("a locked page can be ticked:\n%s", s)
	}
	for _, id := range []string{board, text, plain} {
		e.check(e.ps.Delete(ctx, an, id))
	}
	l = e.mine(binh)
	if s := lines(l); s != "2026-12-23 reminder gọi An" || !l.Entries[0].Lost || l.Entries[0].Page != "" || l.Entries[0].PageTitle != "" {
		t.Errorf("after the trash: %+v", l.Entries)
	}
}

func TestTheOwnerStandsInForAReviewDayWhoseReaderLeft(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	id := e.page(an, "", "Quy trình", "")
	e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	e.check(e.ps.SetFreshness(ctx, an, id, pages.FreshnessPlan{Person: binh.Email, Day: "2026-12-29"}))
	expect(t, "owner before", lines(e.mine(an)), "")
	e.check(e.ps.RemoveShare(ctx, an, id, binh.Email))
	expect(t, "owner after", lines(e.mine(an)), "2026-12-29 review_day Quy trình")
	expect(t, "reader after", lines(e.mine(binh)), "")
}

func TestTheDayFollowsThePersonAndDueDaysDoNotMove(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.board(an, "Bảng", card("k1", "col1", "2026-12-23", an))
	e.now = time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	id := e.page(an, "", "Trang", "")
	_, err := e.notes.AddReminder(ctx, e.ps, an.ID, notify.Reminder{PageID: id, Note: "gọi", At: e.now.Add(time.Hour)})
	e.check(err)
	for zone, want := range map[string]string{
		"Asia/Ho_Chi_Minh": "2026-12-23 overdue, 2026-12-24 today",
		"America/New_York": "2026-12-23 today, 2026-12-23 today",
	} {
		loc, ok := Zone(zone)
		if !ok {
			t.Fatal(zone)
		}
		l, err := e.Mine(ctx, an, "", loc)
		e.check(err)
		var got []string
		for _, x := range l.Entries {
			got = append(got, x.Day+" "+x.Group(l.Today))
		}
		expect(t, zone, strings.Join(got, ", "), want)
	}
	for _, bad := range []string{"", "Local", "../etc/passwd", "Nowhere/Land", strings.Repeat("a", 200)} {
		if _, ok := Zone(bad); ok {
			t.Errorf("zone %q is taken", bad)
		}
	}
}

func TestTheWeekEndsOnSunday(t *testing.T) {
	for _, c := range []struct{ today, day, want string }{
		{"2026-12-23", "2026-12-22", GroupOverdue}, {"2026-12-23", "2026-12-23", GroupToday}, {"2026-12-23", "2026-12-27", GroupWeek},
		{"2026-12-23", "2026-12-28", GroupLater}, {"2026-12-27", "2026-12-28", GroupLater}, {"2026-12-28", "2027-01-03", GroupWeek}, {"2026-12-28", "", GroupNone},
	} {
		if got := (Entry{Day: c.day}).Group(c.today); got != c.want {
			t.Errorf("%s on %s = %s, want %s", c.day, c.today, got, c.want)
		}
	}
}

func (e *env) base(owner auth.User, title string) string {
	e.t.Helper()
	id := e.page(owner, "db", title, "")
	_, recs, err := live.NewStore(e.d, time.Now).Snapshot(ctx, id)
	e.check(err)
	_, err = e.live.Update(ctx, owner.ID, id, "db", 100, func(int64, []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for _, r := range recs {
			ops = append(ops, live.Op{Op: "delete", Coll: r.Coll, ID: r.ID})
		}
		return ops, nil
	})
	e.check(err)
	e.set(owner, id, "db", "props", `p1 {"at":"a1","name":"Bắt đầu","type":"date"}`, `p2 {"at":"a2","name":"Phát hành","type":"date"}`, `p3 {"at":"a3","name":"Ai","type":"person"}`)
	return id
}

func TestCalendarShowsTheDatesOfWhatThePersonCanOpen(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	board, table, secret := e.board(an, "Bảng"), e.base(an, "Bản phát hành"), e.board(an, "Kín", card("k9", "col1", "2026-12-05", an))
	text := e.page(an, "doc", "Biên bản", `{"markdown":"mở đầu"}`)
	for _, id := range []string{board, table, text} {
		e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	}
	e.set(an, board, "tasks", "cards", card("k1", "col1", "2026-12-01", binh), card("k2", "col2", "2026-12-31"), card("k3", "col1", "2027-01-01"), card("k4", "col1", ""))
	e.set(an, table, "db", "rows", `r1 {"at":"a1","title":"1.0","p1":"2026-12-02","p2":"2026-12-10","p3":[`+fmt.Sprint(binh.ID)+`]}`, `r2 {"at":"a2","p1":"2026-12-03 rác"}`)
	e.set(an, text, "doc", "blocks", task("b1", "gửi thư", "2026-12-04", an))
	e.check(e.ps.SetFreshness(ctx, an, text, pages.FreshnessPlan{Person: an.Email, Day: "2026-12-29"}))
	_, err := e.notes.AddReminder(ctx, e.ps, an.ID, notify.Reminder{PageID: text, Note: "của An", At: e.now.Add(time.Hour)})
	e.check(err)
	month := Range{From: "2026-12-01", To: "2026-12-31"}
	l := e.span(binh, month)
	expect(t, "first date property", lines(l), "2026-12-01 card thẻ k1\n2026-12-02 row 1.0\n2026-12-04 doc_task gửi thư\n2026-12-29 review_day Biên bản\n2026-12-31 card thẻ k2 done")
	if s := fmt.Sprintf("%+v", l); strings.Contains(s, "Kín") || strings.Contains(s, secret) || strings.Contains(s, "của An") {
		t.Errorf("leak: %s", s)
	}
	e.set(an, table, "db", "views", `v1 {"at":"a1","name":"Bảng","type":"table","date":"p1"}`, `v2 {"at":"a2","name":"Lịch","type":"calendar","date":"p2"}`, `v3 {"at":"a3","name":"Lịch nữa","type":"calendar","date":"p2"}`)
	q := month
	q.Page = table
	expect(t, "property of the calendar view", lines(e.span(binh, q)), "2026-12-10 row 1.0")
	if x := e.span(binh, q).Entries[0]; x.Path != "/a/"+table+"#card=r1" || x.Detail != "Phát hành" {
		t.Errorf("row = %+v", x)
	}
	q = month
	q.Mine = true
	expect(t, "mine", lines(e.span(binh, q)), "2026-12-01 card thẻ k1\n2026-12-10 row 1.0")
	expect(t, "an's own", lines(e.span(an, q)), "2026-12-04 doc_task gửi thư tick\n2026-12-05 card thẻ k9 tick\n2026-12-23 reminder của An\n2026-12-29 review_day Biên bản")
	q = month
	q.Kind = KindTask
	expect(t, "kind", lines(e.span(binh, q)), "2026-12-04 doc_task gửi thư")
	for _, id := range []string{secret, "0f8fad5b-d9cb-469f-a165-70867728950e", "x"} {
		if _, err := e.Range(ctx, binh, Range{From: "2026-12-01", To: "2026-12-31", Zone: ict, Page: id}); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("page %s = %v", id, err)
		}
	}
	if s := fmt.Sprintf("%+v", e.span(binh, month).Pages); strings.Contains(s, "Kín") || !strings.Contains(s, "Biên bản") {
		t.Errorf("pages to filter by = %s", s)
	}
	e.check(e.ps.Delete(ctx, an, board))
	if s := lines(e.span(binh, month)); strings.Contains(s, "card") {
		t.Errorf("trashed board: %s", s)
	}
}

func TestGuestsSeeOnlyThePagesTheyWereInvitedTo(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	board, closed := e.board(an, "Bảng"), e.board(an, "Nội bộ")
	e.check(e.ps.SetTeamAccess(ctx, an, closed, pages.RoleView))
	e.check(e.ps.InviteGuest(ctx, an, board, "khach@ngoai.example", "edit", time.Now().AddDate(0, 1, 0)))
	g, err := e.users.UpsertUser(ctx, "khach@ngoai.example", "Khách", "")
	e.check(err)
	g.External = true
	e.set(an, board, "tasks", "cards", card("k1", "col1", "2026-12-23", g))
	e.set(an, closed, "tasks", "cards", card("k2", "col1", "2026-12-23", an))
	e.check(e.ps.SetFreshness(ctx, an, board, pages.FreshnessPlan{Person: an.Email, Day: "2026-12-29"}))
	expect(t, "my work", lines(e.mine(g)), "2026-12-23 card thẻ k1 tick")
	l := e.span(g, Range{From: "2026-12-01", To: "2026-12-31"})
	expect(t, "calendar", lines(l), "2026-12-23 card thẻ k1 tick")
	if len(l.Pages) != 1 {
		t.Errorf("pages = %+v", l.Pages)
	}
	e.check(e.ps.RevokeGuest(ctx, an, board, "khach@ngoai.example"))
	if l := e.mine(g); len(l.Entries) != 0 {
		t.Errorf("after the invitation: %+v", l)
	}
}

func (e *env) many(owner auth.User, from, n, cards int, due, desc string) {
	e.t.Helper()
	tx, err := e.d.Begin()
	e.check(err)
	for b := from; b < from+n; b++ {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", b)
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES (?, ?, ?, 1, 1, 1, 'tasks')`, []any{id, fmt.Sprint("Bảng ", b), owner.ID}},
			{`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?, 1, 1, 1, 'tasks')`, []any{id}},
			{`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1), (?1, 'columns', 'd', '{"at":"a1","title":"Xong"}', 1, 1, 1)`, []any{id}},
			{`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
				INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at)
				SELECT ?, 'cards', 'k' || i, json_object('column', 'c', 'at', 'a0', 'title', 'Việc ' || i, 'due', ?, 'assignees', json_array(?), 'desc', json_array(json_object('t', ?))), 1 + i, 1, ? FROM n`,
				[]any{cards, id, due, owner.ID, desc, 1000 + b}},
		} {
			_, err := tx.Exec(q.sql, q.args...)
			e.check(err)
		}
	}
	e.check(tx.Commit())
}

func boards(l List) []string {
	var out []string
	for _, x := range l.Entries {
		out = append(out, x.PageTitle)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestItStopsAtAHundredPagesAndKeepsThoseChangedLast(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	e.many(an, 0, MaxPages, 2, "2026-12-25", "")
	range12 := Range{From: "2026-12-01", To: "2026-12-31"}
	if l := e.span(an, range12); l.Partial || len(l.Entries) != 2*MaxPages {
		t.Fatalf("100 boards: partial = %v, %d entries", l.Partial, len(l.Entries))
	}
	e.many(binh, 500, 5, 2, "2026-12-25", "")
	if l := e.span(an, range12); l.Partial || e.mine(an).Partial {
		t.Error("boards of someone else make it stop")
	}
	e.many(an, MaxPages, 1, 2, "2026-12-25", "")
	for name, l := range map[string]List{"calendar": e.span(an, range12), "my work": e.mine(an)} {
		if !l.Partial || len(l.Entries) != 2*MaxPages || slices.Contains(boards(l), "Bảng 0") || !slices.Contains(boards(l), "Bảng 100") {
			t.Errorf("%s with 101 boards: partial = %v, %d entries, %v", name, l.Partial, len(l.Entries), boards(l))
		}
	}
	one := range12
	one.Page = "00000000-0000-4000-8000-000000000000"
	if l := e.span(an, one); l.Partial || len(l.Entries) != 2 {
		t.Errorf("one old board = %v, %d entries", l.Partial, len(l.Entries))
	}
}

func (e *env) notMine(from, n int) {
	e.t.Helper()
	_, err := e.d.Exec(`UPDATE live_records SET data = json_set(data, '$.assignees', json_array(999)) WHERE coll = 'cards' AND CAST(substr(page_id, 1, 8) AS INTEGER) BETWEEN ? AND ?`, from, from+n-1)
	e.check(err)
}

func TestBoardsWithoutWorkForThePersonDoNotHideTheirOldWork(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.many(an, 0, 1, 1, "2026-12-01", "")
	text := e.page(an, "doc", "Biên bản cũ", `{"markdown":"mở đầu"}`)
	e.set(an, text, "doc", "blocks", task("b1", "gửi thư", "2026-12-02", an))
	_, err := e.d.Exec(`UPDATE pages SET updated_at = 1 WHERE id = ?`, text)
	e.check(err)
	_, err = e.d.Exec(`UPDATE live_records SET updated_at = 1 WHERE page_id = ?`, text)
	e.check(err)
	e.many(an, 1, MaxPages+20, 2, "2026-12-02", "")
	e.notMine(1, MaxPages+20)
	want := "2026-12-01 card Việc 1 tick\n2026-12-02 doc_task gửi thư tick"
	dec := Range{From: "2026-12-01", To: "2026-12-31", Mine: true}
	for name, l := range map[string]List{"my work": e.mine(an), "only mine": e.span(an, dec)} {
		expect(t, name, lines(l), want)
		if l.Partial {
			t.Errorf("%s says it stopped", name)
		}
	}
	if l := e.span(an, Range{From: "2026-12-01", To: "2026-12-01"}); l.Partial || len(l.Entries) != 1 {
		t.Errorf("boards without a day in the range count: partial = %v, %d entries", l.Partial, len(l.Entries))
	}
	e.many(an, 200, MaxPages, 1, "2026-12-03", "")
	if l := e.mine(an); !l.Partial || !strings.Contains(lines(l), "gửi thư") {
		t.Errorf("with 101 boards that hold own work: partial = %v and the document task must stay", l.Partial)
	}
}

func TestItStopsAfterReadingTheMostBoards(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.many(an, 0, MaxRead, 1, "2026-12-01", "")
	e.notMine(1, MaxRead)
	if l := e.mine(an); l.Partial || len(l.Entries) != 1 {
		t.Errorf("at the limit: partial = %v, %d entries", l.Partial, len(l.Entries))
	}
	e.many(an, MaxRead, 1, 1, "2026-12-01", "")
	e.notMine(MaxRead, 1)
	if l := e.mine(an); !l.Partial || len(l.Entries) != 0 {
		t.Errorf("over the limit: partial = %v, %d entries", l.Partial, len(l.Entries))
	}
}

func TestADamagedRecordDoesNotBreakTheLists(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.board(an, "Bảng", card("k1", "col1", "2026-12-24", an), card("k2", "col1", "2026-12-24", an))
	base := e.base(an, "Kho")
	e.set(an, base, "db", "rows", `r1 {"at":"a0","title":"hỏng","p1":"2026-12-24"}`, `r2 {"at":"a1","title":"lành","p1":"2026-12-24"}`)
	_, err := e.d.Exec(`UPDATE live_records SET data = '{"at' WHERE id IN ('k1', 'r1')`)
	e.check(err)
	expect(t, "my work", lines(e.mine(an)), "2026-12-24 card thẻ k2 tick")
	if s := lines(e.span(an, Range{From: "2026-12-01", To: "2026-12-31"})); !strings.Contains(s, "thẻ k2") || !strings.Contains(s, "lành") || strings.Contains(s, "hỏng") {
		t.Errorf("calendar = %s", s)
	}
}

func TestItStopsAtTwoThousandEntries(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.many(an, 0, 3, 900, "2026-12-25", "")
	l := e.span(an, Range{From: "2026-12-25", To: "2026-12-25"})
	n := map[string]int{}
	for _, x := range l.Entries {
		n[x.PageTitle]++
	}
	if !l.Partial || len(l.Entries) != MaxEntries || n["Bảng 2"] != 900 || n["Bảng 1"] != 900 || n["Bảng 0"] != 200 {
		t.Errorf("partial = %v, %v", l.Partial, n)
	}
}

func TestReadingManyBoardsLeavesRoomForOthers(t *testing.T) {
	for _, n := range []int{100, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) { readMany(t, n) })
	}
}

func readMany(t *testing.T, n int) {
	e := newEnv(t)
	an := e.user("an@example.com")
	e.many(an, 0, n, 60, "2026-12-25", strings.Repeat("mô tả dài ", 40))
	_, err := e.d.Exec(`UPDATE live_records SET data = json_set(data, '$.due', '2025-01-01', '$.assignees', json_array(999)) WHERE coll = 'cards' AND abs(random()) % 6 <> 0`)
	e.check(err)
	e.notMine(100, n-100)
	_, err = e.d.Exec(`UPDATE live_records SET data = json_set(data, '$.due', '2025-01-01') WHERE coll = 'cards' AND page_id >= '00000100'`)
	e.check(err)
	for name, run := range map[string]func() List{
		"my work": func() List { return e.mine(an) }, "calendar": func() List { return e.span(an, Range{From: "2026-11-30", To: "2027-01-03"}) },
	} {
		run()
		stop, longest, waits := make(chan struct{}), make(chan time.Duration), 0
		go func() {
			var most time.Duration
			for {
				select {
				case <-stop:
					longest <- most
					return
				default:
				}
				start := time.Now()
				var one int
				_ = e.d.QueryRow(`SELECT 1`).Scan(&one)
				most = max(most, time.Since(start))
				waits++
				time.Sleep(200 * time.Microsecond)
			}
		}()
		start := time.Now()
		l := run()
		took := time.Since(start)
		close(stop)
		most := <-longest
		t.Logf("%s, %d boards of 60 cards: %v, %d entries, longest wait of another query %v (%d queries in between)", name, n, took, len(l.Entries), most, waits)
		if l.Partial || len(l.Entries) < 500 {
			t.Errorf("%s: partial = %v, %d entries", name, l.Partial, len(l.Entries))
		}
	}
}

func TestRowsLeftOutOfALargeDatabaseAreTold(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	base := e.base(an, "Kho")
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) SELECT ?, 'rows', 'r' || i, '{"at":"a0","title":"dòng","p1":"2026-12-24"}', 1000 + i, 1, 1 FROM n`, MaxEntries+1, base)
	e.check(err)
	if l := e.span(an, Range{From: "2026-12-01", To: "2026-12-31", Mine: true}); !l.Partial || len(l.Entries) != 0 {
		t.Errorf("partial = %v, %d entries", l.Partial, len(l.Entries))
	}
}

package timelog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/timeoff"
	"teampages/internal/workload"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

type access struct{ *pages.Service }

func (access) UserName(context.Context, int64) (string, error) { return "x", nil }

type env struct {
	*Service
	*testing.T
	db    *sql.DB
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	load  *workload.Service
	now   time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{T: t, db: d, now: time.Date(2027, 1, 1, 0, 5, 0, 0, ict)}
	clock := func() time.Time { return e.now }
	kinds := []live.Kind{tasks.Kind}
	e.users = auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, live.Markers(kinds), time.Now)
	e.live = live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{e.ps}, []byte("key"), kinds, time.Now)
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: "admin@example.com", Now: clock, Notify: notify.NewStore(d, clock)})
	e.load = workload.New(d, e.users, off, clock)
	e.Service = New(Deps{DB: d, Live: e.live, People: e.load.People, Now: clock})
	return e
}

func (e *env) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *env) refused(what string, err, want error) {
	e.Helper()
	if !errors.Is(err, want) {
		e.Errorf("%s = %v, want %v", what, err, want)
	}
}

func (e *env) user(name string) auth.User {
	e.Helper()
	email := name + "@example.com"
	e.must(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, name, "")
	e.must(err)
	u.IsAdmin = name == "admin"
	return u
}

func (e *env) board(owner auth.User, title string, cards ...string) string {
	e.Helper()
	p, err := e.ps.Create(ctx, owner, title, templates.Shell(tasks.Kind.Name, title, []byte(`{"columns":[{"title":"Cần làm"}]}`)))
	e.must(err)
	e.edit(owner, p.ID, func() (ops []live.Op) {
		for i, c := range cards {
			ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: fmt.Sprint("k", i), Data: json.RawMessage(fmt.Sprintf(`{"column":"col1","at":"a%d",%s}`, i, c))})
		}
		return ops
	}()...)
	return p.ID
}

func (e *env) edit(u auth.User, page string, ops ...live.Op) {
	e.Helper()
	_, err := e.live.Update(ctx, u.ID, page, tasks.Kind.Name, 50, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	e.must(err)
}

func (e *env) share(owner auth.User, page string, to auth.User, r pages.Role) {
	e.Helper()
	e.must(e.ps.SetShare(ctx, owner, page, to.Email, r))
}

func (e *env) add(u auth.User, page, card string, hours float64, day, note string) Entry {
	e.Helper()
	x, err := e.Add(ctx, u, Input{Page: page, Card: card, Hours: hours, Day: day, Note: note})
	e.must(err)
	return x
}

func (e *env) week(u auth.User, day string) Week {
	e.Helper()
	w, err := e.Week(ctx, u, day)
	e.must(err)
	return w
}

func TestOnlyThePersonAndTheOwnerOfTheBoardSeeHours(t *testing.T) {
	e := newEnv(t)
	admin, an, binh, chi := e.user("admin"), e.user("an"), e.user("binh"), e.user("chi")
	board := e.board(an, "Kín", `"title":"Việc"`)
	e.share(an, board, binh, pages.RoleEdit)
	e.share(an, board, chi, pages.RoleEdit)
	e.share(an, board, admin, pages.RoleEdit)
	look := func() string {
		var out []any
		for _, u := range []auth.User{admin, chi} {
			w, err := e.Week(ctx, u, "")
			out = append(out, w, fmt.Sprint(err))
			r, err := e.Board(ctx, u, board, "")
			out = append(out, r, fmt.Sprint(err))
			c, err := e.Card(ctx, u, board, "k0")
			out = append(out, c, fmt.Sprint(err))
			v, err := e.load.View(ctx, u, workload.Query{})
			out = append(out, v, fmt.Sprint(err))
		}
		b, err := json.Marshal(out)
		e.must(err)
		return string(b)
	}
	before := look()
	x := e.add(binh, board, "k0", 1.5, "", "bí mật")
	_, err := e.Start(ctx, binh, board, "k0")
	e.must(err)
	if after := look(); after != before {
		t.Errorf("others notice it:\n%s\n%s", before, after)
	}
	for _, u := range []auth.User{admin, chi} {
		_, err := e.Board(ctx, u, board, "")
		e.refused("the owner's view", err, pages.ErrNotFound)
	}
	for _, u := range []auth.User{admin, chi, an} {
		for what, err := range map[string]error{"change": e.change(u, x.ID, Patch{Note: new(string)}), "delete": e.Delete(ctx, u, x.ID), "get": e.get(u, x.ID)} {
			missing := e.Delete(ctx, u, "none")
			if !errors.Is(err, pages.ErrNotFound) || err.Error() != missing.Error() {
				t.Errorf("%s by someone else = %v, for a missing one %v", what, err, missing)
			}
		}
	}
	r, err := e.Board(ctx, an, board, "")
	e.must(err)
	if len(r.People) != 1 || r.People[0].Person.ID != binh.ID || r.People[0].Total != 150 || r.Total != 150 || len(r.People[0].Entries) != 1 {
		t.Fatalf("the owner sees %+v", r)
	}
	if got := r.People[0].Entries[0]; got.Note != "bí mật" || got.Title != "Việc" || got.ID != "" {
		t.Errorf("the owner's entry = %+v", got)
	}
	if b, _ := json.Marshal(r); strings.Contains(strings.ToLower(string(b)), "clock") {
		t.Errorf("the owner learns of a clock: %s", b)
	}
	if w := e.week(an, ""); len(w.Entries) != 0 || w.Total != 0 {
		t.Errorf("the owner's own week = %+v", w)
	}
	var n int
	e.must(e.db.QueryRow(`SELECT (SELECT count(*) FROM audit_log) + (SELECT count(*) FROM notifications WHERE kind <> 'share')`).Scan(&n))
	if n != 0 {
		t.Errorf("%d traces in the audit log or the notices", n)
	}
}

func (e *env) change(u auth.User, id string, p Patch) error {
	_, err := e.Change(ctx, u, id, p)
	return err
}

func (e *env) get(u auth.User, id string) error {
	_, err := e.Get(ctx, u, id)
	return err
}

func TestAHandoverMovesTheViewOfTheBoard(t *testing.T) {
	e := newEnv(t)
	an, binh, chi := e.user("an"), e.user("binh"), e.user("chi")
	board := e.board(an, "B", `"title":"Việc"`)
	e.share(an, board, binh, pages.RoleEdit)
	e.add(an, board, "k0", 1, "", "")
	e.add(binh, board, "k0", 2, "", "")
	req := pages.HandoverRequest{IDs: []string{board}, To: chi.Email, Keep: pages.RoleEdit}
	plan, err := e.ps.PlanHandover(ctx, an, req)
	e.must(err)
	req.Confirm = plan.Hash
	_, err = e.ps.HandOver(ctx, an, req)
	e.must(err)
	_, err = e.Board(ctx, an, board, "")
	e.refused("the old owner's view", err, pages.ErrNotFound)
	if w := e.week(an, ""); w.Total != 100 {
		t.Errorf("the old owner's own hours = %v", w.Total)
	}
	r, err := e.Board(ctx, chi, board, "")
	e.must(err)
	if r.Total != 300 || len(r.People) != 2 {
		t.Errorf("the new owner sees %+v", r)
	}
	for u, want := range map[int64]workload.Hours{an.ID: 100, chi.ID: 300} {
		v, err := e.load.View(ctx, auth.User{ID: u}, workload.Query{})
		e.must(err)
		var sum workload.Hours
		for _, row := range v.Rows {
			for _, c := range row.Cells {
				sum += c.Logged
			}
		}
		if sum != want {
			t.Errorf("workload of %d = %v, want %v", u, sum, want)
		}
	}
}

func TestWhoMayLog(t *testing.T) {
	e := newEnv(t)
	an, binh, chi, dung := e.user("an"), e.user("binh"), e.user("chi"), e.user("dung")
	board := e.board(an, "B", `"title":"Của Bình"`, `"title":"Khác"`)
	e.share(an, board, binh, pages.RoleView)
	e.edit(an, board, live.Op{Op: "patch", Coll: "cards", ID: "k0", Fields: map[string]json.RawMessage{"assignees": json.RawMessage(fmt.Sprintf("[%d]", binh.ID))}})
	e.share(an, board, chi, pages.RoleView)
	try := func(u auth.User, page, card string) error {
		_, err := e.Add(ctx, u, Input{Page: page, Card: card, Hours: 1})
		_, clock := e.Start(ctx, u, page, card)
		if (err == nil) != (clock == nil) {
			t.Errorf("adding = %v but the clock = %v", err, clock)
		}
		if clock == nil {
			c, err := e.Clock(ctx, u)
			e.must(err)
			e.must(e.Discard(ctx, u, c.ID))
		}
		return err
	}
	e.must(try(an, board, "k1"))
	e.must(try(binh, board, "k0"))
	e.refused("a reader without the card", try(binh, board, "k1"), pages.ErrForbidden)
	e.refused("a reader", try(chi, board, "k0"), pages.ErrForbidden)
	e.refused("someone without access", try(dung, board, "k0"), pages.ErrNotFound)
	e.refused("a missing card", try(an, board, "none"), pages.ErrNotFound)
	e.refused("a missing page", try(an, "none", "k0"), pages.ErrNotFound)
	guest := an
	guest.External = true
	e.refused("a guest", try(guest, board, "k0"), pages.ErrNotFound)
	if _, err := e.Week(ctx, guest, ""); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a guest's week = %v", err)
	}
	e.must(e.ps.Lock(ctx, an, board))
	e.must(try(an, board, "k0"))
	e.must(try(binh, board, "k0"))
	e.must(e.ps.Delete(ctx, an, board))
	e.refused("a page in the trash", try(an, board, "k0"), pages.ErrNotFound)
}

func TestHoursOutliveTheCardThePageAndTheAccess(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	var boards []string
	for _, title := range []string{"Mở", "Rút quyền", "Thùng rác", "Xoá hẳn"} {
		id := e.board(an, title, `"title":"Tên thẻ"`)
		e.share(an, id, binh, pages.RoleEdit)
		e.add(binh, id, "k0", 0.25, "", "của tôi")
		boards = append(boards, id)
	}
	e.edit(an, boards[0], live.Op{Op: "delete", Coll: "cards", ID: "k0"})
	e.must(e.ps.RemoveShare(ctx, an, boards[1], binh.Email))
	for _, id := range boards[2:] {
		e.must(e.ps.Delete(ctx, an, id))
	}
	_, err := e.db.Exec(`UPDATE pages SET deleted_at = 1 WHERE id = ?`, boards[3])
	e.must(err)
	if n, err := e.ps.PurgeTrash(ctx, time.Unix(100, 0)); n != 1 || err != nil {
		t.Fatalf("purge = %d %v", n, err)
	}
	w := e.week(binh, "")
	if w.Total != 100 || len(w.Entries) != 4 {
		t.Fatalf("week = %+v", w)
	}
	var closed []Entry
	for _, x := range w.Entries {
		if x.Title != "" || x.Note != "của tôi" {
			t.Errorf("entry = %+v", x)
		}
		if x.Open {
			if x.Board != "Mở" || x.Page != boards[0] {
				t.Errorf("the open board = %+v", x)
			}
			continue
		}
		x.ID = ""
		closed = append(closed, x)
	}
	if len(closed) != 3 || !reflect.DeepEqual(closed[0], closed[1]) || !reflect.DeepEqual(closed[0], closed[2]) || closed[0].Page != "" || closed[0].Card != "" || closed[0].Board != "" {
		t.Errorf("closed pages can be told apart: %+v", closed)
	}
	for _, x := range w.Entries {
		note, hours := "sửa", 0.5
		e.must(e.change(binh, x.ID, Patch{Note: &note, Hours: &hours}))
		e.must(e.Delete(ctx, binh, x.ID))
	}
}

func TestDurationsDaysAndNotes(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	for i, h := range []float64{0.25, 24, 1.1, 0.29, 1.15} {
		if x := e.add(an, board, "k0", h, fmt.Sprintf("2026-12-1%d", i), ""); x.Hours.Float() != h {
			t.Errorf("%v became %v", h, x.Hours)
		}
	}
	e.must(e.clear())
	for range 10 {
		e.add(an, board, "k0", 1.1, "", "")
	}
	if w := e.week(an, ""); w.Total != 1100 || w.Days[4] != 1100 || w.Total.String() != "11" {
		t.Errorf("ten times 1.1 = %v", w.Total)
	}
	long := strings.Repeat("ạ", MaxNote)
	if x := e.add(an, board, "k0", 1, "", "  "+long+" "); x.Note != long {
		t.Errorf("note = %q", x.Note)
	}
	for name, in := range map[string]Input{
		"no hours": {}, "too few": {Hours: 0.24}, "too many": {Hours: 24.01}, "three decimals": {Hours: 1.001}, "tomorrow": {Hours: 1, Day: "2027-01-02"},
		"no day": {Hours: 1, Day: "x"}, "long ago": {Hours: 1, Day: "1999-12-31"}, "long note": {Hours: 1, Note: long + "a"}, "hidden characters": {Hours: 1, Note: "a\u202eb"},
	} {
		in.Page, in.Card = board, "k0"
		_, err := e.Add(ctx, an, in)
		e.refused(name, err, pages.ErrInvalid)
	}
	for i := 11; i < MaxPerDay; i++ {
		e.add(an, board, "k0", 0.25, "", "")
	}
	_, err := e.Add(ctx, an, Input{Page: board, Card: "k0", Hours: 1})
	e.refused("one more on that day", err, pages.ErrInvalid)
	x := e.add(an, board, "k0", 1, "2026-12-31", "")
	today := "2027-01-01"
	e.refused("moving one more to that day", e.change(an, x.ID, Patch{Day: &today}), pages.ErrInvalid)
}

func (e *env) clear() error {
	_, err := e.db.Exec(`DELETE FROM time_log`)
	return err
}

func TestAWeekRunsFromMondayInTheTeamsTimeZone(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	if x := e.add(an, board, "k0", 1, "", ""); x.Day != "2027-01-01" {
		t.Errorf("just after midnight at +07 = %s", x.Day)
	}
	e.add(an, board, "k0", 2, "2026-12-28", "")
	e.add(an, board, "k0", 4, "2026-12-27", "")
	w := e.week(an, "")
	if w.From != "2026-12-28" || w.To != "2027-01-03" || w.Total != 300 || w.Days[0] != 200 || w.Days[4] != 100 || w.Current != w.From {
		t.Errorf("week = %+v", w)
	}
	if w = e.week(an, "2026-12-27"); w.From != "2026-12-21" || w.Total != 400 || w.Days[6] != 400 {
		t.Errorf("the week before = %+v", w)
	}
	e.now = e.now.UTC()
	if x := e.add(an, board, "k0", 1, "", ""); x.Day != "2026-12-31" {
		t.Errorf("the same moment in UTC = %s", x.Day)
	}
	for _, bad := range []string{"x", "2027-13-01", "1999-01-01", "2101-01-01"} {
		_, err := e.Week(ctx, an, bad)
		e.refused(bad, err, pages.ErrInvalid)
	}
}

func TestOneClockAPerson(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	board := e.board(an, "B", `"title":"Một"`, `"title":"Hai"`)
	e.share(an, board, binh, pages.RoleEdit)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() {
			if c, err := e.Start(ctx, an, board, "k0"); err == nil {
				ids[i] = c.ID
			}
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("clocks = %v", ids)
		}
	}
	_, err := e.Start(ctx, an, board, "k1")
	e.refused("a clock on another card", err, pages.ErrInvalid)
	if c, err := e.Start(ctx, binh, board, "k1"); err != nil || c.ID == ids[0] {
		t.Errorf("someone else's clock = %+v %v", c, err)
	}

	e.now = time.Date(2027, 1, 1, 1, 12, 0, 0, ict)
	stops := make([]Entry, 4)
	for i := range stops {
		wg.Go(func() { stops[i], _ = e.Stop(ctx, an, ids[0], 0, "xong") })
	}
	wg.Wait()
	for _, x := range stops {
		if !reflect.DeepEqual(x, stops[0]) || x.Hours != 112 || x.Note != "xong" || x.Title != "Một" {
			t.Errorf("stopped = %+v", stops)
		}
	}
	if w := e.week(an, ""); len(w.Entries) != 1 || w.Clock != nil {
		t.Errorf("after stopping in four tabs = %+v", w)
	}
	next, err := e.Start(ctx, an, board, "k1")
	e.must(err)
	if x, err := e.Stop(ctx, an, ids[0], 0, ""); err != nil || x.ID != ids[0] {
		t.Errorf("an old tab = %+v %v", x, err)
	}
	if c, _ := e.Clock(ctx, an); c == nil || c.ID != next.ID {
		t.Error("an old tab stopped the new clock")
	}
	for _, id := range []string{ids[0], "none"} {
		e.refused("throwing away a clock that is gone", e.Discard(ctx, an, id), pages.ErrInvalid)
	}
	e.refused("throwing away someone else's", e.Discard(ctx, binh, next.ID), pages.ErrInvalid)
	e.must(e.Discard(ctx, an, next.ID))
	_, err = e.Stop(ctx, an, "", 0, "")
	e.refused("stopping nothing", err, pages.ErrInvalid)
}

func TestAClockAsksWhenItCannotKnow(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	for _, x := range []struct {
		ran  time.Duration
		asks bool
		want workload.Hours
	}{{12 * time.Hour, false, 1200}, {12*time.Hour + time.Second, true, 0}, {15 * time.Minute, false, 25}, {14 * time.Minute, true, 0}, {-time.Hour, true, 0}, {90 * 24 * time.Hour, true, 0}} {
		e.must(e.clear())
		e.now = time.Date(2026, 12, 31, 22, 0, 0, 0, ict)
		c, err := e.Start(ctx, an, board, "k0")
		e.must(err)
		e.now = e.now.Add(x.ran)
		if c, err := e.Clock(ctx, an); err != nil || c.Asks != x.asks {
			t.Errorf("after %v: %+v %v", x.ran, c, err)
		}
		got, err := e.Stop(ctx, an, c.ID, 0, "")
		if x.asks {
			e.refused(fmt.Sprint(x.ran), err, pages.ErrInvalid)
			if c, _ := e.Clock(ctx, an); c == nil {
				t.Fatal("the clock is lost")
			}
			_, err = e.Stop(ctx, an, c.ID, 25, "")
			e.refused("25 hours", err, pages.ErrInvalid)
			got, err = e.Stop(ctx, an, c.ID, 7.5, "")
			x.want = 750
		}
		if err != nil || got.Hours != x.want || got.Day != "2026-12-31" {
			t.Errorf("after %v = %+v %v, want %v on the day it started", x.ran, got, err, x.want)
		}
	}
}

func TestAClockCanBeStoppedWhenItsCardOrPageIsGone(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	for name, lose := range map[string]func(string){
		"card":   func(id string) { e.edit(an, id, live.Op{Op: "delete", Coll: "cards", ID: "k0"}) },
		"access": func(id string) { e.must(e.ps.RemoveShare(ctx, an, id, binh.Email)) },
		"trash":  func(id string) { e.must(e.ps.Delete(ctx, an, id)) },
		"purge":  func(id string) { _, err := e.db.Exec(`DELETE FROM pages WHERE id = ?`, id); e.must(err) },
	} {
		board := e.board(an, "Bảng", `"title":"Tên thẻ"`)
		e.share(an, board, binh, pages.RoleEdit)
		c, err := e.Start(ctx, binh, board, "k0")
		e.must(err)
		lose(board)
		seen, err := e.Clock(ctx, binh)
		e.must(err)
		if seen.Title != "" || seen.Open != (name == "card") || !seen.Open && seen.Page+seen.Card+seen.Board != "" {
			t.Errorf("%s: clock = %+v", name, seen)
		}
		e.now = e.now.Add(time.Hour)
		if x, err := e.Stop(ctx, binh, c.ID, 0, "vẫn giữ"); err != nil || x.Hours != 100 || x.Title != "" || x.Note != "vẫn giữ" {
			t.Errorf("%s: stopped = %+v %v", name, x, err)
		}
	}
}

func TestTheCardShowsOwnHoursOnly(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	board := e.board(an, "B", `"title":"Một"`, `"title":"Hai"`)
	e.share(an, board, binh, pages.RoleEdit)
	e.add(an, board, "k0", 5, "", "")
	e.add(binh, board, "k0", 1, "", "")
	e.add(binh, board, "k0", 2, "2026-11-01", "")
	e.add(binh, board, "k1", 4, "", "")
	c, err := e.Card(ctx, binh, board, "k0")
	e.must(err)
	if c.Title != "Một" || c.Total != 300 || len(c.Entries) != 2 || c.Entries[0].Day != "2027-01-01" {
		t.Errorf("card = %+v", c)
	}
}

func TestLoggingWritesNothingAnywhereElse(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	board := e.board(an, "B", `"title":"Việc"`)
	e.share(an, board, binh, pages.RoleEdit)
	dump := func() map[string]string {
		rows, err := e.db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND sql NOT LIKE '%VIRTUAL%' AND name NOT IN ('time_log', 'time_clocks')`)
		e.must(err)
		var names []string
		for rows.Next() {
			var n string
			e.must(rows.Scan(&n))
			names = append(names, n)
		}
		rows.Close()
		out := map[string]string{}
		for _, n := range names {
			rows, err := e.db.Query(`SELECT * FROM "` + n + `"`)
			e.must(err)
			cols, err := rows.Columns()
			e.must(err)
			for rows.Next() {
				vals := make([]any, len(cols))
				for i := range vals {
					vals[i] = new(any)
				}
				e.must(rows.Scan(vals...))
				for _, v := range vals {
					out[n] += fmt.Sprint(*v.(*any), "|")
				}
			}
			rows.Close()
		}
		return out
	}
	_, err := e.Card(ctx, binh, board, "k0")
	e.must(err)
	before := dump()
	if len(before) < 5 {
		t.Fatalf("only %d tables have rows", len(before))
	}
	x, err := e.Add(ctx, binh, Input{Page: board, Card: "k0", Hours: 1, Note: "bí mật"})
	e.must(err)
	_, err = e.Start(ctx, binh, board, "k0")
	e.must(err)
	_, err = e.Stop(ctx, binh, "", 2, "bí mật")
	e.must(err)
	e.must(e.Delete(ctx, binh, x.ID))
	for name, rows := range dump() {
		if rows != before[name] {
			t.Errorf("%s changed:\n%s\n%s", name, before[name], rows)
		}
	}
}

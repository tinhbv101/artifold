package goals

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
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
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

const secret = "Lương kín"

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type counted struct {
	*live.Server
	t     *testing.T
	d     *sql.DB
	views []string
	err   error
	after func()
}

func (c *counted) View(ctx context.Context, uid int64, page, kind string) (live.View, error) {
	if n := c.d.Stats().InUse; n != 0 {
		c.t.Errorf("a source is read while %d connections are taken", n)
	}
	c.views = append(c.views, page)
	if c.err != nil {
		return live.View{}, c.err
	}
	v, err := c.Server.View(ctx, uid, page, kind)
	if c.after != nil {
		c.after()
	}
	return v, err
}

type env struct {
	*Service
	t                        *testing.T
	d                        *sql.DB
	users                    *auth.Store
	ps                       *pages.Service
	srv                      *counted
	notes                    *notify.Store
	now                      time.Time
	audited                  []string
	pushed                   int
	admin, an, binh, em, chi auth.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, now: time.Date(2026, 12, 28, 0, 5, 0, 0, ict)}
	clock := func() time.Time { return e.now }
	kinds := []live.Kind{dashboard.Kind, sheet.Kind, livedb.Kind, tasks.Kind}
	e.users = auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 5}, live.Markers(kinds), clock)
	e.srv = &counted{t: t, d: d, Server: live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{e.ps, e.users}, []byte("k"), kinds, time.Now)}
	e.notes = notify.NewStore(d, clock)
	e.Service = New(Deps{DB: d, Pages: e.ps, Live: e.srv, Notify: e.notes, AdminEmail: "admin@example.com", Now: clock,
		Audit: func(_ context.Context, _ int64, action, page string, details map[string]any) {
			b, _ := json.Marshal(details)
			e.audited = append(e.audited, action+page+" "+string(b))
		},
		Push: func(n []notify.Note) { e.pushed += len(n) }})
	e.admin = e.user("admin@example.com")
	e.admin.IsAdmin = true
	e.an, e.binh, e.em, e.chi = e.user("an@example.com"), e.user("binh@example.com"), e.user("em@example.com"), e.user("chi@example.com")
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

func (e *env) workspace(name string, people ...auth.User) int64 {
	e.t.Helper()
	ws, err := e.ps.CreateWorkspace(ctx, e.admin, name)
	e.check(err)
	for _, u := range people {
		e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws.ID, u.ID, 0))
	}
	return ws.ID
}

func (e *env) page(u auth.User, k live.Kind, seed any) string {
	e.t.Helper()
	b, err := json.Marshal(seed)
	e.check(err)
	p, err := e.ps.Create(ctx, u, secret, []pages.File{{Path: "index.html", Data: []byte(`<script src="` + k.Marker + `"></script>`)}, {Path: k.SeedFile, Data: b}})
	e.check(err)
	return p.ID
}

func cells(kv ...any) (out []any) {
	for i := 0; i < len(kv); i += 2 {
		out = append(out, map[string]any{"set": kv[i], "input": kv[i+1]})
	}
	return out
}

func (e *env) sheet(u auth.User, kv ...any) string {
	e.t.Helper()
	return e.page(u, sheet.Kind, cells(kv...))
}

func (e *env) type_(page string, kv ...any) {
	e.t.Helper()
	b, _ := json.Marshal(cells(kv...))
	var ops []sheet.A1Op
	e.check(json.Unmarshal(b, &ops))
	_, err := e.srv.EditAsSystem(ctx, page, "sheet", 100, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), ops, rand.Text)
	})
	e.check(err)
}

func (e *env) share(u auth.User, page string, with auth.User) {
	e.t.Helper()
	e.check(e.ps.SetShare(ctx, u, page, with.Email, pages.RoleView))
}

func one(value *float64) []ResultInput {
	return []ResultInput{{Title: "Doanh thu", Unit: "tr", Start: 0, Target: 100, Value: value}}
}

func (e *env) make(u auth.User, in Input) Goal {
	e.t.Helper()
	if in.Title == "" {
		in.Title = "Mục tiêu"
	}
	if in.Quarter == "" {
		in.Quarter = quarterOf(e.now)
	}
	if in.Results == nil {
		in.Results = one(nil)
	}
	g, err := e.Create(ctx, u, in)
	e.check(err)
	return g
}

func (e *env) get(u auth.User, id string) Goal {
	e.t.Helper()
	g, err := e.Get(ctx, u, id)
	e.check(err)
	return g
}

func (e *env) bound(u auth.User, g Goal, src Source) Goal {
	e.t.Helper()
	_, err := e.Bind(ctx, u, g.ID, g.Results[0].ID, src, "")
	var ask *AskError
	if !errors.As(err, &ask) {
		e.t.Fatalf("binding does not ask first: %v", err)
	}
	g, err = e.Bind(ctx, u, g.ID, g.Results[0].ID, src, ask.Hash)
	e.check(err)
	return g
}

func (e *env) at(days int, hour int) {
	d := e.now.AddDate(0, 0, days)
	e.now = time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, ict)
}

func shows(r Result) string {
	v := "-"
	if r.Value != nil {
		v = Number("en", *r.Value)
	}
	var days []string
	for _, p := range r.Points {
		days = append(days, p.Day[5:]+"="+Number("en", p.Value))
	}
	return strings.TrimSpace(fmt.Sprint(v, " ", r.State, " ", strings.Join(days, " ")))
}

func (e *env) shows(u auth.User, id, want string) {
	e.t.Helper()
	if got := shows(e.get(u, id).Results[0]); got != want {
		e.t.Errorf("%s reads %q, want %q", u.Name, got, want)
	}
}

func TestWhoSeesAndChangesAGoal(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	team, own := e.make(e.an, Input{Title: "Đội"}), e.make(e.an, Input{Title: "Kín", Workspace: ws, Owner: e.binh.ID})
	list := func(u auth.User) string {
		l, err := e.List(ctx, u, Query{})
		e.check(err)
		var out []string
		for _, g := range l.Goals {
			out = append(out, g.Title)
		}
		return strings.Join(out, " ")
	}
	for who, want := range map[string]string{list(e.an): "Đội Kín", list(e.chi): "Đội", list(e.admin): "Đội"} {
		if who != want {
			t.Errorf("list = %q, want %q", who, want)
		}
	}
	name := "x"
	for _, u := range []auth.User{e.chi, e.admin} {
		if _, err := e.Get(ctx, u, own.ID); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s reads a goal of a workspace: %v", u.Name, err)
		}
		if _, err := e.Update(ctx, u, own.ID, Patch{Title: &name}); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s changes it: %v", u.Name, err)
		}
	}
	if _, err := e.Update(ctx, e.chi, team.ID, Patch{Title: &name}); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("anybody changes a goal of the team: %v", err)
	}
	for _, do := range []error{e.Delete(ctx, e.chi, team.ID), second(e.CheckIn(ctx, e.chi, team.ID, OnTrack, "")), second(e.AddResult(ctx, e.chi, team.ID, one(nil)[0])),
		second(e.SetResult(ctx, e.chi, team.ID, team.Results[0].ID, ResultPatch{Value: num(1)}))} {
		if !errors.Is(do, pages.ErrForbidden) {
			t.Errorf("a reader changes the goal: %v", do)
		}
	}
	for _, u := range []auth.User{e.an, e.binh} {
		_, err := e.Update(ctx, u, own.ID, Patch{Title: &name})
		e.check(err)
	}
	_, err := e.Update(ctx, e.admin, team.ID, Patch{Title: &name})
	e.check(err)
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	if _, err := e.Get(ctx, e.an, own.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the author still sees it after leaving the workspace: %v", err)
	}
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	if _, err := e.Get(ctx, e.an, team.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("someone who left the team reads a goal: %v", err)
	}
	if g := e.get(e.chi, team.ID); g.Author != "an" {
		t.Errorf("the goal lost its author: %+v", g)
	}
	guest := auth.User{ID: e.chi.ID, External: true}
	if _, err := e.List(ctx, guest, Query{}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a guest lists goals: %v", err)
	}
	if _, err := e.People(ctx, guest); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a guest lists people: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestAGoalIsChecked(t *testing.T) {
	e := newEnv(t)
	ws, other := e.workspace("W", e.an), e.workspace("X", e.binh)
	good := Input{Title: "T", Quarter: "2026-Q4", Results: one(nil)}
	for name, change := range map[string]func(*Input){
		"no title":               func(in *Input) { in.Title = " " },
		"a long title":           func(in *Input) { in.Title = strings.Repeat("a", MaxTitle+1) },
		"hidden characters":      func(in *Input) { in.Title = "a\u202eb" },
		"a long note":            func(in *Input) { in.Note = strings.Repeat("a", MaxNote+1) },
		"a past quarter":         func(in *Input) { in.Quarter = "2026-Q3" },
		"a far quarter":          func(in *Input) { in.Quarter = "2028-Q1" },
		"no quarter":             func(in *Input) { in.Quarter = "x" },
		"no result":              func(in *Input) { in.Results = nil },
		"too many results":       func(in *Input) { in.Results = slices.Repeat(one(nil), MaxResults+1) },
		"a target like start":    func(in *Input) { in.Results = []ResultInput{{Title: "R", Start: 5, Target: 5.00001}} },
		"a result without name":  func(in *Input) { in.Results = []ResultInput{{Target: 5}} },
		"an endless target":      func(in *Input) { in.Results = []ResultInput{{Title: "R", Target: 1e300}} },
		"an owner outside":       func(in *Input) { in.Workspace, in.Owner = ws, e.binh.ID },
		"an owner who is no one": func(in *Input) { in.Owner = 999 },
	} {
		in := good
		change(&in)
		if _, err := e.Create(ctx, e.an, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := good
	in.Workspace = other
	if _, err := e.Create(ctx, e.an, in); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a goal in someone else's workspace: %v", err)
	}
	g := e.make(e.an, Input{Quarter: "2027-Q4", Note: "a\nb"})
	if g.Note != "a\nb" || g.Owner.ID != e.an.ID || !g.CanEdit || g.Closed || *g.Progress != 0 {
		t.Errorf("made = %+v", g)
	}
	if err := e.DeleteResult(ctx, e.an, g.ID, g.Results[0].ID); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("the last result is deleted: %v", err)
	}
	for range MaxResults - 1 {
		_, err := e.AddResult(ctx, e.an, g.ID, one(num(50))[0])
		e.check(err)
	}
	if _, err := e.AddResult(ctx, e.an, g.ID, one(nil)[0]); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("an eleventh result: %v", err)
	}
	if g = e.get(e.an, g.ID); *g.Progress != 45 {
		t.Errorf("progress = %d", *g.Progress)
	}
	if _, err := e.SetResult(ctx, e.an, g.ID, g.Results[0].ID, ResultPatch{Target: num(0)}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a target equal to the start: %v", err)
	}
	old, title := g.Version, "Mới"
	_, err := e.Update(ctx, e.an, g.ID, Patch{Title: &title, Version: &old})
	e.check(err)
	if _, err := e.Update(ctx, e.an, g.ID, Patch{Title: &title, Version: &old}); !errors.Is(err, ErrStale) {
		t.Errorf("an old form: %v", err)
	}
	x := e.make(e.an, Input{})
	if _, err := e.SetResult(ctx, e.an, x.ID, g.Results[0].ID, ResultPatch{Value: num(1)}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a result is changed through another goal: %v", err)
	}
	e.check(e.Delete(ctx, e.an, g.ID))
	if _, err := e.Get(ctx, e.an, g.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

func TestTypedNumbersLeaveOnePointADay(t *testing.T) {
	e := newEnv(t)
	g := e.make(e.an, Input{Results: one(num(10))})
	next := e.make(e.an, Input{Quarter: "2027-Q1", Results: one(num(7))})
	set := func(v float64) {
		t.Helper()
		_, err := e.SetResult(ctx, e.an, g.ID, g.Results[0].ID, ResultPatch{Value: &v})
		e.check(err)
	}
	set(20)
	e.at(1, 9)
	e.check(e.Run(ctx))
	e.check(e.Run(ctx))
	set(30)
	e.check(e.Run(ctx))
	e.shows(e.chi, g.ID, "30  12-28=20 12-29=30")
	e.shows(e.chi, next.ID, "7")
	e.at(3, 0)
	e.check(e.Run(ctx))
	e.shows(e.chi, g.ID, "30  12-28=20 12-29=30")
	e.shows(e.chi, next.ID, "7  01-01=7")
	if _, err := e.SetResult(ctx, e.an, g.ID, g.Results[0].ID, ResultPatch{Value: num(99)}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a number of a closed quarter changes: %v", err)
	}
	if g = e.get(e.an, g.ID); !g.Closed || g.CanEdit {
		t.Errorf("closed = %+v", g)
	}
	title := "x"
	for _, err := range []error{second(e.Update(ctx, e.an, g.ID, Patch{Title: &title})), second(e.AddResult(ctx, e.an, g.ID, one(nil)[0])), second(e.CheckIn(ctx, e.an, g.ID, OnTrack, "")), e.DeleteResult(ctx, e.an, g.ID, g.Results[0].ID)} {
		if !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("a closed goal changes: %v", err)
		}
	}
	e.check(e.Delete(ctx, e.an, g.ID))
}

func TestCheckIns(t *testing.T) {
	e := newEnv(t)
	g := e.make(e.an, Input{Owner: e.binh.ID})
	for i, c := range []struct{ status, note string }{{OnTrack, ""}, {AtRisk, "chậm\nhai ngày"}} {
		e.now = e.now.Add(time.Duration(i) * time.Hour)
		_, err := e.CheckIn(ctx, e.binh, g.ID, c.status, c.note)
		e.check(err)
	}
	if _, err := e.CheckIn(ctx, e.binh, g.ID, "x", ""); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("an unknown status: %v", err)
	}
	if _, err := e.CheckIn(ctx, e.binh, g.ID, OnTrack, strings.Repeat("a", MaxNote+1)); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a long note: %v", err)
	}
	g = e.get(e.chi, g.ID)
	if len(g.CheckIns) != 2 || g.CheckIns[0].Note != "chậm\nhai ngày" || g.CheckIns[0].Author != "binh" || g.Latest == nil || g.Latest.Status != AtRisk {
		t.Errorf("check-ins = %+v %+v", g.CheckIns, g.Latest)
	}
	l, err := e.List(ctx, e.chi, Query{})
	e.check(err)
	if l.Goals[0].Latest == nil || l.Goals[0].Latest.Status != AtRisk || l.Goals[0].CheckIns != nil {
		t.Errorf("in the list = %+v", l.Goals[0])
	}
	if all := strings.Join(e.audited, "\n"); strings.Contains(all, "chậm") {
		t.Errorf("the audit log holds a note: %s", all)
	}
}

func TestTheWeeklyReminder(t *testing.T) {
	e := newEnv(t)
	first, _ := e.make(e.an, Input{Owner: e.binh.ID}), e.make(e.an, Input{Owner: e.binh.ID})
	e.make(e.an, Input{})
	run := func(want int) {
		t.Helper()
		e.check(e.Run(ctx))
		e.check(e.Run(ctx))
		items, _, err := e.notes.Feed(ctx, e.ps, e.users, e.binh.ID, 0, 50)
		e.check(err)
		if len(items) != want || e.pushed != want {
			t.Fatalf("%s: %d notes, %d pushed, want %d", e.now, len(items), e.pushed, want)
		}
	}
	e.at(4, 10)
	run(0)
	e.now = time.Date(2026, 12, 28, 10, 0, 0, 0, ict)
	e.check(e.SetReminder(ctx, e.binh, true))
	if on, err := e.Reminder(ctx, e.binh); err != nil || !on {
		t.Errorf("asked = %v %v", on, err)
	}
	run(0)
	e.check(e.SetReminder(ctx, e.binh, false))
	e.check(e.SetReminder(ctx, e.binh, true))
	e.make(e.an, Input{Quarter: "2027-Q1", Owner: e.binh.ID})
	e.at(4, 8)
	run(0)
	e.at(0, 9)
	run(1)
	items, _, _ := e.notes.Feed(ctx, e.ps, e.users, e.binh.ID, 0, 50)
	if text := notify.GoalText("vi", items[0].Note); !strings.Contains(text, "1") || strings.Contains(text, "Mục tiêu") {
		t.Errorf("the notice says %q", text)
	}
	e.check(e.SetReminder(ctx, e.binh, false))
	e.check(e.SetReminder(ctx, e.binh, true))
	run(1)
	e.at(9, 11)
	run(2)
	e.at(5, 11)
	g, err := e.List(ctx, e.binh, Query{Mine: true})
	e.check(err)
	for _, g := range g.Goals {
		_, err := e.CheckIn(ctx, e.binh, g.ID, OnTrack, "")
		e.check(err)
	}
	run(2)
	e.at(7, 11)
	e.check(e.users.RemoveAllowed(ctx, e.binh.Email))
	e.check(e.Run(ctx))
	if e.pushed != 2 {
		t.Error("someone who left is reminded")
	}
	_ = first
}

package goals

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestReopeningAClosedGoal(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	page := e.sheet(e.an, "A1", 100, "A2", 3)
	g := e.bound(e.an, e.make(e.an, Input{Owner: e.binh.ID, Results: append(one(nil), one(num(20))...)}), Source{Page: page, Cell: "A1"})
	rid, typed := g.Results[0].ID, g.Results[1].ID
	if err := second(e.Reopen(ctx, e.an, g.ID, "")); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("an open goal is opened: %v", err)
	}
	e.now = time.Date(2027, 1, 4, 9, 0, 0, 0, ict)
	e.check(e.Run(ctx))
	if g := e.get(e.binh, g.ID); g.CanReopen || !e.get(e.an, g.ID).CanReopen || !e.get(e.admin, g.ID).CanReopen {
		t.Error("the wrong people may open it")
	}
	for _, u := range []auth.User{e.binh, e.chi} {
		if err := second(e.Reopen(ctx, u, g.ID, "")); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s opens it: %v", u.Name, err)
		}
	}
	var ask *AskError
	if err := second(e.Reopen(ctx, e.an, g.ID, "")); !errors.As(err, &ask) || !strings.Contains(ask.Text("vi"), "Mục tiêu") || !strings.Contains(ask.Text("en"), "24") || strings.Contains(ask.Text("vi"), secret) {
		t.Fatalf("opening does not ask: %v", err)
	}
	if err := second(e.Reopen(ctx, e.admin, g.ID, ask.Hash)); !errors.As(err, new(*AskError)) {
		t.Errorf("somebody else uses the answer: %v", err)
	}
	e.srv.views = nil
	g, err := e.Reopen(ctx, e.an, g.ID, ask.Hash)
	e.check(err)
	if g.Closed || !g.Past || !g.CanEdit || g.CanReopen || !g.ReopenedUntil.Equal(e.now.Add(24*time.Hour)) {
		t.Errorf("opened = %+v", g)
	}
	e.type_(page, "A1", 1)
	e.now = e.now.Add(time.Hour)
	e.check(second(e.SetResult(ctx, e.binh, g.ID, typed, ResultPatch{Value: num(60)})))
	e.check(e.Run(ctx))
	g = e.get(e.chi, g.ID)
	if a, b := shows(g.Results[0]), shows(g.Results[1]); a != "100  12-28=100" || b != "60  12-28=20" || *g.Progress != 80 || len(e.srv.views) != 0 {
		t.Errorf("while open = %q %q %d, reads %v", a, b, *g.Progress, e.srv.views)
	}
	if err := second(e.Bind(ctx, e.an, g.ID, typed, Source{Page: page, Cell: "A2"}, "")); !errors.Is(err, pages.ErrInvalid) || errors.As(err, new(*AskError)) {
		t.Errorf("a page is bound after the quarter: %v", err)
	}
	if err := second(e.Update(ctx, e.an, g.ID, Patch{Workspace: &ws})); !errors.Is(err, pages.ErrInvalid) || errors.As(err, new(*AskError)) {
		t.Errorf("it gets other readers after the quarter: %v", err)
	}
	e.now = e.now.Add(24 * time.Hour)
	if err := second(e.SetResult(ctx, e.binh, g.ID, typed, ResultPatch{Value: num(1)})); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("it does not close again: %v", err)
	}
	if err := second(e.Reopen(ctx, e.an, g.ID, ask.Hash)); !errors.As(err, &ask) {
		t.Fatalf("a used answer opens it again: %v", err)
	}
	e.check(second(e.Reopen(ctx, e.an, g.ID, ask.Hash)))
	e.check(second(e.Unbind(ctx, e.binh, g.ID, rid)))
	e.check(second(e.SetResult(ctx, e.binh, g.ID, rid, ResultPatch{Value: num(30)})))
	e.check(e.Run(ctx))
	if s := shows(e.get(e.chi, g.ID).Results[0]); s != "30" {
		t.Errorf("corrected by hand = %q", s)
	}
	if all := strings.Join(e.audited, "\n"); strings.Count(all, "goal_reopen") != 2 {
		t.Errorf("audit = %s", all)
	}
}

type stuck struct{ Live }

func (stuck) View(ctx context.Context, _ int64, _, _ string) (live.View, error) {
	<-ctx.Done()
	return live.View{}, ctx.Err()
}

func TestAScreenDoesNotWaitForASlowSource(t *testing.T) {
	e := newEnv(t)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: e.sheet(e.an, "A1", 40), Cell: "A1"})
	defer func(a, b time.Duration) { screenLimit, runLimit = a, b }(screenLimit, runLimit)
	screenLimit, runLimit = 50*time.Millisecond, 50*time.Millisecond
	works := e.Service.d.Live
	e.Service.d.Live = stuck{works}
	e.now = e.now.Add(time.Hour)
	e.shows(e.chi, g.ID, "40 slow 12-28=40")
	e.at(1, 9)
	e.check(e.Run(ctx))
	e.Service.d.Live = works
	e.shows(e.chi, g.ID, "40 slow 12-28=40")
	e.now = e.now.Add(time.Hour)
	e.shows(e.chi, g.ID, "40  12-28=40 12-29=40")
	gone, cancel := context.WithCancel(ctx)
	e.now = e.now.Add(time.Hour)
	cancel()
	_, _ = e.Get(gone, e.chi, g.ID)
}

type broken struct{ Live }

func (broken) View(context.Context, int64, string, string) (live.View, error) { panic("broken page") }

func TestABrokenSourceDoesNotEndTheJob(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2026, 12, 21, 9, 0, 0, 0, ict)
	bad := e.bound(e.an, e.make(e.an, Input{}), Source{Page: e.sheet(e.an, "A1", 40), Cell: "A1"})
	e.Service.d.Live = broken{e.Service.d.Live}
	e.make(e.binh, Input{})
	e.check(e.SetReminder(ctx, e.binh, true))
	e.at(4, 10)
	if err := e.Run(ctx); err == nil || !strings.Contains(err.Error(), "broken page") || e.pushed != 1 {
		t.Errorf("run = %v, pushed %d", err, e.pushed)
	}
	e.now = e.now.Add(time.Hour)
	e.get(e.chi, bad.ID)
}

func TestAClosedResultWithoutANumberKeepsItsReason(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	e.ops(page, sheet.A1Op{DeleteRows: &sheet.Span{At: 1, Count: 1}})
	e.at(1, 9)
	e.check(e.Run(ctx))
	e.now = time.Date(2027, 1, 4, 9, 0, 0, 0, ict)
	e.check(e.Run(ctx))
	e.shows(e.chi, g.ID, "- cell_gone 12-28=40")
	if e.get(e.chi, g.ID).Results[0].Kept {
		t.Error("it says that a number was kept")
	}
}

type slowOnce struct {
	Live
	page string
}

func (s slowOnce) View(ctx context.Context, uid int64, page, kind string) (live.View, error) {
	if page == s.page {
		<-ctx.Done()
		return live.View{}, ctx.Err()
	}
	return s.Live.View(ctx, uid, page, kind)
}

func TestResultsBehindASlowSourceAreMarkedToo(t *testing.T) {
	e := newEnv(t)
	a, b := e.sheet(e.an, "A1", 40), e.sheet(e.an, "A1", 41)
	g := e.make(e.an, Input{Results: append(one(nil), one(nil)...)})
	for i, page := range []string{a, b} {
		src := Source{Page: page, Cell: "A1"}
		var ask *AskError
		if err := second(e.Bind(ctx, e.an, g.ID, g.Results[i].ID, src, "")); !errors.As(err, &ask) {
			t.Fatal(err)
		}
		e.check(second(e.Bind(ctx, e.an, g.ID, g.Results[i].ID, src, ask.Hash)))
	}
	defer func(d time.Duration) { screenLimit = d }(screenLimit)
	screenLimit = 50 * time.Millisecond
	e.Service.d.Live = slowOnce{e.Service.d.Live, min(a, b)}
	e.now = e.now.Add(time.Hour)
	for i, r := range e.get(e.chi, g.ID).Results {
		if r.State != Slow || r.Value == nil {
			t.Errorf("result %d = %q", i, shows(r))
		}
	}
}

func TestReadersDoNotHoldTheJobBack(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	works := e.Service.d.Live
	defer func(d time.Duration) { screenLimit = d }(screenLimit)
	screenLimit = 0
	e.type_(page, "A1", 90)
	e.now = time.Date(2026, 12, 31, 23, 5, 0, 0, ict)
	e.Service.d.Live = stuck{works}
	e.shows(e.chi, g.ID, "40 slow 12-28=40")
	e.Service.d.Live = works
	e.now = e.now.Add(5 * time.Minute)
	e.check(e.Run(ctx))
	e.shows(e.chi, g.ID, "90  12-28=40 12-31=90")
}

func TestWhatAReopenedGoalAllows(t *testing.T) {
	e := newEnv(t)
	g := e.bound(e.an, e.make(e.an, Input{Results: append(one(nil), one(num(20))...)}), Source{Page: e.sheet(e.an, "A1", 100), Cell: "A1"})
	kept, typed := g.Results[0].ID, g.Results[1]
	page := g.Results[0].PageID
	e.now = time.Date(2027, 1, 4, 9, 0, 0, 0, ict)
	e.check(e.Run(ctx))
	var ask *AskError
	if err := second(e.Reopen(ctx, e.an, g.ID, "")); !errors.As(err, &ask) {
		t.Fatal(err)
	}
	e.check(second(e.Reopen(ctx, e.an, g.ID, ask.Hash)))
	for name, err := range map[string]error{
		"a new result":  second(e.AddResult(ctx, e.an, g.ID, one(num(1))[0])),
		"less results":  e.DeleteResult(ctx, e.an, g.ID, typed.ID),
		"a kept result": e.DeleteResult(ctx, e.an, g.ID, kept),
		"another start": second(e.SetResult(ctx, e.an, g.ID, typed.ID, ResultPatch{Start: num(5)})),
		"another end":   second(e.SetResult(ctx, e.an, g.ID, kept, ResultPatch{Target: num(1000), Value: nil})),
	} {
		if !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := second(e.Bind(ctx, e.an, g.ID, typed.ID, Source{Page: page, Cell: "A1"}, "")); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a page is bound: %v", err)
	}
	title := "Tên mới"
	e.check(second(e.SetResult(ctx, e.an, g.ID, typed.ID, ResultPatch{Title: &title, Start: &typed.Start, Target: &typed.Target, Value: num(60)})))
	e.check(second(e.Update(ctx, e.an, g.ID, Patch{Title: &title})))
	e.check(second(e.CheckIn(ctx, e.an, g.ID, Statuses[0], "xong")))
	e.check(second(e.Unbind(ctx, e.an, g.ID, kept)))
	e.check(second(e.SetResult(ctx, e.an, g.ID, kept, ResultPatch{Value: num(30)})))
	if g := e.get(e.chi, g.ID); len(g.Results) != 2 || *g.Progress != 45 || g.Title != title || g.Results[1].Title != title {
		t.Errorf("reopened = %+v", g)
	}
}

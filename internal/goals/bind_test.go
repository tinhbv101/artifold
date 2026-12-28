package goals

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func (e *env) told(u auth.User, id string) string {
	e.t.Helper()
	b, err := json.Marshal(e.get(u, id).JSON("https://app.test"))
	e.check(err)
	return string(b)
}

func TestBindingAsksFirstAndNamesSourceAndReaders(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kinh doanh", e.an, e.binh)
	page := e.sheet(e.an, "B2", 40.123456)
	g := e.make(e.an, Input{Workspace: ws})
	rid := g.Results[0].ID
	src := Source{Page: page, Cell: "B2"}
	_, err := e.Bind(ctx, e.an, g.ID, rid, src, "")
	var ask *AskError
	if !errors.As(err, &ask) || errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("bind = %v", err)
	}
	for _, lang := range []string{"vi", "en"} {
		if text := ask.Text(lang); !strings.Contains(text, secret) || !strings.Contains(text, " B2 ") || !strings.Contains(text, "Kinh doanh") || !strings.Contains(text, "40") {
			t.Errorf("asked in %s: %s", lang, text)
		}
	}
	if r := e.get(e.an, g.ID).Results[0]; r.Bound {
		t.Error("bound before the answer")
	}
	for name, other := range map[string]func() error{
		"another cell": func() error {
			return second(e.Bind(ctx, e.an, g.ID, rid, Source{Page: page, Cell: "B3"}, ask.Hash))
		},
		"another goal": func() error {
			x := e.make(e.an, Input{Workspace: ws})
			return second(e.Bind(ctx, e.an, x.ID, x.Results[0].ID, src, ask.Hash))
		},
		"other readers": func() error {
			team := int64(0)
			_, err := e.Update(ctx, e.an, g.ID, Patch{Workspace: &team})
			e.check(err)
			defer func() { _, err := e.Update(ctx, e.an, g.ID, Patch{Workspace: &ws}); e.check(err) }()
			return second(e.Bind(ctx, e.an, g.ID, rid, src, ask.Hash))
		},
	} {
		var again *AskError
		if err := other(); !errors.As(err, &again) {
			t.Errorf("the answer is good for %s: %v", name, err)
		}
	}
	g, err = e.Bind(ctx, e.an, g.ID, rid, src, ask.Hash)
	e.check(err)
	if r := g.Results[0]; shows(r) != "40.1235  12-28=40.1235" || r.Binder != "an" || r.PageTitle != secret || *g.Progress != 40 {
		t.Errorf("bound = %+v", r)
	}
	body := e.told(e.binh, g.ID)
	for _, leak := range []string{secret, page, "B2"} {
		if strings.Contains(body, leak) {
			t.Errorf("a reader who cannot open the source gets %q: %s", leak, body)
		}
	}
	if !strings.Contains(body, `"value":40.1235`) || !strings.Contains(body, `"binder":"an"`) {
		t.Errorf("the reader gets %s", body)
	}
	if all := strings.Join(e.audited, "\n"); strings.Contains(all, secret) || strings.Contains(all, page) || strings.Contains(all, "40.12") || !strings.Contains(all, "goal_bind") {
		t.Errorf("audit = %s", all)
	}
	if _, err := e.SetResult(ctx, e.binh, g.ID, rid, ResultPatch{Value: num(1)}); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("a reader types over it: %v", err)
	}
	if _, err := e.SetResult(ctx, e.an, g.ID, rid, ResultPatch{Value: num(1)}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a number is typed over a bound one: %v", err)
	}
}

func TestBindingTheSamePlaceAgainKeepsTheDays(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.make(e.an, Input{})
	src := Source{Page: page, Cell: "A1"}
	var ask *AskError
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, "")); !errors.As(err, &ask) {
		t.Fatal(err)
	}
	for _, confirm := range []string{ask.Hash, ask.Hash, ""} {
		_, err := e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, confirm)
		e.check(err)
		e.at(1, 9)
		e.check(e.Run(ctx))
	}
	e.shows(e.an, g.ID, "40  12-28=40 12-29=40 12-30=40 12-31=40")
	if n := strings.Count(strings.Join(e.audited, "\n"), "goal_bind"); n != 1 {
		t.Errorf("bound %d times in the audit log", n)
	}
}

func TestOnlyWhatTheBinderOpensCanBeBound(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 1)
	html, err := e.ps.Create(ctx, e.an, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	e.check(err)
	base := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Ghi chú", "type": "text"}}})
	mine, theirs := e.make(e.an, Input{}), e.make(e.binh, Input{})
	hidden := second(e.Bind(ctx, e.binh, theirs.ID, theirs.Results[0].ID, Source{Page: page, Cell: "A1"}, ""))
	none := second(e.Bind(ctx, e.binh, theirs.ID, theirs.Results[0].ID, Source{Page: "nope", Cell: "A1"}, ""))
	if !errors.Is(hidden, pages.ErrInvalid) || none == nil || hidden.Error() != none.Error() {
		t.Errorf("a hidden page (%v) differs from none (%v)", hidden, none)
	}
	for _, src := range []Source{{Page: page}, {Page: page, Cell: "A1:B2"}, {Page: page, Cell: "x"}, {Page: page, Cell: "Khác!A1"}, {Page: page, Cell: "A1", Agg: "sum"}, {Page: html.ID, Cell: "A1"},
		{Page: base}, {Page: base, Agg: "avg"}, {Page: base, Agg: "sum"}, {Page: base, Agg: "sum", Column: "Ghi chú"}, {Page: base, Agg: "sum", Column: "x"}, {Page: base, Agg: "count", View: "x"}, {Page: base, Agg: "count", Column: "Ghi chú"}} {
		if err := second(e.Bind(ctx, e.an, mine.ID, mine.Results[0].ID, src, "")); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%+v: %v", src, err)
		}
	}
	if err := second(e.Bind(ctx, e.an, theirs.ID, theirs.Results[0].ID, Source{Page: page, Cell: "A1"}, "")); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("a reader binds: %v", err)
	}
}

func TestDatabasesAndBoards(t *testing.T) {
	e := newEnv(t)
	base := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Giờ", "type": "number"}, map[string]any{"name": "Việc", "type": "text"}},
		"rows":  []any{map[string]any{"title": "a", "values": map[string]any{"Giờ": 4}}, map[string]any{"title": "b", "values": map[string]any{"Giờ": 2.5}}, map[string]any{"title": "c"}},
		"views": []any{map[string]any{"name": "Tất cả", "type": "table"}}})
	board := e.page(e.an, tasks.Kind, map[string]any{"columns": []any{map[string]any{"title": "Làm"}, map[string]any{"title": "Xong"}, map[string]any{"title": "Lưu", "done": 1}, map[string]any{"title": "xong", "done": 0}},
		"cards": []any{map[string]any{"title": "a", "column": 0}, map[string]any{"title": "b", "column": 1}, map[string]any{"title": "c", "column": 2}, map[string]any{"title": "d", "column": 3}, map[string]any{"title": "e", "column": 0}, map[string]any{"title": "f", "column": 0}}})
	empty := e.page(e.an, tasks.Kind, map[string]any{})
	for name, c := range map[string]struct {
		src  Source
		want string
	}{
		"sum":            {Source{Page: base, Agg: "sum", Column: "giờ"}, "6.5  12-28=6.5"},
		"sum in a view":  {Source{Page: base, Agg: "sum", Column: "Giờ", View: "tất cả"}, "6.5  12-28=6.5"},
		"count":          {Source{Page: base, Agg: "count"}, "3  12-28=3"},
		"done cards":     {Source{Page: board}, "33.3333  12-28=33.3333"},
		"an empty board": {Source{Page: empty}, "- none"},
	} {
		g := e.bound(e.an, e.make(e.an, Input{}), c.src)
		if got := shows(g.Results[0]); got != c.want {
			t.Errorf("%s = %q, want %q", name, got, c.want)
		}
	}
}

func TestTheSourceNumberFollowsLinkedPagesNever(t *testing.T) {
	e := newEnv(t)
	other := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Tiền", "type": "number"}}, "rows": []any{map[string]any{"title": "x", "values": map[string]any{"Tiền": 99}}}})
	base := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Giờ", "type": "number"}}, "rows": []any{map[string]any{"title": "a", "values": map[string]any{"Giờ": 4}}}})
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: base, Agg: "sum", Column: "Giờ"})
	for id, data := range map[string]string{"p1": `{"at":"a5","name":"Giờ","type":"rollup","rollup":{"rel":"rel","fn":"sum","prop":"p1"}}`, "rel": `{"at":"a6","name":"Nối","type":"relation","target":"` + other + `"}`} {
		if _, err := e.d.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_at, updated_by) VALUES (?, 'props', ?, ?, 90, 1, ?)
			ON CONFLICT DO UPDATE SET data = excluded.data`, base, id, data, e.an.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.d.Exec(`UPDATE live_records SET data = json_set(data, '$.rel', json('["r1"]')) WHERE page_id = ? AND coll = 'rows'`, base); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	e.shows(e.an, g.ID, "- column_gone 12-28=4")
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, Source{Page: base, Agg: "sum", Column: "Giờ"}, "")); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a column fed by another database is bound: %v", err)
	}
	if slices.Contains(e.srv.views, other) {
		t.Error("the linked database was read")
	}
}

type world struct {
	*env
	page string
	ws   int64
	goal Goal
}

func newWorld(t *testing.T) world {
	t.Helper()
	e := newEnv(t)
	w := world{env: e, page: e.sheet(e.em, "A1", 40)}
	w.ws = e.workspace("W", e.an, e.binh, e.em)
	e.share(e.em, w.page, e.an)
	e.share(e.em, w.page, e.binh)
	w.goal = e.bound(e.an, e.make(e.an, Input{Workspace: w.ws, Owner: e.binh.ID}), Source{Page: w.page, Cell: "A1"})
	e.shows(e.binh, w.goal.ID, "40  12-28=40")
	return w
}

func waysToLoseAccess() map[string]func(w world) func() {
	return map[string]func(w world) func(){
		"the share is taken back": func(w world) func() {
			w.check(w.ps.RemoveShare(ctx, w.em, w.page, w.an.Email))
			return func() { w.share(w.em, w.page, w.an) }
		},
		"the page goes to the trash": func(w world) func() {
			w.check(w.ps.Delete(ctx, w.em, w.page))
			return func() {
				err := w.ps.Restore(ctx, w.em, w.page, "")
				var grows *pages.AudienceError
				if errors.As(err, &grows) {
					err = w.ps.Restore(ctx, w.em, w.page, grows.Hash)
				}
				w.check(err)
			}
		},
		"the binder leaves the team": func(w world) func() {
			w.check(w.users.RemoveAllowed(ctx, w.an.Email))
			return func() { w.check(w.users.AddAllowed(ctx, w.an.Email)) }
		},
		"the binder leaves the workspace": func(w world) func() {
			w.check(w.ps.RemoveWorkspaceMember(ctx, w.admin, w.ws, w.an.ID, 0))
			return func() { w.check(w.ps.AddWorkspaceMember(ctx, w.admin, w.ws, w.an.ID, 0)) }
		},
		"the page is purged": func(w world) func() {
			_, err := w.d.Exec(`DELETE FROM pages WHERE id = ?`, w.page)
			w.check(err)
			return nil
		},
		"the binder is purged": func(w world) func() {
			_, err := w.d.Exec(`UPDATE goal_results SET bound_by = NULL`)
			w.check(err)
			return nil
		},
	}
}

func TestTheNumberStopsWithTheBindersAccess(t *testing.T) {
	for name, stop := range waysToLoseAccess() {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			e := w.env
			back := stop(w)
			e.at(1, 9)
			reads := len(e.srv.views)
			e.check(e.Run(ctx))
			e.shows(e.binh, w.goal.ID, "- stopped")
			e.shows(e.em, w.goal.ID, "- stopped")
			if len(e.srv.views) != reads {
				t.Error("the source is still read")
			}
			got := e.get(e.binh, w.goal.ID)
			if got.Progress != nil || got.LeftOut != 1 || name != "the binder is purged" && got.Results[0].Binder != "an" {
				t.Errorf("the goal = %+v", got)
			}
			l, err := e.List(ctx, e.binh, Query{})
			e.check(err)
			if shows(l.Goals[0].Results[0]) != "- stopped" {
				t.Errorf("the list = %+v", l.Goals[0])
			}
			if back != nil {
				back()
				e.shows(e.binh, w.goal.ID, "40  12-28=40 12-29=40")
			}
		})
	}
}

func TestAnEditNeverMovesABindingToSomebodyElse(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40, "A2", 7)
	g := e.bound(e.an, e.make(e.an, Input{Owner: e.binh.ID}), Source{Page: page, Cell: "A1"})
	rid, title := g.Results[0].ID, "Tên khác"
	_, err := e.SetResult(ctx, e.binh, g.ID, rid, ResultPatch{Title: &title, Target: num(80)})
	e.check(err)
	_, err = e.Update(ctx, e.binh, g.ID, Patch{Title: &title})
	e.check(err)
	if r := e.get(e.binh, g.ID).Results[0]; r.Binder != "an" || r.Title != title || shows(r) != "40  12-28=40" {
		t.Errorf("after an edit = %+v", r)
	}
	for _, src := range []Source{{Page: page, Cell: "A1"}, {Page: page, Cell: "A2"}} {
		if err := second(e.Bind(ctx, e.binh, g.ID, rid, src, "")); !errors.Is(err, pages.ErrInvalid) || strings.Contains(err.Error(), secret) {
			t.Errorf("an editor who cannot open the page points it at %s: %v", src.Cell, err)
		}
	}
	e.at(1, 9)
	e.share(e.an, page, e.binh)
	g = e.bound(e.binh, g, Source{Page: page, Cell: "A2"})
	if r := g.Results[0]; r.Binder != "binh" || shows(r) != "7  12-29=7" {
		t.Errorf("taken over = %+v", r)
	}
	e.check(e.ps.RemoveShare(ctx, e.an, page, e.binh.Email))
	e.shows(e.an, g.ID, "- stopped")
	_, err = e.Unbind(ctx, e.an, g.ID, rid)
	e.check(err)
	e.shows(e.an, g.ID, "-")
	var left int
	e.check(e.d.QueryRow(`SELECT (SELECT count(*) FROM goal_points) + (SELECT count(*) FROM goal_results WHERE value IS NOT NULL OR place <> '' OR page_id IS NOT NULL)`).Scan(&left))
	if left != 0 {
		t.Error("the number stays in the database after it was let go")
	}
}

func TestTheBinderTakesTheNumberBackWithoutTheRightToEdit(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.binh, Input{Owner: e.an.ID}), Source{Page: page, Cell: "A1"})
	_, err := e.Update(ctx, e.binh, g.ID, Patch{Owner: &e.binh.ID})
	e.check(err)
	rid := g.Results[0].ID
	if err := second(e.Unbind(ctx, e.chi, g.ID, rid)); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("a reader lets go of it: %v", err)
	}
	if g := e.get(e.an, g.ID); g.CanEdit || !g.Results[0].CanUnbind {
		t.Errorf("the binder sees %+v", g)
	}
	_, err = e.Unbind(ctx, e.an, g.ID, rid)
	e.check(err)
	e.shows(e.binh, g.ID, "-")
}

func TestMovingAGoalNeverWidensWhoSeesABoundNumber(t *testing.T) {
	e := newEnv(t)
	one, two, team := e.workspace("Một", e.an, e.binh, e.admin), e.workspace("Hai", e.an, e.binh, e.admin), int64(0)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{Workspace: one, Owner: e.binh.ID}), Source{Page: page, Cell: "A1"})
	for _, u := range []auth.User{e.binh, e.admin} {
		for _, to := range []int64{team, two} {
			err := second(e.Update(ctx, u, g.ID, Patch{Workspace: &to}))
			var ask *AskError
			if !errors.Is(err, pages.ErrInvalid) || errors.As(err, &ask) || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "an") {
				t.Errorf("%s moves it to %d: %v", u.Name, to, err)
			}
		}
	}
	err := second(e.Update(ctx, e.an, g.ID, Patch{Workspace: &team}))
	var ask *AskError
	if !errors.As(err, &ask) || !strings.Contains(ask.Text("vi"), secret) || !strings.Contains(ask.Text("vi"), "Cả đội") {
		t.Fatalf("the binder moves it: %v", err)
	}
	if err := second(e.Update(ctx, e.an, g.ID, Patch{Workspace: &two, Confirm: ask.Hash})); !errors.As(err, new(*AskError)) {
		t.Errorf("the answer is good for another place: %v", err)
	}
	if err := second(e.Update(ctx, e.binh, g.ID, Patch{Workspace: &team, Confirm: ask.Hash})); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("somebody else uses the answer: %v", err)
	}
	e.shows(e.binh, g.ID, "40  12-28=40")
	_, err = e.Update(ctx, e.an, g.ID, Patch{Workspace: &team, Confirm: ask.Hash})
	e.check(err)
	e.shows(e.chi, g.ID, "40  12-28=40")
	_, err = e.Update(ctx, e.binh, g.ID, Patch{Workspace: &two})
	e.check(err)
	_, err = e.Update(ctx, e.binh, g.ID, Patch{Workspace: &team})
	e.check(err)
	e.shows(e.chi, g.ID, "40  12-28=40")
}

func TestTheDailyJob(t *testing.T) {
	e := newEnv(t)
	page, other := e.sheet(e.an, "A1", 1, "A2", 2), e.sheet(e.an, "A1", 5)
	e.share(e.an, page, e.binh)
	a := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	b := e.bound(e.binh, e.make(e.binh, Input{}), Source{Page: page, Cell: "A2"})
	c := e.bound(e.an, e.make(e.an, Input{}), Source{Page: other, Cell: "A1"})
	run := func(want int) {
		t.Helper()
		e.srv.views = nil
		e.check(e.Run(ctx))
		if len(e.srv.views) != want {
			t.Fatalf("%s: %d reads, want %d", e.now, len(e.srv.views), want)
		}
	}
	run(0)
	e.at(1, 9)
	e.type_(page, "A1", 10, "A2", 20)
	run(2)
	run(0)
	e.shows(e.chi, a.ID, "10  12-28=1 12-29=10")
	e.shows(e.chi, b.ID, "20  12-28=2 12-29=20")
	e.type_(page, "A1", 11, "A2", "chưa rõ")
	e.at(0, 23)
	run(2)
	run(0)
	e.shows(e.chi, a.ID, "11  12-28=1 12-29=11")
	e.shows(e.chi, b.ID, "- none 12-28=2 12-29=20")
	e.at(1, 9)
	e.srv.err = errors.New("busy")
	if err := e.Run(ctx); err == nil {
		t.Error("a failed read is not told")
	}
	e.srv.err = nil
	run(0)
	e.now = e.now.Add(time.Hour)
	run(2)
	e.shows(e.chi, c.ID, "5  12-28=5 12-29=5 12-30=5")
}

func TestClosingAQuarterFreezesTheNumbers(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	e.type_(page, "A1", 55)
	e.now = time.Date(2026, 12, 31, 23, 30, 0, 0, ict)
	e.check(e.Run(ctx))
	e.type_(page, "A1", 90)
	e.now = time.Date(2027, 1, 1, 0, 5, 0, 0, ict)
	e.srv.views = nil
	e.check(e.Run(ctx))
	e.shows(e.chi, g.ID, "55  12-28=40 12-31=55")
	if got := e.get(e.an, g.ID); !got.Closed || *got.Progress != 55 || len(e.srv.views) != 0 {
		t.Errorf("closed = %+v, reads %v", got, e.srv.views)
	}
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, Source{Page: page, Cell: "A1"}, "")); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a closed goal is bound: %v", err)
	}
	e.now = e.now.In(time.UTC)
	if got := e.get(e.an, g.ID); got.Closed {
		t.Error("a server at UTC closes the quarter seven hours early")
	}
	e.now = time.Date(2027, 1, 5, 9, 0, 0, 0, ict)
	e.check(e.ps.Delete(ctx, e.an, page))
	e.shows(e.chi, g.ID, "55  12-28=40 12-31=55")
}

func TestAReadThatEndsAfterTheQuarterOrAfterARebindIsDropped(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40, "A2", 1)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	e.type_(page, "A1", 90)
	e.now = time.Date(2026, 12, 31, 23, 59, 0, 0, ict)
	e.srv.after = func() { e.now = time.Date(2027, 1, 1, 0, 1, 0, 0, ict) }
	e.check(e.Run(ctx))
	e.srv.after = nil
	e.shows(e.chi, g.ID, "40  12-28=40")

	next := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	e.at(1, 9)
	e.srv.after = func() {
		e.srv.after = nil
		e.bound(e.an, next, Source{Page: page, Cell: "A2"})
	}
	e.check(e.Run(ctx))
	e.shows(e.chi, next.ID, "1  01-02=1")
}

func TestNumbersOfASourceThatCannotBeShown(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	for input, want := range map[any]string{"": "- none", "=1/0": "- none", "chữ": "- none", "=10^300": "- too_large", 12: "12"} {
		e.type_(page, "A1", input)
		e.now = e.now.Add(2 * time.Minute)
		if got := shows(e.get(e.chi, g.ID).Results[0]); !strings.HasPrefix(got, want) {
			t.Errorf("%v shows %q, want %q", input, got, want)
		}
		if _, err := json.Marshal(e.get(e.chi, g.ID).JSON("")); err != nil {
			t.Error(err)
		}
	}
	known := shows(e.get(e.chi, g.ID).Results[0])
	e.srv.err = sheet.ErrReadBusy
	e.now = e.now.Add(2 * time.Minute)
	if got := shows(e.get(e.chi, g.ID).Results[0]); got != known {
		t.Errorf("a busy server changes %q to %q", known, got)
	}
}

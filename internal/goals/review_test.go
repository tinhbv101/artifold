package goals

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func (e *env) ops(page string, ops ...sheet.A1Op) {
	e.t.Helper()
	_, err := e.srv.EditAsSystem(ctx, page, "sheet", 1000, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), ops, rand.Text)
	})
	e.check(err)
}

func (e *env) sql(query string, args ...any) {
	e.t.Helper()
	res, err := e.d.Exec(query, args...)
	e.check(err)
	if n, _ := res.RowsAffected(); n == 0 {
		e.t.Fatalf("%s changed nothing", query)
	}
}

func (e *env) tab(page string) string {
	e.t.Helper()
	v, err := e.srv.Server.View(ctx, e.an.ID, page, "sheet")
	e.check(err)
	return sheet.Load(v.Records).Tabs()[0].Name
}

func TestABoundCellIsNeverItsNeighbour(t *testing.T) {
	const gone = "- cell_gone 12-28=40"
	for name, c := range map[string]struct {
		change func(e *env, page, tab string)
		want   string
		cell   string
	}{
		"a row above":     {func(e *env, p, _ string) { e.ops(p, sheet.A1Op{InsertRows: &sheet.Span{At: 1, Count: 1}}) }, "40  12-28=40", "B3"},
		"a column before": {func(e *env, p, _ string) { e.ops(p, sheet.A1Op{InsertCols: &sheet.Span{At: 1, Count: 1}}) }, "40  12-28=40", "C2"},
		"the row":         {func(e *env, p, _ string) { e.ops(p, sheet.A1Op{DeleteRows: &sheet.Span{At: 2, Count: 1}}) }, gone, ""},
		"the column":      {func(e *env, p, _ string) { e.ops(p, sheet.A1Op{DeleteCols: &sheet.Span{At: 2, Count: 1}}) }, gone, ""},
		"another name":    {func(e *env, p, tab string) { e.ops(p, sheet.A1Op{RenameTab: []string{tab, "Khác"}}) }, "40  12-28=40", "Khác!B2"},
		"the tab": {func(e *env, p, tab string) {
			e.ops(p, sheet.A1Op{AddTab: "Lương"}, sheet.A1Op{Tab: "Lương", Set: "B2", Input: 999}, sheet.A1Op{DeleteTab: tab})
		}, gone, ""},
		"another first tab": {func(e *env, p, _ string) {
			e.ops(p, sheet.A1Op{AddTab: "Lương"}, sheet.A1Op{Tab: "Lương", Set: "B2", Input: 999})
			e.sql(`UPDATE live_records SET data = json_set(data, '$.tabs', json_array(json_extract(data, '$.tabs[1]'), json_extract(data, '$.tabs[0]'))) WHERE page_id = ? AND coll = 'meta' AND id = 'sheet'`, p)
			if e.tab(p) != "Lương" {
				e.t.Fatal("the tab did not move")
			}
		}, "40  12-28=40", "B2"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			page := e.sheet(e.an, "B1", 111, "B2", 40, "B3", 222, "C2", 333)
			tab := e.tab(page)
			g := e.make(e.an, Input{})
			var ask *AskError
			if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, Source{Page: page, Cell: "B2"}, "")); !errors.As(err, &ask) || !strings.Contains(ask.Text("vi"), tab) || !strings.Contains(ask.Text("en"), tab) {
				t.Errorf("the question does not name the tab %q: %v", tab, err)
			}
			g = e.bound(e.an, g, Source{Page: page, Cell: "B2"})
			c.change(e, page, tab)
			e.now = e.now.Add(time.Hour)
			e.shows(e.chi, g.ID, c.want)
			if text := e.told(e.an, g.ID); !strings.Contains(text, c.cell+`"`) {
				t.Errorf("the source is not at %q: %s", c.cell, text)
			}
		})
	}
	e := newEnv(t)
	page := e.sheet(e.an, "B1", 111, "B2", 40)
	g := e.make(e.an, Input{})
	src := Source{Page: page, Cell: "B2"}
	var ask, again *AskError
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, "")); !errors.As(err, &ask) {
		t.Fatal(err)
	}
	e.ops(page, sheet.A1Op{InsertRows: &sheet.Span{At: 1, Count: 1}})
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, ask.Hash)); !errors.As(err, &again) || !strings.Contains(again.Text("vi"), "111") {
		t.Errorf("the answer is good for the cell that moved in: %v", err)
	}
}

func TestADatabaseNumberNeverCoversMoreThanWasAgreed(t *testing.T) {
	const (
		filter = `UPDATE live_records SET data = json_set(data, '$.filters', json('%s')) WHERE page_id = ? AND coll = 'views'`
		prop   = `UPDATE live_records SET data = json('%s') WHERE page_id = ? AND coll = 'props' AND id = '%s'`
		drop   = `DELETE FROM live_records WHERE page_id = ? AND coll = '%s' AND id LIKE '%s'`
	)
	for name, c := range map[string]struct{ filter, change, want string }{
		"the filter column goes":           {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(drop, "props", "p2"), "- filter_gone 12-28=4"},
		"the filter column is a checkbox":  {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(prop, `{"at":"a2","name":"Việc","type":"checkbox"}`, "p2"), "- filter_gone 12-28=4"},
		"the filter column holds numbers":  {`[{"prop":"p2","op":"neq","val":"y"}]`, fmt.Sprintf(prop, `{"at":"a2","name":"Việc","type":"number"}`, "p2"), "- filter_gone 12-28=4"},
		"the option of the filter is gone": {`[{"prop":"p2","op":"neq","val":"y"}]`, fmt.Sprintf(prop, `{"at":"a2","name":"Việc","type":"select","options":[{"id":"o","name":"x"}]}`, "p2"), "- filter_gone 12-28=4"},
		"the view goes":                    {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(drop, "views", "%"), "- view_gone 12-28=4"},
		"the column goes":                  {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(drop, "props", "p1"), "- column_gone 12-28=4"},
		"the column holds text":            {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(prop, `{"at":"a1","name":"Giờ","type":"text"}`, "p1"), "- column_gone 12-28=4"},
		"no row is left":                   {`[{"prop":"p2","op":"eq","val":"x"}]`, fmt.Sprintf(drop, "rows", "%"), "0  12-28=0"},
		"nothing changes":                  {`[{"prop":"p2","op":"eq","val":"x"},{"prop":"title","op":"notempty"},{"prop":"p1","op":"gt","val":1}]`, "", "4  12-28=4"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			page := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Giờ", "type": "number"}, map[string]any{"name": "Việc", "type": "text"}},
				"rows":  []any{map[string]any{"title": "a", "values": map[string]any{"Giờ": 4, "Việc": "x"}}, map[string]any{"title": "b", "values": map[string]any{"Giờ": 900, "Việc": "y"}}},
				"views": []any{map[string]any{"name": "Của tôi", "type": "table"}}})
			_, err := e.srv.Server.View(ctx, e.an.ID, page, livedb.Kind.Name)
			e.check(err)
			e.sql(fmt.Sprintf(filter, c.filter), page)
			g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Agg: Sum, Column: "Giờ", View: "Của tôi"})
			e.shows(e.chi, g.ID, "4  12-28=4")
			if c.change != "" {
				e.sql(c.change, page)
			}
			e.now = e.now.Add(time.Hour)
			e.shows(e.chi, g.ID, c.want)
		})
	}
}

func heavy() (kv []any) {
	kv = append(kv, "Z1000", 1, "AC1", 0)
	sum := "=IF($AC$1=1," + strings.TrimSuffix(strings.Repeat("SUM(A1:Z1000)+", 100), "+") + ",0)"
	for i := range 90 {
		kv = append(kv, fmt.Sprintf("AB%d", i+1), sum)
	}
	return kv
}

func TestAFilterColumnOfAnotherTypeStopsTheNumber(t *testing.T) {
	const (
		prop   = `UPDATE live_records SET data = json('%s') WHERE page_id = ? AND coll = 'props' AND id = 'p2'`
		values = `UPDATE live_records SET data = json_set(data, '$.p2', json(CASE WHEN json_extract(data, '$.p1') = 4 THEN '%s' ELSE '%s' END)) WHERE page_id = ? AND coll = 'rows'`
		filter = `UPDATE live_records SET data = json_set(data, '$.filters', json('%s')) WHERE page_id = ? AND coll = 'views'`
		column = `{"at":"a2","name":"Việc","type":"%s"%s}`
		choice = `,"options":[{"id":"x","name":"X"},{"id":"y","name":"Y"}]`
	)
	for name, c := range map[string]struct{ from, options, mine, other, filter, to string }{
		"a person to a number":        {"person", "", `[1]`, `[2]`, `[{"prop":"p2","op":"neq","val":"2"}]`, "number"},
		"a person to text":            {"person", "", `[1]`, `[2]`, `[{"prop":"p2","op":"neq","val":"2"}]`, "text"},
		"several choices to text":     {"multi", choice, `["x"]`, `["y"]`, `[{"prop":"p2","op":"neq","val":"y"}]`, "text"},
		"a checkbox to text":          {"checkbox", "", `null`, `1`, `[{"prop":"p2","op":"empty"}]`, "text"},
		"text, and the column summed": {"text", "", `"x"`, `"y"`, `[{"prop":"p2","op":"eq","val":"x"},{"prop":"p1","op":"gt","val":1}]`, "url"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			page := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Giờ", "type": "number"}, map[string]any{"name": "Việc", "type": "text"}},
				"rows":  []any{map[string]any{"title": "a", "values": map[string]any{"Giờ": 4, "Việc": "x"}}, map[string]any{"title": "b", "values": map[string]any{"Giờ": 900, "Việc": "y"}}},
				"views": []any{map[string]any{"name": "Của tôi", "type": "table"}}})
			_, err := e.srv.Server.View(ctx, e.an.ID, page, livedb.Kind.Name)
			e.check(err)
			typed := func(kind, options string) { e.sql(fmt.Sprintf(prop, fmt.Sprintf(column, kind, options)), page) }
			typed(c.from, c.options)
			e.sql(fmt.Sprintf(values, c.mine, c.other), page)
			e.sql(fmt.Sprintf(filter, c.filter), page)
			src := Source{Page: page, Agg: Sum, Column: "Giờ", View: "Của tôi"}
			g := e.bound(e.an, e.make(e.an, Input{}), src)
			e.shows(e.chi, g.ID, "4  12-28=4")
			e.now = e.now.Add(time.Hour)
			e.shows(e.chi, g.ID, "4  12-28=4")
			typed(c.to, "")
			for range 2 {
				e.now = e.now.Add(time.Hour)
				e.shows(e.chi, g.ID, "- filter_gone 12-28=4")
			}
			if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, "")); err == nil {
				t.Error("binding again with the new type does not ask")
			}
			typed(c.from, c.options)
			e.now = e.now.Add(time.Hour)
			e.shows(e.chi, g.ID, "4  12-28=4")
		})
	}
}

func TestAnAnswerIsForTheTypesOfTheFilterColumns(t *testing.T) {
	e := newEnv(t)
	page := e.page(e.an, livedb.Kind, map[string]any{"props": []any{map[string]any{"name": "Giờ", "type": "number"}, map[string]any{"name": "Việc", "type": "text"}},
		"rows":  []any{map[string]any{"title": "a", "values": map[string]any{"Giờ": 4, "Việc": "x"}}},
		"views": []any{map[string]any{"name": "V", "type": "table"}}})
	_, err := e.srv.Server.View(ctx, e.an.ID, page, livedb.Kind.Name)
	e.check(err)
	filter := `UPDATE live_records SET data = json_set(data, '$.filters', json('[{"prop":"%s","op":"notempty"}]')) WHERE page_id = ? AND coll = 'views'`
	typed := `UPDATE live_records SET data = json_set(data, '$.type', '%s') WHERE page_id = ? AND coll = 'props' AND id = 'p2'`
	e.sql(fmt.Sprintf(filter, "p2"), page)
	src := Source{Page: page, Agg: Count, View: "V"}
	g := e.make(e.an, Input{})
	var ask, again *AskError
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, "")); !errors.As(err, &ask) {
		t.Fatal(err)
	}
	e.sql(fmt.Sprintf(typed, "url"), page)
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, ask.Hash)); !errors.As(err, &again) {
		t.Fatalf("the answer is good for another type: %v", err)
	}
	e.sql(fmt.Sprintf(filter, "p1"), page)
	g = e.bound(e.an, g, src)
	e.sql(fmt.Sprintf(filter, "p2"), page)
	e.now = e.now.Add(time.Hour)
	e.shows(e.chi, g.ID, "1  12-28=1")
	if g, err = e.Bind(ctx, e.an, g.ID, g.Results[0].ID, src, ""); err != nil {
		t.Errorf("the same place asks again: %v", err)
	}
	e.sql(fmt.Sprintf(typed, "text"), page)
	e.now = e.now.Add(time.Hour)
	e.shows(e.chi, g.ID, "- filter_gone 12-28=1")
}

func TestAHeavySourceIsReadOnceAndKeepsItsLastNumber(t *testing.T) {
	e := newEnv(t)
	page, light := e.sheet(e.an, append(heavy(), "A1", 40, "A2", 41, "A3", 42)...), e.sheet(e.an, "A1", 1, "A2", 2)
	g := e.make(e.an, Input{Results: append(append(one(nil), one(nil)...), append(one(nil), one(nil)...)...)})
	for i, src := range []Source{{Page: page, Cell: "A1"}, {Page: light, Cell: "A1"}, {Page: page, Cell: "A2"}, {Page: light, Cell: "A2"}} {
		var ask *AskError
		if err := second(e.Bind(ctx, e.an, g.ID, g.Results[i].ID, src, "")); !errors.As(err, &ask) {
			t.Fatal(err)
		}
		e.check(second(e.Bind(ctx, e.an, g.ID, g.Results[i].ID, src, ask.Hash)))
	}
	e.type_(page, "A1", 50, "AC1", 1)
	e.now = e.now.Add(time.Hour)
	e.srv.views = nil
	began := time.Now()
	got := e.get(e.chi, g.ID)
	if len(e.srv.views) != 2 {
		t.Errorf("opened with %d reads of 2 pages", len(e.srv.views))
	}
	for i, want := range []string{"40 slow 12-28=40", "1  12-28=1", "41 slow 12-28=41", "2  12-28=2"} {
		if s := shows(got.Results[i]); s != want {
			t.Errorf("result %d = %q, want %q", i, s, want)
		}
	}
	if !got.Results[0].ReadAt.Equal(time.Date(2026, 12, 27, 17, 5, 0, 0, time.UTC)) {
		t.Errorf("the kept number is from %s", got.Results[0].ReadAt)
	}
	e.get(e.binh, g.ID)
	if len(e.srv.views) != 2 {
		t.Error("the next reader reads it again")
	}
	e.at(1, 9)
	e.srv.views = nil
	e.check(e.Run(ctx))
	e.check(e.Run(ctx))
	if len(e.srv.views) != 2 {
		t.Errorf("the job reads %d times", len(e.srv.views))
	}
	if s := shows(e.get(e.chi, g.ID).Results[0]); s != "40 slow 12-28=40" {
		t.Errorf("after the job = %q", s)
	}
	t.Logf("took %s", time.Since(began))
	e.type_(page, "AC1", 0)
	e.now = e.now.Add(time.Hour)
	if s := shows(e.get(e.chi, g.ID).Results[0]); s != "50  12-28=40 12-29=50" {
		t.Errorf("once it is light again = %q", s)
	}
	if err := second(e.Bind(ctx, e.an, g.ID, g.Results[0].ID, Source{Page: e.sheet(e.an, append(heavy(), "AC1", 1)...), Cell: "A1"}, "")); !errors.Is(err, pages.ErrInvalid) || strings.Contains(err.Error(), "Trang!B2") {
		t.Errorf("a heavy page is bound: %v", err)
	}
}

func TestAnAnswerWorksOnceAndForWhatWasThere(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 100, "B1", 5)
	e.share(e.an, page, e.binh)
	g := e.make(e.an, Input{Owner: e.binh.ID})
	rid := g.Results[0].ID
	asked := func(cell string) (ask *AskError) {
		t.Helper()
		if err := second(e.Bind(ctx, e.an, g.ID, rid, Source{Page: page, Cell: cell}, "")); !errors.As(err, &ask) {
			t.Fatal(err)
		}
		return ask
	}
	old := asked("A1")
	g = e.bound(e.binh, g, Source{Page: page, Cell: "B1"})
	var again *AskError
	if err := second(e.Bind(ctx, e.an, g.ID, rid, Source{Page: page, Cell: "A1"}, old.Hash)); !errors.As(err, &again) || !strings.Contains(again.Text("vi"), "binh") {
		t.Errorf("an old answer replaces a colleague's number: %v", err)
	}
	e.shows(e.chi, g.ID, "5  12-28=5")
	now := asked("A1")
	e.check(second(e.Bind(ctx, e.an, g.ID, rid, Source{Page: page, Cell: "A1"}, now.Hash)))
	e.check(second(e.Unbind(ctx, e.binh, g.ID, rid)))
	for _, hash := range []string{old.Hash, now.Hash} {
		if err := second(e.Bind(ctx, e.an, g.ID, rid, Source{Page: page, Cell: "A1"}, hash)); !errors.As(err, &again) {
			t.Errorf("a used answer binds again: %v", err)
		}
	}
	one, two := e.workspace("Một", e.an, e.binh), e.workspace("Hai", e.an, e.binh)
	x := e.bound(e.an, e.make(e.an, Input{Workspace: one}), Source{Page: page, Cell: "A1"})
	move := func(to int64, confirm string) error {
		return second(e.Update(ctx, e.an, x.ID, Patch{Workspace: &to, Confirm: confirm}))
	}
	var there, back *AskError
	if err := move(two, ""); !errors.As(err, &there) {
		t.Fatal(err)
	}
	e.check(move(two, there.Hash))
	if err := move(one, ""); !errors.As(err, &back) {
		t.Fatal(err)
	}
	e.check(move(one, back.Hash))
	if err := move(two, there.Hash); !errors.As(err, &again) {
		t.Errorf("a used answer moves it again: %v", err)
	}
}

func TestAClosedQuarterKeepsWhatWasShown(t *testing.T) {
	const kept = "40  12-28=40"
	next := time.Date(2027, 1, 1, 0, 5, 0, 0, ict)
	for name, stop := range waysToLoseAccess() {
		t.Run(name+" later", func(t *testing.T) {
			w := newWorld(t)
			w.now = next
			w.check(w.Run(ctx))
			back := stop(w)
			w.now = next.Add(time.Hour)
			w.srv.views = nil
			w.check(w.Run(ctx))
			w.shows(w.binh, w.goal.ID, kept)
			w.shows(w.em, w.goal.ID, kept)
			if g := w.get(w.binh, w.goal.ID); g.Progress == nil || *g.Progress != 40 || g.Results[0].CanUnbind {
				t.Errorf("closed = %+v", g)
			}
			l, err := w.List(ctx, w.binh, Query{Quarter: "2026-Q4"})
			w.check(err)
			if r := l.Goals[0].Results[0]; r.Value == nil || *r.Value != 40 {
				t.Errorf("listed = %+v", r)
			}
			if _, err := w.Get(ctx, w.chi, w.goal.ID); !errors.Is(err, pages.ErrNotFound) {
				t.Errorf("a person outside sees it: %v", err)
			}
			if back != nil {
				back()
				w.type_(w.page, "A1", 77)
				w.now = next.AddDate(0, 0, 3)
				w.check(w.Run(ctx))
				w.shows(w.binh, w.goal.ID, kept)
			}
			if len(w.srv.views) != 0 {
				t.Error("the source is read after the quarter")
			}
		})
		t.Run(name+" before", func(t *testing.T) {
			w := newWorld(t)
			back := stop(w)
			w.now = next
			w.check(w.Run(ctx))
			w.check(w.Run(ctx))
			w.shows(w.binh, w.goal.ID, "- stopped")
			if back != nil {
				back()
				w.shows(w.binh, w.goal.ID, "- stopped")
			}
			var left int
			w.check(w.d.QueryRow(`SELECT (SELECT count(*) FROM goal_points) + (SELECT count(*) FROM goal_results WHERE value IS NOT NULL)`).Scan(&left))
			if left != 0 {
				t.Error("a stopped number stays in the database")
			}
		})
	}
}

func TestNobodyLetsGoOfAFrozenNumber(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 100)
	g := e.bound(e.an, e.make(e.binh, Input{Owner: e.an.ID, Results: append(one(nil), one(num(100))...)}), Source{Page: page, Cell: "A1"})
	e.check(second(e.Update(ctx, e.binh, g.ID, Patch{Owner: &e.binh.ID})))
	for _, run := range []bool{false, true} {
		e.now = time.Date(2027, 1, 1, 0, 5, 0, 0, ict)
		if run {
			e.check(e.Run(ctx))
		}
		for _, u := range []string{"an", "binh", "admin"} {
			who := map[string]error{"an": second(e.Unbind(ctx, e.an, g.ID, g.Results[0].ID)), "binh": second(e.Unbind(ctx, e.binh, g.ID, g.Results[0].ID)), "admin": second(e.Unbind(ctx, e.admin, g.ID, g.Results[0].ID))}[u]
			if !errors.Is(who, pages.ErrInvalid) {
				t.Errorf("%s lets go of it, the job ran %v: %v", u, run, who)
			}
		}
		if got := e.get(e.chi, g.ID); *got.Progress != 100 {
			t.Errorf("progress = %d", *got.Progress)
		}
	}
}

func TestOneFailedReminderDoesNotStopTheOthers(t *testing.T) {
	e := newEnv(t)
	e.now = time.Date(2027, 1, 8, 9, 30, 0, 0, ict)
	e.make(e.an, Input{})
	e.make(e.binh, Input{})
	e.check(e.SetReminder(ctx, e.an, true))
	e.check(e.SetReminder(ctx, e.binh, true))
	_, err := e.d.Exec(fmt.Sprintf(`CREATE TRIGGER no_note BEFORE INSERT ON notifications WHEN NEW.user_id = %d BEGIN SELECT RAISE(ABORT, 'no'); END`, e.an.ID))
	e.check(err)
	if err := e.Run(ctx); err == nil || e.pushed != 1 {
		t.Errorf("pushed %d, %v", e.pushed, err)
	}
	_, err = e.d.Exec(`DROP TRIGGER no_note`)
	e.check(err)
	e.check(e.Run(ctx))
	if e.pushed != 2 {
		t.Errorf("pushed %d after it works again", e.pushed)
	}
}

func TestAFailingSourceIsTriedOnceAMinute(t *testing.T) {
	e := newEnv(t)
	page := e.sheet(e.an, "A1", 40)
	g := e.bound(e.an, e.make(e.an, Input{}), Source{Page: page, Cell: "A1"})
	e.now = e.now.Add(time.Hour)
	e.srv.err, e.srv.views = errors.New("down"), nil
	for range 5 {
		e.shows(e.chi, g.ID, "40  12-28=40")
	}
	if len(e.srv.views) != 1 {
		t.Errorf("%d reads", len(e.srv.views))
	}
	e.srv.err, e.now = nil, e.now.Add(2*time.Minute)
	e.type_(page, "A1", 41)
	e.shows(e.chi, g.ID, "41  12-28=41")
}

func TestABinderWithoutANameWhoLeftIsNotShownByAddress(t *testing.T) {
	e := newEnv(t)
	g := e.bound(e.an, e.make(e.binh, Input{Owner: e.an.ID}), Source{Page: e.page(e.an, tasks.Kind, map[string]any{}), Cell: ""})
	e.sql(`UPDATE users SET name = '' WHERE id = ?`, e.an.ID)
	if b := e.get(e.chi, g.ID).Results[0].Binder; b != e.an.Email {
		t.Errorf("a member is called %q", b)
	}
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	if b := e.get(e.chi, g.ID).Results[0].Binder; b != "" {
		t.Errorf("someone who left is called %q", b)
	}
}

func TestTheAuditLogTellsWhichResultAndWhichReaders(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an)
	g := e.bound(e.an, e.make(e.an, Input{Workspace: ws}), Source{Page: e.sheet(e.an, "A1", 1), Cell: "A1"})
	var ask *AskError
	team := int64(0)
	if err := second(e.Update(ctx, e.an, g.ID, Patch{Workspace: &team})); !errors.As(err, &ask) {
		t.Fatal(err)
	}
	e.check(second(e.Update(ctx, e.an, g.ID, Patch{Workspace: &team, Confirm: ask.Hash})))
	all := strings.Join(e.audited, "\n")
	for _, want := range []string{`goal_bind {"id":"` + g.ID + `","result":"` + g.Results[0].ID, fmt.Sprintf(`"from":%d`, ws), `"to":0`} {
		if !strings.Contains(all, want) {
			t.Errorf("%s is not in %s", want, all)
		}
	}
}

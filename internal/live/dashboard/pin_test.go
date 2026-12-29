package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const salesSeed = `[{"rename_tab":["Trang tính 1","Thu"]},{"tab":"Thu","set":"A1","inputs":[["Tháng","Bán","Chi"],["T1",1,10],["T2",2,20],["T3",3,30]]},{"add_tab":"Khác"},{"tab":"Khác","set":"A1","inputs":[["Khác",900],["x",900]]}]`

func (e *env) sales(t *testing.T, u auth.User) string {
	t.Helper()
	return e.page(t, u, `<script src="_rt/sheet@1.js"></script>`, []byte(salesSeed))
}

func (e *env) sheetOps(t *testing.T, page, ops string) {
	t.Helper()
	var a1 []sheet.A1Op
	if err := json.Unmarshal([]byte(ops), &a1); err != nil {
		t.Fatal(err)
	}
	n := 0
	_, err := e.srv.EditAsSystem(context.Background(), page, sheet.Kind.Name, 1000, func(seq int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), a1, func() string { n++; return fmt.Sprintf("n%d-%d", seq, n) })
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) firstTabLast(t *testing.T, page string) {
	t.Helper()
	_, err := e.srv.EditAsSystem(context.Background(), page, sheet.Kind.Name, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
		tabs := sheet.Load(recs).Tabs()
		ids, _ := json.Marshal([]string{tabs[1].ID, tabs[0].ID})
		return []live.Op{{Op: "patch", Coll: "meta", ID: "sheet", Fields: map[string]json.RawMessage{"tabs": ids}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) source(t *testing.T, id string) *Source {
	t.Helper()
	v, err := e.srv.View(context.Background(), e.owner.ID, e.dash, Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range Load(v.Records).Cards {
		if c.ID == id {
			return c.Source
		}
	}
	t.Fatalf("no card %s", id)
	return nil
}

func (e *env) put(t *testing.T, u auth.User, id, typ, title string, s Source) {
	t.Helper()
	data, err := json.Marshal(Card{Type: typ, W: 3, H: 2, Title: title, Source: &s})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.write(t, u, live.Op{Op: "set", Coll: "cards", ID: id, Data: data}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) results(t *testing.T) map[string]Result {
	t.Helper()
	e.svc.mu.Lock()
	clear(e.svc.shared)
	e.svc.mu.Unlock()
	return e.compute(t, e.owner.ID, false).Cards
}

func TestACardFollowsItsCells(t *testing.T) {
	for _, c := range []struct {
		name, ops string
		move      bool
		want      map[string]string
		now       string
	}{
		{"nothing", ``, false, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "B3"},
		{"row above", `[{"tab":"Thu","insert_rows":{"at":1,"count":2}},{"tab":"Thu","set":"B2","input":500}]`, false, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "B5"},
		{"column before", `[{"tab":"Thu","insert_cols":{"at":2,"count":1}},{"tab":"Thu","set":"B3","input":500}]`, false, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "C3"},
		{"first tab moved", ``, true, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "Thu!B3"},
		{"tab renamed", `[{"rename_tab":["Thu","Đã thu"]}]`, false, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "B3"},
		{"last row deleted", `[{"tab":"Thu","delete_rows":{"at":4,"count":1}}]`, false, map[string]string{"cell": "2", "sum": "3", "open": "3", "whole": "30", "chart": "T1,T2:10,20"}, "B3"},
		{"cell deleted", `[{"tab":"Thu","delete_rows":{"at":3,"count":1}}]`, false, map[string]string{"cell": "lost", "sum": "4", "open": "4", "whole": "40", "chart": "T1,T3:10,30"}, ""},
		{"column deleted", `[{"tab":"Thu","delete_cols":{"at":3,"count":1}}]`, false, map[string]string{"cell": "2", "sum": "6", "open": "6", "whole": "lost", "chart": "lost"}, "B3"},
		{"tab deleted", `[{"delete_tab":"Thu"}]`, false, map[string]string{"cell": "lost", "sum": "lost", "open": "lost", "whole": "lost", "chart": "lost"}, ""},
		{"row added inside the open range", `[{"tab":"Thu","set":"B7","input":4}]`, false, map[string]string{"cell": "2", "sum": "6", "open": "10", "whole": "60", "chart": "T1,T2,T3:10,20,30"}, "B3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			src := e.sales(t, e.owner)
			e.put(t, e.owner, "cell", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B3", Agg: "sum"})
			e.put(t, e.owner, "sum", "kpi", "", Source{Page: src, Kind: "sheet", Range: "b2:B4", Agg: "sum"})
			e.put(t, e.owner, "open", "kpi", "", Source{Page: src, Kind: "sheet", Range: "Thu!B2:B5000", Agg: "sum"})
			e.put(t, e.owner, "whole", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A1:C4", Agg: "sum", Col: "c"})
			e.put(t, e.owner, "chart", "chart", "", Source{Page: src, Kind: "sheet", Range: "A1:C4", Chart: "bar", Label: "A", Series: []string{"C"}})
			if err := e.setPublic(e.owner, 1); err != nil {
				t.Fatal(err)
			}
			if c.ops != "" {
				e.sheetOps(t, src, c.ops)
			}
			if c.move {
				e.firstTabLast(t, src)
			}
			got := map[string]string{}
			cards := e.results(t)
			for id, r := range cards {
				switch {
				case r.Error == errLost.Error():
					got[id] = "lost"
				case r.Value != nil:
					got[id] = fmt.Sprint(*r.Value)
				case r.Error != "" || len(r.Series) != 1:
					got[id] = fmt.Sprintf("%+v", r)
				default:
					labels, values := "", ""
					for i, l := range r.Labels {
						sep := map[bool]string{true: ","}[i > 0]
						labels, values = labels+sep+l, values+sep+fmt.Sprint(*r.Series[0].Values[i])
					}
					got[id] = labels + ":" + values
				}
			}
			for id, want := range c.want {
				if got[id] != want {
					t.Errorf("%s = %s, want %s", id, got[id], want)
				}
			}
			now := ""
			if m := cards["cell"].Meta; m != nil && m.Now != nil {
				now = m.Now.Range
			}
			if now != c.now {
				t.Errorf("the cell is now %q, want %q", now, c.now)
			}
			for id, r := range e.compute(t, e.owner.ID, true).Cards {
				if r.Meta != nil || r.Error != "" && r.Error != unreadable || c.want[id] == "lost" && (r.Error == "" || r.Value != nil || r.Series != nil) {
					t.Errorf("visitors get %s = %+v", id, r)
				}
			}
		})
	}
}

func TestEditingACardAfterItsCellsMoved(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.share(t, src, e.editor, pages.RoleView)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B4", Agg: "sum"})
	stored := e.source(t, "c")
	if stored.At == nil {
		t.Fatal("the range is not pinned")
	}
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`)
	value := func() string {
		r := e.results(t)["c"]
		if r.Value == nil {
			return r.Error
		}
		return fmt.Sprint(*r.Value)
	}

	e.put(t, e.editor, "c", "kpi", "Tên mới", *stored)
	if by := e.binder(t, "c"); by != e.owner.ID || value() != "6" {
		t.Errorf("a new title: binder %d, value %s", by, value())
	}
	e.put(t, e.editor, "c", "kpi", "Tên mới", Source{Page: src, Kind: "sheet", Range: "B3:B5", Agg: "sum"})
	if by := e.binder(t, "c"); by != e.owner.ID || value() != "6" {
		t.Errorf("the range as it is shown now: binder %d, value %s", by, value())
	}
	e.put(t, e.editor, "c", "kpi", "Tên mới", Source{Page: src, Kind: "sheet", Range: "B2:B4", Agg: "sum"})
	if by := e.binder(t, "c"); by != e.editor.ID || value() != "3" {
		t.Errorf("the old address typed on purpose: binder %d, value %s", by, value())
	}
	if err := e.write(t, e.editor, live.Op{Op: "patch", Coll: "cards", ID: "c", Fields: map[string]json.RawMessage{"source": json.RawMessage(`{"page":"` + src + `","kind":"sheet","range":"C3","agg":"max"}`)}}); err != nil {
		t.Fatal(err)
	}
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`)
	if value() != "10" {
		t.Errorf("a patched source = %s", value())
	}
	undo, _ := json.Marshal(stored)
	if err := e.write(t, e.owner, live.Op{Op: "patch", Coll: "cards", ID: "c", Fields: map[string]json.RawMessage{"source": undo}}); err != nil {
		t.Fatal(err)
	}
	if value() != "6" {
		t.Errorf("after undoing the changes = %s", value())
	}
}

func TestACardWithoutAPinGetsOneWhenItIsShown(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	card := func(id, rng string) live.Op {
		return live.Op{Op: "set", Coll: "cards", ID: id, Data: json.RawMessage(fmt.Sprintf(`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"by":%d,"source":{"page":%q,"kind":"sheet","range":%q,"agg":"sum"}}`, e.owner.ID, src, rng))}
	}
	if _, err := e.srv.EditAsSystem(context.Background(), e.dash, Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{card("old", "B3"), card("wrong", "Mất!B3")}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if e.source(t, "old").At != nil {
		t.Fatal("already pinned")
	}
	e.compute(t, e.viewer.ID, false)
	if e.source(t, "old").At != nil {
		t.Error("a reader who may not view the sheet pinned it")
	}
	if err := e.ps.Lock(context.Background(), e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	if v := e.results(t)["old"].Value; v == nil || *v != 2 {
		t.Errorf("first look = %v", v)
	}
	if e.source(t, "old").At == nil || e.source(t, "wrong").At != nil || e.binder(t, "old") != e.owner.ID {
		t.Errorf("after the first look: %+v, %+v, binder %d", e.source(t, "old"), e.source(t, "wrong"), e.binder(t, "old"))
	}
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`)
	if v := e.results(t)["old"].Value; v == nil || *v != 2 {
		t.Errorf("after a new row = %v", v)
	}
	seq := func() int64 {
		v, err := e.srv.View(context.Background(), e.owner.ID, e.dash, Kind.Name)
		if err != nil {
			t.Fatal(err)
		}
		return v.Seq
	}
	before := seq()
	e.results(t)
	if seq() != before {
		t.Error("every look writes the dashboard again")
	}
}

func (e *env) reading(t *testing.T, id string) string {
	t.Helper()
	r := e.results(t)[id]
	if r.Value == nil {
		return r.Error
	}
	return fmt.Sprint(*r.Value)
}

func TestRestoringACardFromBeforeItsPinKeepsItsCells(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	bare := json.RawMessage(fmt.Sprintf(`{"page":%q,"kind":"sheet","range":"B3","agg":"sum"}`, src))
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B3", Agg: "sum"})
	stored, _ := json.Marshal(e.source(t, "c"))
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`)
	v, err := e.srv.View(context.Background(), e.owner.ID, src, sheet.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	card := []live.Record{{Coll: "cards", ID: "c", Data: json.RawMessage(fmt.Sprintf(`{"source":%s}`, stored))}}
	settle := func(a live.Author) string {
		ops, err := Settle(a, func(string) ([]live.Record, error) { return card, nil }, func(string) ([]live.Record, error) { return v.Records, nil },
			[]live.Op{{Op: "patch", Coll: "cards", ID: "c", Fields: map[string]json.RawMessage{"source": bare}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(ops[0].Fields["source"])
	}
	if got := settle(live.Author{ID: 1, Restore: true}); got != string(stored) {
		t.Errorf("a restore stores %s, want %s", got, stored)
	}
	if got := settle(live.Author{ID: 1}); got == string(stored) {
		t.Error("an address typed by a person is taken for the old cells")
	}
}

func TestALostCardWrittenBackStaysLost(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B3", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","delete_rows":{"at":3,"count":1}}]`)
	s := *e.source(t, "c")
	s.Agg = "max"
	e.put(t, e.owner, "c", "kpi", "Tên", s)
	if got := e.reading(t, "c"); got != errLost.Error() {
		t.Errorf("a lost card written back shows %s", got)
	}
	s.Range = "B2"
	e.put(t, e.owner, "c", "kpi", "Tên", s)
	if got := e.reading(t, "c"); got != "1" {
		t.Errorf("a new range with the old pin shows %s", got)
	}
}

func TestCellsPastTheEdgeArePinnedOnlyOnceTheyExist(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "col", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A1:ZZ4", Agg: "sum", Col: "ZZ"})
	e.put(t, e.owner, "row", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B90000", Agg: "sum"})
	if e.source(t, "col").At != nil || e.source(t, "row").At != nil {
		t.Error("cells that do not exist are pinned")
	}
}

func TestSettleReadsNoSheetItsWriterMayNotView(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B3", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`)
	for _, rng := range []string{"B4", "Thu!B4", "B5"} {
		patch := json.RawMessage(fmt.Sprintf(`{"page":%q,"kind":"sheet","range":%q,"agg":"sum"}`, src, rng))
		if err := e.write(t, e.editor, live.Op{Op: "patch", Coll: "cards", ID: "c", Fields: map[string]json.RawMessage{"source": patch}}); err == nil {
			t.Errorf("a guess of %s by one who may not view the sheet is taken", rng)
		}
	}
}

func TestCompactionKeepsTheEndsOfAPinnedRange(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B4", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","delete_rows":{"at":4,"count":1}}]`)
	if _, err := sheet.Compact(context.Background(), e.srv, src, time.Now().Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := e.reading(t, "c"); got != "3" {
		t.Errorf("after compaction the card shows %s", got)
	}
}

func (e *env) now(t *testing.T, id string) Source {
	t.Helper()
	r := e.results(t)[id]
	if r.Meta == nil || r.Meta.Now == nil {
		t.Fatalf("%s has no address now: %+v", id, r)
	}
	return *r.Meta.Now
}

const rowAbove = `[{"tab":"Thu","insert_rows":{"at":1,"count":1}}]`

func TestAnAddressReadEarlierStillNamesItsCells(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.share(t, src, e.editor, pages.RoleView)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A2:C3", Agg: "sum", Col: "C"})
	e.sheetOps(t, src, rowAbove)
	read := e.now(t, "c")
	e.sheetOps(t, src, rowAbove)

	e.put(t, e.editor, "c", "kpi", "Tên", read)
	if by := e.binder(t, "c"); by != e.owner.ID || e.reading(t, "c") != "30" {
		t.Errorf("written back: binder %d, value %s", by, e.reading(t, "c"))
	}
	table := read
	table.Agg, table.Col = "", ""
	e.put(t, e.owner, "c", "table", "", table)
	r := e.results(t)["c"]
	if r.Error != "" || fmt.Sprint(r.Head) != "[T1 1 10]" {
		t.Errorf("as a table it reads %+v", r)
	}
	e.sheetOps(t, src, `[{"tab":"Thu","delete_cols":{"at":3,"count":1}}]`)
	if r := e.results(t)["c"]; r.Error != "" {
		t.Errorf("a column the table no longer names stops it: %s", r.Error)
	}
}

func TestAPinDoesNotFollowACardToAnotherSheet(t *testing.T) {
	e := newEnv(t)
	src, other := e.sales(t, e.owner), e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B3", Agg: "sum"})
	e.put(t, e.owner, "o", "kpi", "", Source{Page: other, Kind: "sheet", Range: "B3", Agg: "sum"})
	e.sheetOps(t, other, rowAbove)
	s := *e.source(t, "c")
	s.Page = other
	e.put(t, e.owner, "c", "kpi", "", s)
	if got := e.reading(t, "c"); got != "1" {
		t.Errorf("B3 of the other sheet = %s, want 1", got)
	}
}

func TestRowsInsertedInARangePastTheEndStayInIt(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	v, err := e.srv.View(context.Background(), e.owner.ID, src, sheet.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	g := sheet.Load(v.Records)
	rows, _ := g.Extent(g.Tabs()[0].ID)
	e.sheetOps(t, src, fmt.Sprintf(`[{"tab":"Thu","set":"B%d","input":1000}]`, rows))
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: fmt.Sprintf("B2:B%d", rows+1), Agg: "sum"})
	before := e.reading(t, "c")
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":3,"count":5}}]`)
	if got := e.reading(t, "c"); got != before {
		t.Errorf("after rows inside it the range sums to %s, want %s", got, before)
	}
}

func TestABatchOverManySheets(t *testing.T) {
	recs := []live.Record{{Coll: "tabs", ID: "t", Data: json.RawMessage(`{"name":"T","at":"a0"}`)}}
	batch := func(n int) []live.Op {
		var ops []live.Op
		for i := range n {
			ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: fmt.Sprint("c", i), Data: json.RawMessage(fmt.Sprintf(`{"source":{"page":"p%d","kind":"sheet","range":"B3"}}`, i))})
		}
		return ops
	}
	none := func(string) ([]live.Record, error) { return nil, nil }
	page := func(string) ([]live.Record, error) { return recs, nil }
	if _, err := Settle(live.Author{ID: 1}, none, page, batch(maxSettled)); err != nil {
		t.Error(err)
	}
	if _, err := Settle(live.Author{ID: 1}, none, page, batch(maxSettled+1)); err == nil {
		t.Error("a batch over the limit is taken")
	}
	if _, err := Settle(live.Author{ID: 1, Restore: true}, none, page, batch(maxSettled+1)); err != nil {
		t.Errorf("a restore over the limit: %v", err)
	}
}

func TestTheSameCellsSentWithoutAPinKeepTheBinder(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.share(t, src, e.editor, pages.RoleView)
	e.put(t, e.owner, "open", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B5000", Agg: "sum"})
	e.put(t, e.owner, "shrunk", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B4", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","set":"B300","input":4},{"tab":"Thu","delete_rows":{"at":4,"count":1}}]`)
	for _, id := range []string{"open", "shrunk"} {
		s := e.now(t, id)
		s.At = nil
		e.put(t, e.editor, id, "kpi", "Tên", s)
		if by := e.binder(t, id); by != e.owner.ID {
			t.Errorf("%s: %s sent back has binder %d", id, s.Range, by)
		}
	}
}

func TestALostRangeStaysLostWhenItsColumnIsUnknown(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A2:C4", Agg: "sum", Col: "C"})
	s := *e.source(t, "c")
	s.Col = "B"
	e.sheetOps(t, src, `[{"delete_tab":"Thu"}]`)
	e.put(t, e.owner, "c", "kpi", "", s)
	if got := e.reading(t, "c"); got != errLost.Error() {
		t.Errorf("a card on a deleted tab reads %s", got)
	}
}

func TestRestoringAnotherOperationKeepsThePinnedCells(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A2:C3", Agg: "sum", Col: "C"})
	stored := *e.source(t, "c")
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":1,"count":1}},{"tab":"Thu","insert_cols":{"at":1,"count":1}}]`)
	v, err := e.srv.View(context.Background(), e.owner.ID, src, sheet.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	g := sheet.Load(v.Records)
	raw, _ := json.Marshal(stored)
	restore := func(s Source) (Source, error) {
		t.Helper()
		out, err := settled(s, &stored, raw, g, true)
		if err != nil {
			t.Fatal(err)
		}
		return sheetSource(out).placed(g)
	}
	old := stored
	old.At, old.Agg = nil, "max"
	if got, err := restore(old); err != nil || got.Range != "B3:D4" || got.Col != "D" {
		t.Errorf("another operation: %+v, %v", got, err)
	}
	old.Col = "B"
	if got, err := restore(old); err == nil {
		t.Errorf("a column nobody knows any more is taken for %s", got.Col)
	}
}

func TestARangeIsPinnedToItsEndOnceTheSheetReachesIt(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B300", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","set":"B300","inputs":[[1000],[50000]]}]`)
	e.results(t)
	e.sheetOps(t, src, `[{"tab":"Thu","insert_rows":{"at":250,"count":1}}]`)
	if got := e.reading(t, "c"); got != "1006" {
		t.Errorf("after a row inside the range it sums to %s", got)
	}
	e.sheetOps(t, src, `[{"tab":"Thu","delete_rows":{"at":250,"count":2}}]`)
	if got := e.reading(t, "c"); got != "1006" {
		t.Errorf("after two rows less it sums to %s", got)
	}
	if by := e.binder(t, "c"); by != e.owner.ID {
		t.Errorf("binder %d", by)
	}
}

func TestAnUnknownColumnIsNeitherDroppedNorKept(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A1:C4", Agg: "sum"})
	s := *e.source(t, "c")
	s.Col = "ZZ"
	e.put(t, e.owner, "c", "kpi", "", s)
	stored := e.source(t, "c")
	if stored.Col != "ZZ" {
		t.Fatalf("the new column is dropped: %+v", stored)
	}
	e.put(t, e.editor, "c", "kpi", "Tên", *stored)
	if by := e.binder(t, "c"); by != e.owner.ID {
		t.Errorf("a new title: binder %d", by)
	}
	s.Col = ""
	e.put(t, e.owner, "c", "kpi", "", s)
	if got := e.reading(t, "c"); got != "66" {
		t.Errorf("without the column it reads %s", got)
	}
	s.Col = "Bán"
	data, _ := json.Marshal(Card{Type: "kpi", W: 3, H: 2, Source: &s})
	if err := e.write(t, e.owner, live.Op{Op: "set", Coll: "cards", ID: "c", Data: data}); err == nil {
		t.Error("a header is taken for a column")
	}
}

func TestTheNameOfTheFirstTabChangesNoBinder(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.share(t, src, e.editor, pages.RoleView)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "B2:B5000", Agg: "sum"})
	e.sheetOps(t, src, `[{"tab":"Thu","set":"B300","input":4}]`)
	e.put(t, e.editor, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "Thu!B2:B5000", Agg: "sum"})
	if by := e.binder(t, "c"); by != e.owner.ID {
		t.Errorf("binder %d", by)
	}
}

func TestANewRangeOnALostCardReadsItsColumnsAfresh(t *testing.T) {
	e := newEnv(t)
	src := e.sales(t, e.owner)
	e.put(t, e.owner, "c", "kpi", "", Source{Page: src, Kind: "sheet", Range: "A3:B3", Agg: "sum", Col: "B"})
	e.sheetOps(t, src, `[{"tab":"Thu","insert_cols":{"at":2,"count":1}},{"tab":"Thu","set":"B2","input":7},{"tab":"Thu","delete_rows":{"at":3,"count":1}}]`)
	s := *e.source(t, "c")
	s.Range = "A2:D2"
	e.put(t, e.owner, "c", "kpi", "", s)
	if got := e.reading(t, "c"); got != "7" {
		t.Errorf("column B of the new range = %s", got)
	}
}

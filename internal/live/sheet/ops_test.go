package sheet

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

// apply folds ops into records the way the store does (set replaces, patch merges, delete drops).
func apply(recs []live.Record, ops []live.Op) []live.Record {
	byKey := map[rkey]int{}
	for i, r := range recs {
		byKey[rkey{r.Coll, r.ID}] = i
	}
	for _, o := range ops {
		k := rkey{o.Coll, o.ID}
		i, ok := byKey[k]
		switch o.Op {
		case "set":
			if !ok {
				byKey[k] = len(recs)
				recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID})
				i = len(recs) - 1
			}
			recs[i].Data, recs[i].Deleted = o.Data, false
		case "patch":
			var m map[string]json.RawMessage
			_ = json.Unmarshal(recs[i].Data, &m)
			for f, v := range o.Fields {
				if string(v) == "null" {
					delete(m, f)
				} else {
					m[f] = v
				}
			}
			recs[i].Data, _ = json.Marshal(m)
		case "delete":
			recs[i].Deleted = true
		}
	}
	return recs
}

func counter(prefix string) func() string {
	n := 0
	return func() string { n++; return fmt.Sprint(prefix, n) }
}

func expandOK(t *testing.T, recs []live.Record, ops ...A1Op) []live.Record {
	t.Helper()
	out, err := Expand(Load(recs), ops, counter(fmt.Sprintf("x%d_", len(recs))))
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	for _, o := range out {
		var d map[string]json.RawMessage
		_ = json.Unmarshal(o.Data, &d)
		if err := Validate(o.Coll, o.ID, d); err != nil {
			t.Fatalf("op %s/%s refused: %v", o.Coll, o.ID, err)
		}
	}
	return apply(recs, out)
}

func inputAt(t *testing.T, g *Grid, tabName, a1 string) any {
	t.Helper()
	tab, ok := g.TabByName(tabName)
	if !ok {
		t.Fatalf("no tab %q", tabName)
	}
	r, c, err := g.Parse(tab.ID, a1)
	if err != nil {
		t.Fatalf("Parse %s: %v", a1, err)
	}
	in := g.inputs[r][c]
	if s, ok := in.(string); ok {
		return ToA1Form(g, tab.ID, s)
	}
	return in
}

func TestSeedDefaultSheet(t *testing.T) {
	ops, err := Kind.ParseSeed(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 78 { // meta + tab + 26 cols + 50 rows
		t.Fatalf("%d ops, want 78", len(ops))
	}
	g := Load(apply(nil, ops))
	tabs := g.Tabs()
	if len(tabs) != 1 || tabs[0].Name != "Trang tính 1" {
		t.Fatalf("tabs = %+v", tabs)
	}
	if r, c := g.Extent(tabs[0].ID); r != 50 || c != 26 {
		t.Fatalf("extent %d×%d", r, c)
	}
	if g.tz != "Asia/Ho_Chi_Minh" {
		t.Fatalf("tz = %q", g.tz)
	}
	// An A1 op list runs on the default sheet.
	ops, err = Kind.ParseSeed([]byte(`[{"rename_tab":["Trang tính 1","Thu"]},{"set":"A1","input":"=B1*2"},{"set":"B1","input":21}]`))
	if err != nil {
		t.Fatal(err)
	}
	g = Load(apply(nil, ops))
	if got := inputAt(t, g, "Thu", "A1"); got != "=B1*2" {
		t.Fatalf("A1 = %v", got)
	}
	// A broken seed still gives a usable default sheet.
	ops, err = Kind.ParseSeed([]byte(`{"tabs":`))
	if err != nil || len(ops) != 78 {
		t.Fatalf("broken seed: %d ops, %v", len(ops), err)
	}
}

func TestExpandOps(t *testing.T) {
	recs := apply(nil, must1(Kind.ParseSeed(nil)))
	recs = expandOK(t, recs,
		A1Op{Set: "A1", Input: "Tên"},
		A1Op{Set: "B2:C3", Inputs: [][]any{{"1.500", 2.5}, {true, "=B2+C2"}}},
		A1Op{Set: "D1", Input: "=SUM(B2:B3)", Fmt: map[string]any{"k": "cur", "cur": "VND"}},
		A1Op{Format: "B2:B3", Fmt: map[string]any{"k": "num", "d": 0}},
	)
	g := Load(recs)
	for a1, want := range map[string]any{"A1": "Tên", "B2": 1500.0, "C2": 2.5, "B3": true, "C3": "=B2+C2", "D1": "=SUM(B2:B3)"} {
		if got := inputAt(t, g, "Trang tính 1", a1); got != want {
			t.Errorf("%s = %#v, want %#v", a1, got, want)
		}
	}
	// set keeps formatting; clear keeps formatting and drops the value.
	recs = expandOK(t, recs, A1Op{Set: "B2", Input: 7}, A1Op{Clear: "B3"})
	g = Load(recs)
	tab := g.Tabs()[0].ID
	r2, _ := g.RowID(tab, 2)
	r3, _ := g.RowID(tab, 3)
	cB, _ := g.ColID(tab, 2)
	if c := cellOf(g, r2, cB); string(c["in"]) != "7" || c["fmt"] == nil {
		t.Errorf("B2 = %v", c)
	}
	if c := cellOf(g, r3, cB); c["in"] != nil || c["fmt"] == nil {
		t.Errorf("B3 = %v", c)
	}

	// Inserting and deleting rows and columns keeps formulas pointing at the same cells.
	recs = expandOK(t, recs, A1Op{InsertRows: &Span{At: 2, Count: 2}}, A1Op{InsertCols: &Span{At: 1}})
	g = Load(recs)
	if got := inputAt(t, g, "Trang tính 1", "E1"); got != "=SUM(C4:C5)" {
		t.Fatalf("after inserts E1 = %v", got)
	}
	if r, c := g.Extent(tab); r != 52 || c != 27 {
		t.Fatalf("extent %d×%d", r, c)
	}
	recs = expandOK(t, recs, A1Op{DeleteRows: &Span{At: 2, Count: 2}}, A1Op{DeleteCols: &Span{At: 1}})
	g = Load(recs)
	if got := inputAt(t, g, "Trang tính 1", "D1"); got != "=SUM(B2:B3)" {
		t.Fatalf("after deletes D1 = %v", got)
	}

	// Writing and referencing beyond the extent grows it, on any tab.
	recs = expandOK(t, recs, A1Op{AddTab: "Phụ"}, A1Op{Set: "AB60", Input: "='Phụ'!A70"})
	g = Load(recs)
	if r, c := g.Extent(tab); r != 60 || c != 28 {
		t.Fatalf("grown extent %d×%d", r, c)
	}
	phu, _ := g.TabByName("phụ")
	if r, c := g.Extent(phu.ID); r != 70 || c != 26 {
		t.Fatalf("Phụ extent %d×%d", r, c)
	}

	// Tabs: rename keeps references, the last tab cannot be deleted.
	recs = expandOK(t, recs, A1Op{RenameTab: []string{"Phụ", "P2"}})
	if got := inputAt(t, Load(recs), "Trang tính 1", "AB60"); got != "='P2'!A70" {
		t.Fatalf("after rename = %v", got)
	}
	recs = expandOK(t, recs, A1Op{DeleteTab: "P2"})
	_, err := Expand(Load(recs), []A1Op{{DeleteTab: "Trang tính 1"}}, counter("y"))
	if err == nil {
		t.Fatal("deleted the last tab")
	}
	for _, bad := range []A1Op{
		{Set: "A1", Input: "=SUM(", Tab: ""},
		{Set: "A1", Input: "='Không có'!A1"},
		{Tab: "Không có", Set: "A1", Input: 1},
		{Set: "A1:B1", Inputs: [][]any{{1}}},
		{Set: "A1"},
		{Set: "A1", Input: 1, Clear: "A1"},
		{AddTab: "trang TÍNH 1"},
		{Format: "A1", Fmt: map[string]any{"k": "bad"}},
		{DeleteRows: &Span{At: 999}},
	} {
		if _, err := Expand(Load(recs), []A1Op{bad}, counter("z")); err == nil {
			t.Errorf("%+v accepted", bad)
		} else if bad.Input == "='Không có'!A1" && !strings.Contains(err.Error(), "Không có") {
			t.Errorf("unknown tab error %q does not name the tab", err)
		}
	}
}

func cellOf(g *Grid, rowID, colID string) map[string]json.RawMessage {
	var row map[string]json.RawMessage
	_ = json.Unmarshal(g.raw[rkey{"rows", rowID}], &row)
	var c map[string]json.RawMessage
	_ = json.Unmarshal(row[colID], &c)
	return c
}

// Inserting between two rows with the same key re-keys one of them in the same batch.
func TestExpandInsertBetweenTies(t *testing.T) {
	recs := apply(nil, must1(Kind.ParseSeed(nil)))
	g := Load(recs)
	tab := g.Tabs()[0].ID
	r1, _ := g.RowID(tab, 1)
	r2, _ := g.RowID(tab, 2)
	at1 := g.rows[tab].ats[0]
	recs = apply(recs, []live.Op{{Op: "set", Coll: "rows", ID: r2, Data: json.RawMessage(fmt.Sprintf(`{"tab":%q,"at":%q}`, tab, at1))}})
	recs = expandOK(t, recs, A1Op{Set: "A1", Input: "một"}, A1Op{Set: "A2", Input: "hai"}, A1Op{InsertRows: &Span{At: 2}})
	g = Load(recs)
	if a, b := g.A1(tab, r1, mustCol(g, tab, 1)), g.A1(tab, r2, mustCol(g, tab, 1)); a != "A1" || b != "A3" {
		t.Fatalf("tied rows now at %s and %s", a, b)
	}
	ats := g.rows[tab].ats
	for i := 1; i < len(ats); i++ {
		if ats[i-1] >= ats[i] {
			t.Fatalf("keys not strictly ordered at %d: %q %q", i, ats[i-1], ats[i])
		}
	}
}

func mustCol(g *Grid, tab string, n int) string { id, _ := g.ColID(tab, n); return id }

func TestExpandLimits(t *testing.T) {
	recs := apply(nil, must1(Kind.ParseSeed(nil)))
	start := time.Now()
	for _, op := range []A1Op{
		{Set: "A9999999", Input: 1},
		{InsertRows: &Span{At: 1, Count: 1_000_000_000}},
		{Format: "A1:A2001", Fmt: map[string]any{"k": "num"}},
	} {
		if _, err := Expand(Load(recs), []A1Op{op}, counter("q")); !errors.Is(err, ErrTooMany) {
			t.Errorf("%+v: err = %v, want ErrTooMany", op, err)
		}
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("limit checks took %v", time.Since(start))
	}
	if _, err := Expand(Load(recs), []A1Op{{InsertCols: &Span{At: 1, Count: 175}}}, counter("q")); err == nil {
		t.Error("201 columns accepted")
	}
	// A row over 200 KB is refused by Validate with its own message.
	big := strings.Repeat("x", 9000)
	row := []any{}
	for range 26 {
		row = append(row, big)
	}
	_, err := Expand(Load(recs), []A1Op{{Set: "A1:Z1", Inputs: [][]any{row}}}, counter("q"))
	if !errors.Is(err, ErrRowTooBig) || !strings.Contains(err.Error(), `dòng 1, trang tính "Trang tính 1"`) {
		t.Fatalf("big row: %v", err)
	}
	// Validate refuses the same row for writes that do not come through Expand.
	d := map[string]json.RawMessage{"tab": js("t"), "at": js("a0")}
	for i, v := range row {
		d[fmt.Sprint("c", i)] = js(map[string]any{"in": v})
	}
	if err := Validate("rows", "r", d); err != ErrRowTooBig {
		t.Fatalf("Validate big row: %v", err)
	}
}

func must1[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestExpandWidth(t *testing.T) {
	recs := apply(nil, must1(Kind.ParseSeed(nil)))
	recs = expandOK(t, recs, A1Op{Width: "B:C", Px: 220}, A1Op{Width: "AB:AB", Px: 90})
	g := Load(recs)
	tab := g.Tabs()[0].ID
	widths := map[string]float64{}
	for _, r := range recs {
		if r.Coll == "cols" {
			var d struct{ W float64 }
			_ = json.Unmarshal(r.Data, &d)
			widths[r.ID] = d.W
		}
	}
	for n, want := range map[int]float64{1: 0, 2: 220, 3: 220, 4: 0, 28: 90} {
		if got := widths[mustCol(g, tab, n)]; got != want {
			t.Errorf("column %d width %v, want %v", n, got, want)
		}
	}
	for _, op := range []A1Op{{Width: "A1", Px: 100}, {Width: "2:3", Px: 100}, {Width: "A:A"}, {Width: "A:A", Px: 2001}} {
		if _, err := Expand(Load(recs), []A1Op{op}, counter("q")); err == nil {
			t.Errorf("%+v accepted", op)
		}
	}
}

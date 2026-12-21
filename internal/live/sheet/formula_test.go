package sheet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

type caseFile struct {
	Defaults struct {
		Now string `json:"now"`
		TZ  string `json:"tz"`
	} `json:"defaults"`
	Cases         []sharedCase                   `json:"cases"`
	Roundtrip     []roundtripCase                `json:"roundtrip"`
	RoundtripGrid map[string][][]json.RawMessage `json:"roundtrip_grid"`
	Typed         []struct {
		In  string          `json:"in"`
		Out json.RawMessage `json:"out"`
	} `json:"typed"`
}

type caseIDs map[string]struct {
	Rows []string `json:"rows"`
	Cols []string `json:"cols"`
}

type sharedCase struct {
	Name     string                                `json:"name"`
	TZ       *string                               `json:"tz"`
	Now      string                                `json:"now"`
	Grid     map[string][][]json.RawMessage        `json:"grid"`
	Extent   map[string][2]int                     `json:"extent"`
	IDs      caseIDs                               `json:"ids"`
	Fill     []caseFill                            `json:"fill"`
	Ops      []caseOp                              `json:"ops"`
	Expect   map[string]map[string]json.RawMessage `json:"expect"`
	Formulas map[string]string                     `json:"formulas"`
	Names    map[string]string                     `json:"names"`
}

// caseFill writes In into every cell of Range ("Tab!A2:A6000"); {r} is the row number, {r-1} the one above.
type caseFill struct {
	Range string `json:"range"`
	In    string `json:"in"`
}

// expandFill adds fill cells to the grid, growing its row lists as needed.
func expandFill(t testing.TB, grid map[string][][]json.RawMessage, fills []caseFill) {
	for _, f := range fills {
		name, rng, _ := strings.Cut(f.Range, "!")
		from, to, _ := strings.Cut(rng, ":")
		c0, r0, ok1 := parseA1(from)
		c1, r1, ok2 := parseA1(to)
		if !ok1 || !ok2 {
			t.Fatalf("bad fill range %q", f.Range)
		}
		rows := grid[name]
		for r := r0; r <= r1; r++ {
			for len(rows) < r {
				rows = append(rows, nil)
			}
			for c := c0; c <= c1; c++ {
				for len(rows[r-1]) < c {
					rows[r-1] = append(rows[r-1], json.RawMessage("null"))
				}
				in := strings.NewReplacer("{r}", fmt.Sprint(r), "{r-1}", fmt.Sprint(r-1)).Replace(f.In)
				rows[r-1][c-1], _ = json.Marshal(in)
			}
		}
		grid[name] = rows
	}
}

type caseOp struct {
	Op    string          `json:"op"`
	Tab   string          `json:"tab"`
	At    int             `json:"at"`
	Count int             `json:"count"`
	Cell  string          `json:"cell"`
	In    json.RawMessage `json:"in"`
}

type roundtripCase struct {
	Name     string  `json:"name"`
	Tab      string  `json:"tab"`
	IDs      caseIDs `json:"ids"`
	A1       string  `json:"a1"`
	A1Repeat []any   `json:"a1_repeat"`
	ID       string  `json:"id"`
	Back     string  `json:"back"`
	Error    string  `json:"error"`
	Need     []struct {
		Tab  string `json:"tab"`
		Rows int    `json:"rows"`
		Cols int    `json:"cols"`
	} `json:"need"`
}

func loadCases(t testing.TB) caseFile {
	t.Helper()
	b, err := os.ReadFile("../../runtimes/testdata/sheet_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f caseFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// fixture is an in-memory sheet that the case rules build and edit.
type fixture struct {
	tz    *string
	tabs  []*fxTab // by name, code-point order
	names [][3]string
}

type fxTab struct {
	id, name   string
	gone       bool
	rows, cols []fxPlace // in order, gone ones included
	next       [2]int    // id counters for rows, cols
	cells      map[string]map[string]any
}

type fxPlace struct {
	id, at string
	gone   bool
}

func newFixture(t testing.TB, grid map[string][][]json.RawMessage, extent map[string][2]int, ids caseIDs) *fixture {
	t.Helper()
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range grid {
			if !yield(n) {
				return
			}
		}
	})
	f := &fixture{}
	for i, name := range names {
		tb := &fxTab{id: fmt.Sprint("t", i+1), name: name, cells: map[string]map[string]any{}}
		nr, nc := len(grid[name]), 0
		for _, r := range grid[name] {
			nc = max(nc, len(r))
		}
		if e, ok := extent[name]; ok {
			nr, nc = e[0], e[1]
		}
		tb.rows = tb.places(0, Rekey(nr), ids[name].Rows)
		tb.cols = tb.places(1, Rekey(nc), ids[name].Cols)
		f.tabs = append(f.tabs, tb)
	}
	// Literals first, then formulas against the full grid.
	var formulas [][3]any
	for _, tb := range f.tabs {
		for i, r := range grid[tb.name] {
			for j, raw := range r {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					t.Fatal(err)
				}
				if m, ok := v.(map[string]any); ok && m["repeat"] != nil {
					v = expandRepeat(m["repeat"].([]any))
				}
				if m, ok := v.(map[string]any); ok {
					v = m["raw"]
				} else if s, ok := v.(string); ok && strings.HasPrefix(s, "=") {
					formulas = append(formulas, [3]any{tb, [2]int{i, j}, s})
					continue
				}
				if v != nil {
					tb.set(tb.rows[i].id, tb.cols[j].id, v)
				}
			}
		}
	}
	g := f.grid()
	for _, fm := range formulas {
		tb, pos, src := fm[0].(*fxTab), fm[1].([2]int), fm[2].(string)
		id, err := ToIDForm(g, tb.id, src)
		if err != nil {
			t.Fatalf("ToIDForm(%q): %v", src, err)
		}
		tb.set(tb.rows[pos[0]].id, tb.cols[pos[1]].id, id)
	}
	return f
}

// addNames stores each "Tab!A1:B2" in id form, in name order.
func (f *fixture) addNames(t *testing.T, names map[string]string) {
	t.Helper()
	g := f.grid()
	for _, name := range slices.Sorted(maps.Keys(names)) {
		tabName, rng, _ := strings.Cut(names[name], "!")
		tb := f.tab(tabName)
		id, err := ToIDForm(g, tb.id, "="+rng)
		if err != nil {
			t.Fatal(err)
		}
		f.names = append(f.names, [3]string{name, tb.id, strings.TrimPrefix(id, "=")})
	}
}

// expandRepeat builds prefix + unit*times + suffix from [prefix, unit, times, suffix].
func expandRepeat(a []any) string {
	return a[0].(string) + strings.Repeat(a[1].(string), int(a[2].(float64))) + a[3].(string)
}

func (tb *fxTab) places(axis int, keys, ids []string) []fxPlace {
	out := make([]fxPlace, len(keys))
	for i, k := range keys {
		tb.next[axis]++
		id := fmt.Sprintf("%s:%c%d", tb.id, "rc"[axis], tb.next[axis])
		if i < len(ids) {
			id = ids[i]
		}
		out[i] = fxPlace{id: id, at: k}
	}
	return out
}

func (tb *fxTab) set(row, col string, v any) {
	if tb.cells[row] == nil {
		tb.cells[row] = map[string]any{}
	}
	tb.cells[row][col] = v
}

func (f *fixture) tab(name string) *fxTab {
	for _, tb := range f.tabs {
		if tb.name == name {
			return tb
		}
	}
	return nil
}

func (f *fixture) records() []live.Record {
	var recs []live.Record
	add := func(coll, id string, d any) {
		b, _ := json.Marshal(d)
		recs = append(recs, live.Record{Coll: coll, ID: id, Data: b})
	}
	meta := map[string]any{"v": 1, "title": "t"}
	var order []string
	for _, tb := range f.tabs {
		order = append(order, tb.id)
		tabD := map[string]any{"name": tb.name}
		if tb.gone {
			tabD["gone"] = 1
		}
		add("tabs", tb.id, tabD)
		for _, c := range tb.cols {
			d := map[string]any{"tab": tb.id, "at": c.at}
			if c.gone {
				d["gone"] = 1
			}
			add("cols", c.id, d)
		}
		for _, r := range tb.rows {
			d := map[string]any{"tab": tb.id, "at": r.at}
			if r.gone {
				d["gone"] = 1
			} else {
				for col, v := range tb.cells[r.id] {
					d[col] = map[string]any{"in": v}
				}
			}
			add("rows", r.id, d)
		}
	}
	for i, n := range f.names {
		add("names", fmt.Sprint("n", i+1), map[string]any{"name": n[0], "tab": n[1], "range": n[2]})
	}
	meta["tabs"] = order
	if f.tz != nil {
		meta["tz"] = *f.tz
	}
	add("meta", "sheet", meta)
	return recs
}

func (f *fixture) grid() *Grid { return Load(f.records()) }

// visible returns the full-slice index of the n-th (1-based) non-gone place, len(ps) past the end.
func visible(ps []fxPlace, n int) int {
	for i, p := range ps {
		if !p.gone {
			if n--; n == 0 {
				return i
			}
		}
	}
	return len(ps)
}

func (f *fixture) apply(t *testing.T, o caseOp) {
	t.Helper()
	tb := f.tab(o.Tab)
	switch o.Op {
	case "insert_rows", "insert_cols":
		axis, ps := 0, &tb.rows
		if o.Op == "insert_cols" {
			axis, ps = 1, &tb.cols
		}
		i := visible(*ps, o.At)
		lo, hi := "", ""
		if i > 0 {
			lo = (*ps)[i-1].at
		}
		if i < len(*ps) {
			hi = (*ps)[i].at
		}
		keys, err := NKeysBetween(lo, hi, o.Count)
		if err != nil {
			t.Fatal(err)
		}
		*ps = slices.Insert(*ps, i, tb.places(axis, keys, nil)...)
	case "delete_rows", "delete_cols":
		ps := tb.rows
		if o.Op == "delete_cols" {
			ps = tb.cols
		}
		i := visible(ps, o.At)
		for k := 0; k < o.Count; k++ {
			ps[i].gone = true
			i = visible(ps, o.At)
		}
	case "delete_tab":
		tb.gone = true
	case "set":
		g := f.grid()
		name, a1, _ := strings.Cut(o.Cell, "!")
		tb = f.tab(name)
		row, col, err := g.Parse(tb.id, a1)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		_ = json.Unmarshal(o.In, &v)
		if s, ok := v.(string); ok {
			if v, err = ToIDForm(g, tb.id, s); err != nil {
				t.Fatal(err)
			}
		}
		tb.set(row, col, v)
	default:
		t.Fatalf("unknown op %q", o.Op)
	}
}

func (f *fixture) addr(t *testing.T, g *Grid, cell string) (*fxTab, CellKey) {
	t.Helper()
	name, a1, _ := strings.Cut(cell, "!")
	tb := f.tab(name)
	row, col, err := g.Parse(tb.id, a1)
	if err != nil {
		t.Fatalf("%s: %v", cell, err)
	}
	return tb, CellKey{Tab: tb.id, Row: row, Col: col}
}

func sameValue(got Value, want map[string]json.RawMessage) bool {
	for k, raw := range want {
		switch k {
		case "num":
			var n float64
			_ = json.Unmarshal(raw, &n)
			return got.Kind == KindNum && math.Abs(got.Num-n) <= 1e-9*math.Max(1, math.Abs(n))
		case "str":
			var s string
			_ = json.Unmarshal(raw, &s)
			return got.Kind == KindStr && got.Str == s
		case "bool":
			var b bool
			_ = json.Unmarshal(raw, &b)
			return got.Kind == KindBool && got.Bool == b
		case "err":
			var s string
			_ = json.Unmarshal(raw, &s)
			return got.Kind == KindErr && got.Err == s
		case "empty":
			return got.Kind == KindEmpty || got.Kind == ""
		}
	}
	return false
}

func TestSharedCases(t *testing.T) {
	f := loadCases(t)
	if len(f.Cases) < 80 {
		t.Errorf("only %d cases", len(f.Cases))
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			expandFill(t, c.Grid, c.Fill)
			fx := newFixture(t, c.Grid, c.Extent, c.IDs)
			fx.tz = c.TZ
			fx.addNames(t, c.Names)
			for _, o := range c.Ops {
				fx.apply(t, o)
			}
			now, err := time.Parse(time.RFC3339, cmpOr(c.Now, f.Defaults.Now))
			if err != nil {
				t.Fatal(err)
			}
			g := fx.grid()
			vals := Eval(g, now)
			for cell, want := range c.Expect {
				_, key := fx.addr(t, g, cell)
				if got := vals[key]; !sameValue(got, want) {
					t.Errorf("%s = %+v, want %s", cell, got, fmtWant(want))
				}
			}
			for cell, want := range c.Formulas {
				tb, key := fx.addr(t, g, cell)
				in, _ := tb.cells[key.Row][key.Col].(string)
				if got := ToA1Form(g, tb.id, in); got != want {
					t.Errorf("formula %s = %q, want %q (stored %q)", cell, got, want, in)
				}
			}
		})
	}
}

func TestRoundtripCases(t *testing.T) {
	f := loadCases(t)
	for _, c := range f.Roundtrip {
		t.Run(c.Name, func(t *testing.T) {
			if c.A1Repeat != nil {
				c.A1 = expandRepeat(c.A1Repeat)
			}
			fx := newFixture(t, f.RoundtripGrid, nil, c.IDs)
			g := fx.grid()
			tab := fx.tab(cmpOr(c.Tab, "S")).id
			id, err := ToIDForm(g, tab, c.A1)
			switch c.Error {
			case "outside":
				if !errors.Is(err, ErrOutside) {
					t.Fatalf("ToIDForm(%q) = %q, %v; want ErrOutside", c.A1, id, err)
				}
				var got []*OutsideError
				if j, ok := err.(interface{ Unwrap() []error }); ok {
					for _, e := range j.Unwrap() {
						got = append(got, e.(*OutsideError))
					}
				} else {
					var oe *OutsideError
					if !errors.As(err, &oe) {
						t.Fatalf("not an *OutsideError: %v", err)
					}
					got = append(got, oe)
				}
				if len(got) != len(c.Need) {
					t.Fatalf("need %d tabs, got %+v", len(c.Need), got)
				}
				for i, n := range c.Need {
					if want := (OutsideError{fx.tab(n.Tab).id, n.Tab, n.Rows, n.Cols}); *got[i] != want {
						t.Errorf("need[%d] = %+v, want %+v", i, *got[i], want)
					}
					if !strings.Contains(err.Error(), n.Tab) {
						t.Errorf("error %q does not name tab %q", err, n.Tab)
					}
				}
				return
			case "syntax", "unknown_tab", "too_long":
				want := map[string]error{"syntax": ErrSyntax, "unknown_tab": ErrUnknownTab, "too_long": ErrTooLong}[c.Error]
				if !errors.Is(err, want) {
					t.Fatalf("ToIDForm(%q) = %q, %v; want %v", c.A1, id, err, want)
				}
				var ut *UnknownTabError
				if c.Error == "unknown_tab" && (!errors.As(err, &ut) || ut.Name == "") {
					t.Errorf("unknown tab error has no name: %v", err)
				}
				return
			}
			if err != nil || id != c.ID {
				t.Fatalf("ToIDForm(%q) = %q, %v; want %q", c.A1, id, err, c.ID)
			}
			if back := ToA1Form(g, tab, id); back != cmpOr(c.Back, c.A1) {
				t.Errorf("ToA1Form(%q) = %q, want %q", id, back, cmpOr(c.Back, c.A1))
			}
		})
	}
}

func TestTypedInput(t *testing.T) {
	for _, c := range loadCases(t).Typed {
		var want any
		_ = json.Unmarshal(c.Out, &want)
		if got := ParseInput(c.In); got != want {
			t.Errorf("ParseInput(%q) = %#v, want %#v", c.In, got, want)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func fmtWant(w map[string]json.RawMessage) string {
	b, _ := json.Marshal(w)
	return string(b)
}

// benchSheet: 2,000 rows x 30 cols on two tabs, 5,000 formulas mixing cells, ranges and cross-tab refs.
func benchSheet(b *testing.B) []live.Record {
	b.Helper()
	const rows, cols = 2000, 30
	grid := map[string][][]json.RawMessage{"Data": nil, "Tổng": nil}
	raw := func(v any) json.RawMessage { m, _ := json.Marshal(v); return m }
	n := 0
	for r := 1; r <= rows; r++ {
		row := make([]json.RawMessage, cols)
		for c := 0; c < cols; c++ {
			row[c] = raw(r*cols + c)
		}
		if r > 1 && n < 4800 {
			row[27] = raw(fmt.Sprintf("=A%d*B%d+C%d", r, r, r))
			row[28] = raw(fmt.Sprintf("=IF(AB%d>100,ROUND(AB%d/3,2),0)", r, r))
			row[29] = raw(fmt.Sprintf("=AC%d+AD%d", r, r-1))
			n += 3
		}
		grid["Data"] = append(grid["Data"], row)
	}
	for r := 1; r <= 200; r++ {
		grid["Tổng"] = append(grid["Tổng"], []json.RawMessage{
			raw(fmt.Sprintf("=SUM(Data!A%d:Z%d)", r*10-9, r*10)),
		})
	}
	fx := newFixture(b, grid, nil, nil)
	return fx.records()
}

func BenchmarkEval(b *testing.B) {
	recs := benchSheet(b)
	now := time.Now()
	b.ResetTimer()
	for b.Loop() {
		g := Load(recs)
		if v, err := evalBudget(context.Background(), g, now); err != nil || len(v) == 0 {
			b.Fatal("no values", err)
		}
	}
}

// BenchmarkRunningSum: 10,000 rows of =SUM($B$1:Bn) over formula cells, the cycle check's worst shape.
func BenchmarkRunningSum(b *testing.B) {
	grid := map[string][][]json.RawMessage{}
	for r := 1; r <= 10000; r++ {
		a, _ := json.Marshal(fmt.Sprintf("=SUM($B$1:B%d)", r))
		c, _ := json.Marshal(fmt.Sprintf("=%d*2", r))
		grid["S"] = append(grid["S"], []json.RawMessage{a, c})
	}
	recs := newFixture(b, grid, nil, nil).records()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := evalBudget(context.Background(), Load(recs), now); err != nil {
			b.Fatal(err) // a plain running total must fit the server budget
		}
	}
}

// heavySheet: n rows, each with a whole-column SUMIF, about n² cell visits.
func heavySheet(t testing.TB, n int) *Grid {
	t.Helper()
	grid := map[string][][]json.RawMessage{}
	for r := 1; r <= n; r++ {
		a, _ := json.Marshal(r % 50)
		b, _ := json.Marshal(fmt.Sprintf("=SUMIF(A$1:A$%d,A%d,A$1:A$%d)", n, r, n))
		grid["S"] = append(grid["S"], []json.RawMessage{a, b})
	}
	return Load(newFixture(t, grid, nil, nil).records())
}

// The reviewer's 9,000-row probe trips the same way; 4,000 rows keep the -race run short.
func TestEvalBudget(t *testing.T) {
	g := heavySheet(t, 4000)
	start := time.Now()
	if _, err := evalBudget(context.Background(), g, start); !errors.Is(err, ErrHeavy) {
		t.Fatalf("err = %v, want ErrHeavy", err)
	}
	if d := time.Since(start); d > 30*time.Second { // loose: -race is ~10x slower
		t.Errorf("took %v", d)
	}
	if v, err := evalBudget(context.Background(), heavySheet(t, 300), start); err != nil || len(v) != 600 {
		t.Errorf("small sheet: %d values, %v", len(v), err)
	}
	// Read and export share the path; a low limit keeps the -race run short.
	old := maxEvalSteps
	maxEvalSteps = 1 << 20
	defer func() { maxEvalSteps = old }()
	if _, err := Read(context.Background(), g, "", "", start); !errors.Is(err, ErrHeavy) {
		t.Errorf("Read err = %v, want ErrHeavy", err)
	}
	if err := WriteXLSX(io.Discard, g, start); !errors.Is(err, ErrHeavy) {
		t.Errorf("WriteXLSX err = %v, want ErrHeavy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := evalBudget(ctx, g, start); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled err = %v", err)
	}
}

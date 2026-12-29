package sheet

import (
	"context"
	"encoding/json"
	"time"
)

// MaxReadCells caps the area one sheet_read returns.
const MaxReadCells = 5000

type TabInfo struct {
	Name string `json:"name"`
	Rows int    `json:"rows"`
	Cols int    `json:"cols"`
}

type CellOut struct {
	A1    string         `json:"a1"`
	Input any            `json:"input,omitempty" jsonschema:"as typed, formulas in A1 form; absent for a formatted empty cell"`
	Value any            `json:"value" jsonschema:"computed value: number, text, true/false, an error code such as #DIV/0!, or null"`
	Error bool           `json:"error,omitempty" jsonschema:"true when value is an error code"`
	Fmt   map[string]any `json:"fmt,omitempty"`
}

type ReadResult struct {
	Tabs      []TabInfo
	Tab       string // name of the tab read
	Range     string // area read, such as A1:D20; "" when nothing is there
	Cells     []CellOut
	Truncated bool
	Objects   []ObjectOut
}

// Read lists a tab's cells with values computed now; the default range is A1 to the last cell with input.
// A workbook too heavy to compute gives ErrHeavy.
func Read(ctx context.Context, g *Grid, tabName, rng string, now time.Time) (ReadResult, error) {
	return NewBook(g, now).Read(ctx, tabName, rng)
}

// Book reads one grid several times with values computed at now, once; it is not safe for concurrent use.
type Book struct {
	g    *Grid
	now  time.Time
	vals map[CellKey]Value
}

// NewBook prepares g for reading; nothing is computed until the first Read that needs a value.
func NewBook(g *Grid, now time.Time) *Book { return &Book{g: g, now: now} }

// Tabs lists the workbook's tabs as Grid.Tabs does.
func (b *Book) Tabs() []Tab { return b.g.Tabs() }

// Grid is the workbook the book reads.
func (b *Book) Grid() *Grid { return b.g }

func (b *Book) values(ctx context.Context) (map[CellKey]Value, error) {
	if b.vals != nil {
		return b.vals, nil
	}
	vals, err := evalBudget(ctx, b.g, b.now)
	if err == nil {
		b.vals = vals
	}
	return vals, err
}

// Read is the package's Read on the book's grid.
func (b *Book) Read(ctx context.Context, tabName, rng string) (ReadResult, error) {
	g := b.g
	res := ReadResult{Tabs: []TabInfo{}, Cells: []CellOut{}, Objects: g.objects()}
	for _, t := range g.tabs {
		r, c := g.Extent(t.ID)
		res.Tabs = append(res.Tabs, TabInfo{t.Name, r, c})
	}
	if len(g.tabs) == 0 {
		return res, nil
	}
	t := g.tabs[0]
	if tabName != "" {
		var ok bool
		if t, ok = g.TabByName(tabName); !ok {
			return res, &UnknownTabError{Name: tabName}
		}
	}
	res.Tab = t.Name
	n, c := g.Extent(t.ID)
	r0, c0, r1, c1 := 1, 1, 0, 0
	if rng == "" {
		r1, c1 = g.used(t.ID)
	} else {
		var err error
		if r0, c0, r1, c1, err = parseRange(rng); err != nil {
			return res, err
		}
		if r0 == 0 {
			r0, r1 = 1, n
		}
		if c0 == 0 {
			c0, c1 = 1, c
		}
		r1, c1 = min(r1, n), min(c1, c)
	}
	if r0 > r1 || c0 > c1 {
		return res, nil
	}
	if width := c1 - c0 + 1; (r1-r0+1)*width > MaxReadCells {
		r1, res.Truncated = r0+MaxReadCells/width-1, true
	}
	res.Range = a1(r0, c0) + ":" + a1(r1, c1)
	vals, err := b.values(ctx)
	if err != nil {
		return ReadResult{Tabs: res.Tabs, Cells: []CellOut{}, Objects: res.Objects}, err
	}
	g.pivotTables(vals, res.Objects)
	for r := r0; r <= r1; r++ {
		rowID, _ := g.RowID(t.ID, r)
		var row map[string]json.RawMessage
		_ = json.Unmarshal(g.raw[rkey{"rows", rowID}], &row)
		for col := c0; col <= c1; col++ {
			colID, _ := g.ColID(t.ID, col)
			var cell map[string]any
			v, computed := vals[CellKey{t.ID, rowID, colID}]
			if raw, ok := row[colID]; !ok || json.Unmarshal(raw, &cell) != nil {
				if computed {
					res.Cells = append(res.Cells, CellOut{A1: a1(r, col), Value: jsonValue(v), Error: v.Kind == KindErr})
				}
				continue
			}
			out := CellOut{A1: a1(r, col), Input: cell["in"], Value: jsonValue(v), Error: v.Kind == KindErr}
			if s, ok := out.Input.(string); ok {
				out.Input = ToA1Form(g, t.ID, s)
			}
			out.Fmt, _ = cell["fmt"].(map[string]any)
			if out.Input != nil || out.Fmt != nil || computed && v.Kind != KindEmpty {
				res.Cells = append(res.Cells, out)
			}
		}
	}
	return res, nil
}

func (g *Grid) pivotTables(vals map[CellKey]Value, objs []ObjectOut) {
	for i := range objs {
		if objs[i].Kind != "pivot" {
			continue
		}
		var d map[string]json.RawMessage
		_ = json.Unmarshal(g.raw[rkey{"pivots", objs[i].ID}], &d)
		for _, row := range g.PivotTable(vals, d) {
			out := make([]any, len(row))
			for j, v := range row {
				out[j] = jsonValue(v)
			}
			objs[i].Table = append(objs[i].Table, out)
		}
	}
}

// used is the last row and column rank holding an input; 0, 0 for an empty tab.
func (g *Grid) used(tab string) (rows, cols int) {
	ra, ca := g.rows[tab], g.cols[tab]
	for i, id := range ra.ids {
		for colID := range g.inputs[id] {
			if r := ca.rank[colID]; r > 0 {
				rows, cols = i+1, max(cols, r)
			}
		}
	}
	return rows, cols
}

func jsonValue(v Value) any {
	switch v.Kind {
	case KindNum:
		return v.Num
	case KindStr:
		return v.Str
	case KindBool:
		return v.Bool
	case KindErr:
		return v.Err
	}
	return nil
}

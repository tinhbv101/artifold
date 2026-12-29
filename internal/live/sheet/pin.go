package sheet

import "strings"

// Pin names a range and single columns of one tab by the ids of their rows and columns, so they stay the same cells when others are
// inserted, moved or deleted. R1 and C1 are the last row and column that exist; OverR and OverC count those the range goes on for.
type Pin struct {
	Tab   string            `json:"tab"`
	R0    string            `json:"r0"`
	R1    string            `json:"r1"`
	C0    string            `json:"c0"`
	C1    string            `json:"c1"`
	OverR int               `json:"or,omitempty"`
	OverC int               `json:"oc,omitempty"`
	Cols  map[string]string `json:"cols,omitempty"`
}

// Placed is where a pinned range stands now.
type Placed struct {
	Tab            Tab
	First          bool
	R0, C0, R1, C1 int
}

const (
	maxRow = 9999999
	maxCol = 26 + 26*26 + 26*26*26
)

// Pin pins rng, such as B2 or A1:C10, as it stands now; tabName "" is the first tab. ok is false when the tab or the first cell of rng is
// not there.
func (g *Grid) Pin(tabName, rng string) (p Pin, ok bool) {
	if len(g.tabs) == 0 {
		return p, false
	}
	t := g.tabs[0]
	if tabName != "" {
		if t, ok = g.TabByName(tabName); !ok {
			return p, false
		}
	}
	r0, c0, r1, c1, err := parseRange(rng)
	rows, cols := g.Extent(t.ID)
	if err != nil || r0 < 1 || c0 < 1 || r0 > rows || c0 > cols {
		return p, false
	}
	p = Pin{Tab: t.ID, OverR: max(0, r1-rows), OverC: max(0, c1-cols)}
	p.R0, _ = g.RowID(t.ID, r0)
	p.R1, _ = g.RowID(t.ID, min(r1, rows))
	p.C0, _ = g.ColID(t.ID, c0)
	p.C1, _ = g.ColID(t.ID, min(c1, cols))
	return p, true
}

// ColByName returns the id of the column of tab that letters name now.
func (g *Grid) ColByName(tab, letters string) (string, bool) {
	n, _, ok := parseA1(letters + "1")
	if !ok {
		return "", false
	}
	return g.ColID(tab, n)
}

// ColNow returns the letters of a column of tab now, or "" when it is gone.
func (g *Grid) ColNow(tab, id string) string {
	if n := g.ColRank(tab, id); n > 0 {
		return colName(n)
	}
	return ""
}

// Place finds a pinned range; ok is false when nothing of it is left.
func (g *Grid) Place(p Pin) (out Placed, ok bool) {
	for i, t := range g.tabs {
		if t.ID == p.Tab {
			out.Tab, out.First, ok = t, i == 0, true
		}
	}
	if !ok {
		return out, false
	}
	var okR, okC bool
	out.R0, out.R1, _, okR = g.rows[p.Tab].span(g.goneRows, p.Tab, p.R0, p.R1)
	out.C0, out.C1, _, okC = g.cols[p.Tab].span(g.goneCols, p.Tab, p.C0, p.C1)
	out.R1, out.C1 = min(out.R1+p.OverR, maxRow), min(out.C1+p.OverC, maxCol)
	return out, okR && okC
}

// Range is the placed range as text; one asks for a single address.
func (p Placed) Range(one bool) string {
	if one {
		return a1(p.R0, p.C0)
	}
	return strings.Join([]string{a1(p.R0, p.C0), a1(p.R1, p.C1)}, ":")
}

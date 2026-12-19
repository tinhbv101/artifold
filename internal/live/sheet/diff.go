package sheet

import (
	"cmp"
	"reflect"
	"slices"

	"teampages/internal/live"
)

// MaxDiffCells caps the cells one Diff lists.
const MaxDiffCells = 2000

type TabChange struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Before string `json:"before,omitempty"`
}

// CellChange is one cell whose input differs; formulas are in A1 form and a missing side means empty.
type CellChange struct {
	Tab    string `json:"tab"`
	A1     string `json:"a1"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

type Changes struct {
	Tabs      []TabChange  `json:"tabs,omitempty"`
	Cells     []CellChange `json:"cells,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

type cellAt struct{ row, col string }

type placed struct {
	tab, r, c int
	cell      CellChange
}

// Diff lists tabs added, removed or renamed and cells whose input changed between two sheet states.
func Diff(before, after []live.Record) Changes {
	ga, gb := Load(before), Load(after)
	var out Changes
	var tabs []Tab
	names := map[string]string{}
	for _, t := range ga.tabs {
		names[t.ID] = t.Name
	}
	for _, t := range gb.tabs {
		tabs = append(tabs, t)
		old, ok := names[t.ID]
		switch {
		case !ok:
			out.Tabs = append(out.Tabs, TabChange{Name: t.Name, Status: "added"})
		case old != t.Name:
			out.Tabs = append(out.Tabs, TabChange{Name: t.Name, Status: "renamed", Before: old})
		}
		delete(names, t.ID)
	}
	for _, t := range ga.tabs {
		if _, gone := names[t.ID]; gone {
			tabs = append(tabs, t)
			out.Tabs = append(out.Tabs, TabChange{Name: t.Name, Status: "removed"})
		}
	}
	var cells []placed
	for i, t := range tabs {
		cells = append(cells, tabCells(ga, gb, i, t)...)
	}
	slices.SortFunc(cells, func(a, b placed) int {
		return cmp.Or(cmp.Compare(a.tab, b.tab), cmp.Compare(a.r, b.r), cmp.Compare(a.c, b.c))
	})
	if len(cells) > MaxDiffCells {
		cells, out.Truncated = cells[:MaxDiffCells], true
	}
	for _, p := range cells {
		out.Cells = append(out.Cells, p.cell)
	}
	return out
}

func tabCells(ga, gb *Grid, order int, t Tab) []placed {
	a, b := ga.tabInputs(t.ID), gb.tabInputs(t.ID)
	var out []placed
	for at, in := range b {
		if prev, ok := a[at]; !ok || !reflect.DeepEqual(prev, in) {
			out = append(out, gb.place(order, t, at, prev, in, ga))
		}
	}
	for at, prev := range a {
		if _, ok := b[at]; !ok {
			out = append(out, ga.place(order, t, at, prev, nil, ga))
		}
	}
	return out
}

func (g *Grid) place(order int, t Tab, at cellAt, before, after any, old *Grid) placed {
	c := CellChange{Tab: t.Name, A1: g.A1(t.ID, at.row, at.col), Before: shown(old, t.ID, before), After: shown(g, t.ID, after)}
	return placed{order, g.rows[t.ID].rank[at.row], g.cols[t.ID].rank[at.col], c}
}

func shown(g *Grid, tab string, in any) any {
	if s, ok := in.(string); ok {
		return ToA1Form(g, tab, s)
	}
	return in
}

func (g *Grid) tabInputs(tab string) map[cellAt]any {
	rows, cols := g.rows[tab], g.cols[tab]
	out := map[cellAt]any{}
	if rows == nil {
		return out
	}
	for _, rowID := range rows.ids {
		for colID, in := range g.inputs[rowID] {
			if cols.rank[colID] > 0 {
				out[cellAt{rowID, colID}] = in
			}
		}
	}
	return out
}

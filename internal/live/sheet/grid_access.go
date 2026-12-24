package sheet

// Used is the last row and column rank holding an input; 0, 0 for an empty or unknown tab.
func (g *Grid) Used(tab string) (rows, cols int) {
	if g.rows[tab] == nil {
		return 0, 0
	}
	return g.used(tab)
}

// Input is a cell's input as stored, nil when empty.
func (g *Grid) Input(rowID, colID string) any { return g.inputs[rowID][colID] }

// ColRank is a column's 1-based rank in its tab, 0 when it is gone or unknown.
func (g *Grid) ColRank(tab, colID string) int {
	if a := g.cols[tab]; a != nil {
		return a.rank[colID]
	}
	return 0
}

// RowRank is a row's 1-based rank in its tab, 0 when it is gone or unknown.
func (g *Grid) RowRank(tab, rowID string) int {
	if a := g.rows[tab]; a != nil {
		return a.rank[rowID]
	}
	return 0
}

// Texts lists the text inputs a reader sees, those of gone tabs, rows and columns left out.
func (g *Grid) Texts() []string {
	var out []string
	for _, t := range g.tabs {
		for _, in := range g.tabInputs(t.ID) {
			if s, ok := in.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

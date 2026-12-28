package form

import (
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

// Head is one response column: a key (a field id, TimeKey or WhoKey) and its header text.
type Head struct{ Key, Label string }

// Layout is where a form's responses live in its sheet: the tab and header row ids, a column id per key, and a hash
// of the header text last written per key, so a header cell someone changed is never overwritten. row is the id of the
// response row Append just wrote.
type Layout struct {
	Tab    string            `json:"tab,omitempty"`
	Head   string            `json:"head,omitempty"`
	Cols   map[string]string `json:"cols,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	row    string
}

// Heads lists the response columns of a form: time, who, each question in order, then the approval state once the form
// has had approval steps, and the score once its answers have been marked.
func (f *Form) Heads() []Head {
	out := []Head{{TimeKey, "Thời gian"}, {WhoKey, "Người gửi"}}
	for _, fl := range f.Fields {
		if fl.Type != "heading" {
			out = append(out, Head{fl.ID, fl.Label})
		}
	}
	if f.Sys.Steps > 0 || f.Sys.Cols[StateKey] != "" {
		out = append(out, Head{StateKey, "Trạng thái duyệt"})
	}
	if f.Sys.Quiz == 1 || f.Sys.Cols[ScoreKey] != "" {
		out = append(out, Head{ScoreKey, "Điểm"}, Head{MaxKey, "Điểm tối đa"}, Head{ResultKey, "Kết quả"})
	}
	return out
}

func labelHash(s string) string {
	h := fnv.New32a()
	h.Write([]byte(s))
	return fmt.Sprintf("%08x", h.Sum32())
}

// Append turns a response (cell inputs by head key; nil for just the header) into sheet ops. It only writes empty
// cells, header cells still holding the text it wrote last, and a new row after the last used one; when the tracked
// header row is gone it starts a new header there. It returns the layout to keep.
func Append(recs []live.Record, lay Layout, heads []Head, row map[string]any, idGen func() string) ([]live.Op, Layout, error) {
	g := sheet.Load(recs)
	tab, tabName := "", ""
	for _, t := range g.Tabs() {
		if t.ID == lay.Tab || tab == "" {
			tab, tabName = t.ID, t.Name
		}
		if t.ID == lay.Tab {
			break
		}
	}
	usedRows, usedCols := g.Used(tab)
	headRank := g.RowRank(tab, lay.Head)
	if headRank == 0 {
		headRank = usedRows + 1
	}
	rank, next := map[string]int{}, usedCols
	for k, id := range lay.Cols {
		if r := g.ColRank(tab, id); r > 0 {
			rank[k] = r
			next = max(next, r)
		}
	}
	for _, h := range heads {
		if rank[h.Key] == 0 {
			next++
			rank[h.Key] = next
		}
	}
	if next > sheet.MaxCols {
		return nil, lay, fmt.Errorf("%w: bảng câu trả lời tối đa %d cột", live.ErrLimit, sheet.MaxCols)
	}
	labels := maps.Clone(lay.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	var ops []sheet.A1Op
	headID, _ := g.RowID(tab, headRank)
	for _, h := range heads {
		colID, _ := g.ColID(tab, rank[h.Key])
		cur, _ := g.Input(headID, colID).(string)
		cur = strings.TrimPrefix(cur, "'")
		switch {
		case cur == h.Label:
			labels[h.Key] = labelHash(h.Label)
		case cur == "" || labelHash(cur) == lay.Labels[h.Key]:
			ops = append(ops, sheet.A1Op{Tab: tabName, Set: fmt.Sprintf("%s%d", colName(rank[h.Key]), headRank), Input: "'" + h.Label})
			labels[h.Key] = labelHash(h.Label)
		}
	}
	r := max(usedRows, headRank) + 1
	if row != nil {
		for _, k := range slices.Sorted(maps.Keys(row)) {
			if rank[k] > 0 {
				ops = append(ops, sheet.A1Op{Tab: tabName, Set: fmt.Sprintf("%s%d", colName(rank[k]), r), Input: row[k]})
			}
		}
	}
	var out []live.Op
	if len(ops) > 0 {
		var err error
		if out, err = sheet.Expand(g, ops, idGen); err != nil {
			return nil, lay, err
		}
	}
	if tab == "" {
		ts := g.Tabs()
		if len(ts) == 0 {
			return out, lay, nil
		}
		tab = ts[0].ID
	}
	head, _ := g.RowID(tab, headRank)
	cols := map[string]string{}
	for k, r := range rank {
		if id, ok := g.ColID(tab, r); ok {
			cols[k] = id
		}
	}
	kept := Layout{Tab: tab, Head: head, Cols: cols, Labels: labels}
	if row != nil {
		kept.row, _ = g.RowID(tab, r)
	}
	return out, kept, nil
}

func colName(n int) string {
	var b []byte
	for ; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('A' + (n-1)%26)}, b...)
	}
	return string(b)
}

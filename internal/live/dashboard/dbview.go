package dashboard

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
)

type dbTable struct {
	props []livedb.Prop
	rows  []livedb.Row
	cells [][]livedb.Cell
}

func (t dbTable) col(id string) (int, error) {
	if id == "title" {
		return 0, nil
	}
	if i := slices.IndexFunc(t.props, func(p livedb.Prop) bool { return p.ID == id }); i >= 0 {
		return i + 1, nil
	}
	return 0, fmt.Errorf("không có cột %s", id)
}

func (t dbTable) prop(col int) livedb.Prop {
	if col == 0 {
		return livedb.Prop{ID: "title", Type: "title"}
	}
	return t.props[col-1]
}

func (t dbTable) raw(row, col int) json.RawMessage {
	if col == 0 {
		b, _ := json.Marshal(t.rows[row].Title)
		return b
	}
	return t.rows[row].Values[t.props[col-1].ID]
}

func dbCard(c Card, recs []live.Record, resolve livedb.Resolver, names func(int64) string) (Result, []string) {
	if resolve == nil {
		resolve = func(string) ([]live.Record, error) { return nil, errNoResolve }
	}
	d := livedb.Load(recs)
	_, cells := d.Table(resolve, names)
	t := dbTable{props: d.Props(), rows: d.Rows(), cells: cells}
	meta := &Meta{}
	for _, v := range d.Views() {
		meta.Views = append(meta.Views, MetaItem{ID: v.ID, Name: v.Name})
	}
	for _, p := range t.props {
		meta.Props = append(meta.Props, MetaItem{ID: p.ID, Name: p.Name, Type: p.Type})
	}
	view, err := viewOf(c.Source, d.Views())
	if err == nil {
		err = filtersRead(d, view, resolve)
	}
	var r Result
	if err == nil {
		r, err = t.card(c, view)
	}
	if err != nil {
		r = Result{Error: err.Error()}
	}
	r.Meta = meta
	return r, linkedPages(c, d)
}

func (t dbTable) card(c Card, view livedb.View) (Result, error) {
	s := c.Source
	order := t.query(view)
	switch c.Type {
	case "kpi":
		return t.kpi(s, order)
	case "chart":
		return t.chart(s, order)
	}
	return t.table(view, order)
}

func viewOf(s *Source, views []livedb.View) (livedb.View, error) {
	if s.View == "" {
		return livedb.View{}, nil
	}
	i := slices.IndexFunc(views, func(v livedb.View) bool { return v.ID == s.View })
	if i < 0 {
		return livedb.View{}, fmt.Errorf("dạng xem không còn")
	}
	return views[i], nil
}

var errFilter = errors.New("bộ lọc của dạng xem dùng một cột không còn đọc được")

// filtersRead refuses a view that filters on something no longer there, which would let in rows the filter kept out.
func filtersRead(d *livedb.DB, view livedb.View, resolve livedb.Resolver) error {
	for _, f := range view.Filters {
		if f.Prop == "title" {
			continue
		}
		p, ok := d.Prop(f.Prop)
		if !ok {
			return errFilter
		}
		if p.Type != "rollup" {
			continue
		}
		if p.Rollup == nil {
			return errFilter
		}
		rel, ok := d.Prop(p.Rollup.Rel)
		if !ok || rel.Type != "relation" {
			return errFilter
		}
		recs, err := resolve(rel.Target)
		if err != nil {
			return errFilter
		}
		if _, ok := livedb.Load(recs).Prop(p.Rollup.Prop); !ok && p.Rollup.Fn != "count" {
			return errFilter
		}
	}
	return nil
}

// linkedPages lists the other databases whose values the card draws: the targets of the relation and rollup columns it
// shows. Columns only used to filter or sort are left out.
func linkedPages(c Card, d *livedb.DB) []string {
	view, err := viewOf(c.Source, d.Views())
	if err != nil {
		return nil
	}
	t := dbTable{props: d.Props()}
	var cols []int
	switch c.Type {
	case "kpi":
		if i, err := t.col(c.Source.Col); err == nil {
			cols = []int{i}
		}
	case "chart":
		label, series, err := t.chartCols(c.Source)
		if err != nil {
			return nil
		}
		cols = append(series, label)
	default:
		cols = t.tableCols(view)
	}
	var out []string
	for _, i := range cols {
		p := t.prop(i)
		if p.Type == "rollup" && p.Rollup != nil {
			p, _ = d.Prop(p.Rollup.Rel)
		}
		if p.Type == "relation" && !slices.Contains(out, p.Target) {
			out = append(out, p.Target)
		}
	}
	return out
}

var errNoResolve = fmt.Errorf("no resolver")

func (t dbTable) kpi(s *Source, order []int) (Result, error) {
	if s.Col == "" {
		if s.Agg != "count" {
			return Result{}, fmt.Errorf("chọn cột để tính")
		}
		return Result{Value: aggregate("count", nil, len(order))}, nil
	}
	col, err := t.col(s.Col)
	if err != nil {
		return Result{}, err
	}
	var nums []float64
	n := 0
	for _, r := range order {
		c := t.cells[r][col]
		if c.Text != "" {
			n++
		}
		if c.Num != nil {
			nums = append(nums, *c.Num)
		}
	}
	return Result{Value: aggregate(s.Agg, nums, n)}, nil
}

func (t dbTable) chartCols(s *Source) (label int, series []int, err error) {
	if label, err = t.col(cmp.Or(s.Label, "title")); err != nil {
		return 0, nil, err
	}
	for _, id := range s.Series {
		i, err := t.col(id)
		if err != nil {
			return 0, nil, err
		}
		series = append(series, i)
	}
	if len(series) == 0 {
		for i, p := range t.props {
			if p.Type == "number" || p.Type == "rollup" {
				series = append(series, i+1)
			}
		}
	}
	return label, series, nil
}

func (t dbTable) chart(s *Source, order []int) (Result, error) {
	label, cols, err := t.chartCols(s)
	if err != nil {
		return Result{}, err
	}
	if len(cols) == 0 {
		return Result{}, fmt.Errorf("không có cột số để vẽ")
	}
	order = order[:min(len(order), MaxPoints)]
	out := Result{Labels: make([]string, len(order)), Series: make([]Series, len(cols))}
	for i, r := range order {
		out.Labels[i] = t.cells[r][label].Text
	}
	for j, col := range cols {
		vals := make([]*float64, len(order))
		for i, r := range order {
			vals[i] = t.cells[r][col].Num
		}
		out.Series[j] = Series{Name: t.name(col), Values: vals}
	}
	return out, nil
}

func (t dbTable) name(col int) string {
	if col == 0 {
		return "Tên"
	}
	return t.props[col-1].Name
}

func (t dbTable) tableCols(view livedb.View) []int {
	cols := []int{}
	for _, id := range view.Props {
		if i, err := t.col(id); err == nil {
			cols = append(cols, i)
		}
	}
	if len(cols) == 0 {
		for i := range len(t.props) + 1 {
			cols = append(cols, i)
		}
	}
	if !slices.Contains(cols, 0) {
		cols = append([]int{0}, cols...)
	}
	return cols
}

func (t dbTable) table(view livedb.View, order []int) (Result, error) {
	cols := t.tableCols(view)
	out := Result{Head: []string{}, Rows: [][]any{}, More: len(order) > MaxTableRows}
	for _, c := range cols {
		out.Head = append(out.Head, t.name(c))
	}
	for _, r := range order[:min(len(order), MaxTableRows)] {
		row := make([]any, len(cols))
		for j, c := range cols {
			row[j] = t.cells[r][c].Text
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func (t dbTable) query(v livedb.View) []int {
	var order []int
	for r := range t.rows {
		if !slices.ContainsFunc(v.Filters, func(f livedb.Filter) bool { return !t.matches(r, f) }) {
			order = append(order, r)
		}
	}
	type key struct {
		col int
		dir int
	}
	var keys []key
	for _, s := range v.Sorts {
		if c, err := t.col(s.Prop); err == nil {
			keys = append(keys, key{c, map[bool]int{true: -1, false: 1}[s.Dir == "desc"]})
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		for _, k := range keys {
			if c := compareKeys(t.sortKey(a, k.col), t.sortKey(b, k.col)); c != 0 {
				return c * k.dir
			}
		}
		return 0
	})
	return order
}

type sortKey struct {
	num   float64
	isNum bool
	text  string
}

func compareKeys(a, b sortKey) int {
	if a.isNum && b.isNum {
		return cmp.Compare(a.num, b.num)
	}
	return sheet.CompareVietnamese(a.String(), b.String())
}

func (k sortKey) String() string {
	if k.isNum {
		return strconv.FormatFloat(k.num, 'f', -1, 64)
	}
	return k.text
}

func (t dbTable) sortKey(r, col int) sortKey {
	c, p, raw := t.cells[r][col], t.prop(col), t.raw(r, col)
	switch {
	case c.Num != nil:
		return sortKey{num: *c.Num, isNum: true}
	case p.Type == "checkbox":
		return sortKey{num: float64(boolInt(string(raw) == "1")), isNum: true}
	case p.Type == "select":
		for _, id := range refIDs(raw) {
			if i := slices.IndexFunc(p.Options, func(o livedb.Option) bool { return o.ID == id }); i >= 0 {
				return sortKey{num: float64(i), isNum: true}
			}
		}
		return sortKey{num: math.Inf(1), isNum: true}
	}
	return sortKey{text: strings.ToLower(c.Text)}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func refIDs(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var one string
	if json.Unmarshal(raw, &one) == nil && one != "" {
		return []string{one}
	}
	return nil
}

func (t dbTable) matches(r int, f livedb.Filter) bool {
	col, err := t.col(f.Prop)
	if err != nil {
		return true
	}
	c, p, raw := t.cells[r][col], t.prop(col), t.raw(r, col)
	empty := len(raw) == 0 || string(raw) == `""` || string(raw) == "[]"
	if p.Type == "rollup" {
		empty = c.Num == nil
	}
	on := string(raw) == "1"
	var val string
	if json.Unmarshal(f.Val, &val) != nil {
		var n float64
		if json.Unmarshal(f.Val, &n) == nil {
			val = strconv.FormatFloat(n, 'f', -1, 64)
		}
	}
	valNum, numErr := strconv.ParseFloat(strings.TrimSpace(val), 64)
	has := func() bool {
		switch {
		case p.Type == "select" || p.Type == "multi" || p.Type == "relation":
			return slices.Contains(refIDs(raw), val)
		case p.Type == "person":
			var uids []int64
			_ = json.Unmarshal(raw, &uids)
			return numErr == nil && slices.Contains(uids, int64(valNum))
		case c.Num != nil && val != "" && numErr == nil:
			return *c.Num == valNum
		}
		return strings.ToLower(c.Text) == strings.ToLower(val)
	}
	compare := func() (int, bool) {
		if c.Num != nil {
			return cmp.Compare(*c.Num, valNum), numErr == nil
		}
		return strings.Compare(c.Text, val), true
	}
	switch f.Op {
	case "empty":
		return (p.Type == "checkbox" && !on) || (p.Type != "checkbox" && empty)
	case "notempty":
		return (p.Type == "checkbox" && on) || (p.Type != "checkbox" && !empty)
	case "checked":
		return on
	case "unchecked":
		return !on
	case "eq":
		return has()
	case "neq":
		return !has()
	case "contains":
		return strings.Contains(strings.ToLower(c.Text), strings.ToLower(val))
	case "gt", "lt":
		n, ok := compare()
		return !empty && val != "" && ok && ((f.Op == "gt" && n > 0) || (f.Op == "lt" && n < 0))
	}
	return true
}

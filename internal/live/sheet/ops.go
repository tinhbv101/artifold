package sheet

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"teampages/internal/live"
)

// A new sheet, and a new tab, start with this extent.
const (
	DefaultTabName = "Trang tính 1"
	defaultRows    = 50
	defaultCols    = 26
	// MaxWriteOps caps the record ops one sheet_write may expand to.
	MaxWriteOps = 2000
)

var ErrTooMany = errors.New("Quá nhiều thay đổi trong một lần — hãy chia nhỏ")

// A1Op is one sheet_write op in A1 form; exactly one action field is set.
type A1Op struct {
	Tab          string         `json:"tab,omitempty" jsonschema:"tab name for set, clear, format and row/column ops; default the first tab"`
	Set          string         `json:"set,omitempty" jsonschema:"a cell such as B2 with input; with inputs, the block's top-left cell or its exact range such as A1:C2"`
	Input        any            `json:"input,omitempty" jsonschema:"cell content as typed: a number, true/false, text, or a formula starting with = in A1 form; text starting with ' stays text"`
	Inputs       [][]any        `json:"inputs,omitempty" jsonschema:"rows of inputs for a block; null clears that cell's value"`
	Fmt          map[string]any `json:"fmt,omitempty" jsonschema:"number format {k: num|cur|pct|date|text, d?: decimals 0-10, cur?: VND|USD|EUR}; {} removes it; omitted keeps the current one"`
	Clear        string         `json:"clear,omitempty" jsonschema:"range whose values are removed (formats stay), such as A1:C9, C:C or 2:4"`
	Format       string         `json:"format,omitempty" jsonschema:"range to give fmt"`
	InsertRows   *Span          `json:"insert_rows,omitempty" jsonschema:"insert count rows so the first new one is row at"`
	DeleteRows   *Span          `json:"delete_rows,omitempty" jsonschema:"delete count rows starting at row at"`
	InsertCols   *Span          `json:"insert_cols,omitempty" jsonschema:"insert count columns so the first new one is column at (A = 1)"`
	DeleteCols   *Span          `json:"delete_cols,omitempty" jsonschema:"delete count columns starting at column at (A = 1)"`
	AddTab       string         `json:"add_tab,omitempty" jsonschema:"name of a new tab (added last, 50 rows × 26 columns)"`
	RenameTab    []string       `json:"rename_tab,omitempty" jsonschema:"[old name, new name]"`
	DeleteTab    string         `json:"delete_tab,omitempty" jsonschema:"name of the tab to delete; the last tab cannot be deleted"`
	Width        string         `json:"width,omitempty" jsonschema:"whole columns to resize, such as A:A or B:D; needs px"`
	Px           int            `json:"px,omitempty" jsonschema:"column width in px for width, 1-2000"`
	Chart        *ChartSpec     `json:"chart,omitempty" jsonschema:"add a chart drawn from a range: first column labels, other columns series, first row series names when it holds text"`
	Validation   *ListSpec      `json:"validation,omitempty" jsonschema:"add a dropdown list to the cells of a range"`
	CondFormat   *CondSpec      `json:"cond_format,omitempty" jsonschema:"add a conditional colour rule to a range"`
	DeleteObject string         `json:"delete_object,omitempty" jsonschema:"id of a chart, dropdown list, colour rule, named range, protection or pivot to remove, from sheet_read objects"`
	Sort         *SortSpec      `json:"sort,omitempty" jsonschema:"sort whole rows of a range by one column, rewriting the data for everyone"`
	Name         *NameSpec      `json:"name,omitempty" jsonschema:"add, move, rename or delete a named range used in formulas by its name"`
	Protect      *ProtectSpec   `json:"protect,omitempty" jsonschema:"protect a range so only the page owner and the listed members can change it (page owner only)"`
	Pivot        *PivotSpec     `json:"pivot,omitempty" jsonschema:"add a pivot table summarising a range whose first row holds headers"`
}

// Span is a run of rows or columns by 1-based position.
type Span struct {
	At    int `json:"at" jsonschema:"1-based row or column number"`
	Count int `json:"count,omitempty" jsonschema:"how many; default 1"`
}

// Expand turns A1 ops into record ops, applied in order; it grows the extent as needed and updates g to match.
func Expand(g *Grid, ops []A1Op, idGen func() string) ([]live.Op, error) {
	return expand(g, ops, idGen, MaxWriteOps)
}

type expander struct {
	g       *Grid
	newID   func() string
	max     int
	data    map[rkey]map[string]json.RawMessage // working copies, emitted only once touched
	touched map[rkey]bool
	order   []rkey
}

func expand(g *Grid, ops []A1Op, idGen func() string, maxOps int) ([]live.Op, error) {
	e := &expander{g: g, newID: idGen, max: maxOps, data: map[rkey]map[string]json.RawMessage{}, touched: map[rkey]bool{}}
	// An empty store (or one whose seed failed) gets the default sheet first.
	if _, ok := g.raw[rkey{"meta", "sheet"}]; !ok {
		if err := e.newSheet(); err != nil {
			return nil, err
		}
	}
	for i, op := range ops {
		if err := e.apply(op); errors.Is(err, ErrTooMany) {
			return nil, ErrTooMany
		} else if err != nil {
			return nil, fmt.Errorf("thao tác %d: %w", i+1, err)
		}
	}
	return e.ops()
}

func (e *expander) ops() ([]live.Op, error) {
	out := make([]live.Op, 0, len(e.order))
	for _, k := range e.order {
		if k.coll == "rows" && rowTooBig(e.data[k]) {
			return nil, e.rowTooBig(k.id)
		}
		b, err := marshal(e.data[k])
		if err != nil {
			return nil, err
		}
		// Whole records are safe: the caller holds the write lock from snapshot to commit.
		out = append(out, live.Op{Op: "set", Coll: k.coll, ID: k.id, Data: b})
	}
	return out, nil
}

// rowTooBig names the row by A1 number and tab, which the store's refusal (by row id) cannot.
func (e *expander) rowTooBig(id string) error {
	tab := str(e.data[rkey{"rows", id}]["tab"])
	for _, t := range e.g.tabs {
		if t.ID == tab {
			return fmt.Errorf("%w: dòng %d, trang tính %q", ErrRowTooBig, e.g.rows[tab].rank[id], t.Name)
		}
	}
	return ErrRowTooBig
}

func js(v any) json.RawMessage {
	b, _ := marshal(v)
	return b
}

// get returns the working copy of a record, nil when it does not exist; changes need put.
func (e *expander) get(coll, id string) map[string]json.RawMessage {
	k := rkey{coll, id}
	if m, ok := e.data[k]; ok {
		return m
	}
	raw, ok := e.g.raw[k]
	if !ok {
		return nil
	}
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &m)
	e.data[k] = m
	return m
}

func (e *expander) put(coll, id string, m map[string]json.RawMessage) error {
	k := rkey{coll, id}
	e.data[k] = m
	if !e.touched[k] {
		if err := e.budget(1); err != nil {
			return err
		}
		e.touched[k] = true
		e.order = append(e.order, k)
	}
	return nil
}

// budget refuses before building n more records, so huge requests cost no memory.
func (e *expander) budget(n int) error {
	if len(e.order)+n > e.max {
		return ErrTooMany
	}
	return nil
}

// id returns a fresh id unused by any tab, row or column.
func (e *expander) id() (string, error) {
	for range 100 {
		id := e.newID()
		if !live.ValidID(id) || rowFields[id] {
			continue
		}
		taken := false
		for _, coll := range []string{"tabs", "rows", "cols", "charts", "validations", "condfmts", "names", "protections", "pivots"} {
			_, inGrid := e.g.raw[rkey{coll, id}]
			_, inBatch := e.data[rkey{coll, id}]
			taken = taken || inGrid || inBatch
		}
		if !taken {
			return id, nil
		}
	}
	return "", errors.New("không tạo được mã mới")
}

func (e *expander) newSheet() error {
	id, err := e.id()
	if err != nil {
		return err
	}
	meta := map[string]json.RawMessage{"v": js(1), "title": js(""), "tabs": js([]string{id}), "tz": js(DefaultTZ)}
	if err := e.put("meta", "sheet", meta); err != nil {
		return err
	}
	e.g.tz = DefaultTZ
	return e.addTabID(id, DefaultTabName)
}

func (e *expander) addTabID(id, name string) error {
	if err := e.put("tabs", id, map[string]json.RawMessage{"name": js(name)}); err != nil {
		return err
	}
	e.g.tabs = append(e.g.tabs, Tab{ID: id, Name: name})
	e.g.rows[id], e.g.cols[id] = newAxis(nil), newAxis(nil)
	return e.grow(id, defaultRows, defaultCols)
}

func (e *expander) apply(op A1Op) error {
	n := 0
	for _, has := range []bool{op.Set != "", op.Clear != "", op.Format != "", op.InsertRows != nil, op.DeleteRows != nil,
		op.InsertCols != nil, op.DeleteCols != nil, op.AddTab != "", op.RenameTab != nil, op.DeleteTab != "", op.Width != "",
		op.Chart != nil, op.Validation != nil, op.CondFormat != nil, op.DeleteObject != "", op.Sort != nil,
		op.Name != nil, op.Protect != nil, op.Pivot != nil} {
		if has {
			n++
		}
	}
	if n != 1 {
		return errors.New("mỗi thao tác cần đúng một lệnh: set, clear, format, width, insert_rows, delete_rows, insert_cols, delete_cols, add_tab, rename_tab, delete_tab, chart, validation, cond_format, delete_object, sort, name, protect hoặc pivot")
	}
	switch {
	case op.DeleteObject != "":
		return e.deleteObject(op.DeleteObject)
	case op.AddTab != "":
		return e.addTab(op.AddTab)
	case op.RenameTab != nil:
		return e.renameTab(op.RenameTab)
	case op.DeleteTab != "":
		return e.deleteTab(op.DeleteTab)
	}
	t, err := e.tab(op.Tab)
	if err != nil {
		return err
	}
	switch {
	case op.Set != "":
		return e.set(t.ID, op)
	case op.Clear != "":
		return e.clear(t.ID, op.Clear)
	case op.Format != "":
		return e.format(t.ID, op.Format, op.Fmt)
	case op.Width != "":
		return e.width(t.ID, op.Width, op.Px)
	case op.Chart != nil:
		return e.addChart(t.ID, *op.Chart)
	case op.Validation != nil:
		return e.addList(t.ID, *op.Validation)
	case op.CondFormat != nil:
		return e.addCondFmt(t.ID, *op.CondFormat)
	case op.Sort != nil:
		return e.sortRows(t.ID, *op.Sort)
	case op.Name != nil:
		return e.name(t.ID, *op.Name)
	case op.Protect != nil:
		return e.protect(t.ID, *op.Protect)
	case op.Pivot != nil:
		return e.addPivot(t.ID, *op.Pivot)
	case op.InsertRows != nil:
		return e.insertSpan(t.ID, "rows", *op.InsertRows)
	case op.DeleteRows != nil:
		return e.deleteSpan(t.ID, "rows", *op.DeleteRows)
	case op.InsertCols != nil:
		return e.insertSpan(t.ID, "cols", *op.InsertCols)
	}
	return e.deleteSpan(t.ID, "cols", *op.DeleteCols)
}

func (e *expander) tab(name string) (Tab, error) {
	if name == "" {
		if len(e.g.tabs) == 0 {
			return Tab{}, errors.New("bảng tính chưa có trang tính nào")
		}
		return e.g.tabs[0], nil
	}
	t, ok := e.g.TabByName(name)
	if !ok {
		return Tab{}, &UnknownTabError{Name: name}
	}
	return t, nil
}

func badTabName(name string) error {
	return fmt.Errorf("tên trang tính %q không hợp lệ: dài 1–%d ký tự, không chứa ' ! [ ] * ? / \\ :", name, maxNameRunes)
}

func (e *expander) addTab(name string) error {
	if !ValidTabName(name) {
		return badTabName(name)
	}
	if _, dup := e.g.TabByName(name); dup {
		return fmt.Errorf("tên trang tính %q đã có", name)
	}
	if len(e.g.tabs) >= MaxTabs {
		return fmt.Errorf("tối đa %d trang tính", MaxTabs)
	}
	id, err := e.id()
	if err != nil {
		return err
	}
	meta := e.get("meta", "sheet")
	var ids []string
	_ = json.Unmarshal(meta["tabs"], &ids)
	meta["tabs"] = js(append(ids, id))
	if err := e.put("meta", "sheet", meta); err != nil {
		return err
	}
	return e.addTabID(id, name)
}

func (e *expander) renameTab(names []string) error {
	if len(names) != 2 {
		return errors.New("rename_tab cần [tên cũ, tên mới]")
	}
	t, err := e.tab(names[0])
	if err != nil {
		return err
	}
	if !ValidTabName(names[1]) {
		return badTabName(names[1])
	}
	if other, dup := e.g.TabByName(names[1]); dup && other.ID != t.ID {
		return fmt.Errorf("tên trang tính %q đã có", names[1])
	}
	m := e.get("tabs", t.ID)
	m["name"] = js(names[1])
	for i := range e.g.tabs {
		if e.g.tabs[i].ID == t.ID {
			e.g.tabs[i].Name = names[1]
		}
	}
	return e.put("tabs", t.ID, m)
}

func (e *expander) deleteTab(name string) error {
	t, err := e.tab(name)
	if err != nil {
		return err
	}
	if len(e.g.tabs) == 1 {
		return errors.New("không thể xoá trang tính cuối cùng")
	}
	m := e.get("tabs", t.ID)
	m["gone"] = js(1)
	e.g.tabs = slices.DeleteFunc(e.g.tabs, func(x Tab) bool { return x.ID == t.ID })
	delete(e.g.rows, t.ID)
	delete(e.g.cols, t.ID)
	return e.put("tabs", t.ID, m)
}

func (e *expander) axis(tab, coll string) *axis {
	if coll == "rows" {
		return e.g.rows[tab]
	}
	return e.g.cols[tab]
}

var errCols = fmt.Errorf("tối đa %d cột mỗi trang tính", MaxCols)

// grow extends a tab to at least rows × cols.
func (e *expander) grow(tab string, rows, cols int) error {
	n, c := e.g.Extent(tab)
	addR, addC := max(0, rows-n), max(0, cols-c)
	if c+addC > MaxCols {
		return errCols
	}
	if err := e.budget(addR + addC); err != nil {
		return err
	}
	if addR > 0 {
		if err := e.insert(tab, "rows", n, addR); err != nil {
			return err
		}
	}
	if addC > 0 {
		return e.insert(tab, "cols", c, addC)
	}
	return nil
}

// insert adds n rows or columns before 0-based index i; rows tied with the one before are re-keyed in the batch.
func (e *expander) insert(tab, coll string, i, n int) error {
	a := e.axis(tab, coll)
	lo := ""
	if i > 0 {
		lo = a.ats[i-1]
	}
	j := i
	for lo != "" && j < len(a.ats) && a.ats[j] == lo {
		j++
	}
	hi := ""
	if j < len(a.ats) {
		hi = a.ats[j]
	}
	if err := e.budget(n + j - i); err != nil {
		return err
	}
	keys, err := NKeysBetween(lo, hi, n+j-i)
	if err != nil {
		return err
	}
	for k := i; k < j; k++ {
		m := e.get(coll, a.ids[k])
		m["at"] = js(keys[n+k-i])
		a.ats[k] = keys[n+k-i]
		if err := e.put(coll, a.ids[k], m); err != nil {
			return err
		}
	}
	ids := make([]string, n)
	for k := range ids {
		if ids[k], err = e.id(); err != nil {
			return err
		}
		if err := e.put(coll, ids[k], map[string]json.RawMessage{"tab": js(tab), "at": js(keys[k])}); err != nil {
			return err
		}
	}
	a.ids = slices.Insert(a.ids, i, ids...)
	a.ats = slices.Insert(a.ats, i, keys[:n]...)
	a.reindex()
	return nil
}

// remove marks n rows or columns from 0-based index i gone; a row's cells go with it.
func (e *expander) remove(tab, coll string, i, n int) error {
	a := e.axis(tab, coll)
	if err := e.budget(n); err != nil {
		return err
	}
	gone := e.g.goneCols
	if coll == "rows" {
		gone = e.g.goneRows
	}
	for k := i; k < i+n; k++ {
		id, at := a.ids[k], a.ats[k]
		if err := e.put(coll, id, map[string]json.RawMessage{"tab": js(tab), "at": js(at), "gone": js(1)}); err != nil {
			return err
		}
		gone[id] = entry{id, at, tab}
		delete(e.g.inputs, id)
	}
	a.ids = slices.Delete(a.ids, i, i+n)
	a.ats = slices.Delete(a.ats, i, i+n)
	a.reindex()
	return nil
}

func (a *axis) reindex() {
	clear(a.rank)
	for i, id := range a.ids {
		a.rank[id] = i + 1
	}
}

func spanCount(sp Span) (int, error) {
	count := cmp.Or(sp.Count, 1)
	if sp.At < 1 || count < 1 {
		return 0, errors.New("at và count phải từ 1")
	}
	return count, nil
}

func (e *expander) insertSpan(tab, coll string, sp Span) error {
	count, err := spanCount(sp)
	if err != nil {
		return err
	}
	if n := len(e.axis(tab, coll).ids); sp.At > n+1 {
		rows, cols := sp.At-1, 0
		if coll == "cols" {
			rows, cols = 0, sp.At-1
		}
		if err := e.grow(tab, rows, cols); err != nil {
			return err
		}
	}
	if coll == "cols" && len(e.axis(tab, coll).ids)+count > MaxCols {
		return errCols
	}
	return e.insert(tab, coll, sp.At-1, count)
}

func (e *expander) deleteSpan(tab, coll string, sp Span) error {
	count, err := spanCount(sp)
	if err != nil {
		return err
	}
	if n := len(e.axis(tab, coll).ids); sp.At+count-1 > n {
		what := "dòng"
		if coll == "cols" {
			what = "cột"
		}
		return fmt.Errorf("trang tính chỉ có %d %s", n, what)
	}
	return e.remove(tab, coll, sp.At-1, count)
}

// parseRange reads A1, A1:C9, C:E or 2:4; zero rows (or columns) mean whole columns (or rows).
func parseRange(s string) (r0, c0, r1, c1 int, err error) {
	a, b, isRange := strings.Cut(strings.TrimSpace(s), ":")
	if !isRange {
		b = a
	}
	c0, r0, ok1 := parseEnd(a)
	c1, r1, ok2 := parseEnd(b)
	if !ok1 || !ok2 || (r0 == 0) != (r1 == 0) || (c0 == 0) != (c1 == 0) || (!isRange && (r0 == 0 || c0 == 0)) {
		return 0, 0, 0, 0, fmt.Errorf("địa chỉ %q không hợp lệ", s)
	}
	return min(r0, r1), min(c0, c1), max(r0, r1), max(c0, c1), nil
}

func parseEnd(s string) (col, row int, ok bool) {
	if col, row, ok = parseA1(s); ok {
		return col, row, true
	}
	t := strings.ReplaceAll(s, "$", "")
	letters := strings.IndexFunc(t, func(r rune) bool { return r > 0x7f || !isLetter(byte(r)) }) < 0
	if col, _, ok = parseA1(t + "1"); ok && letters {
		return col, 0, true
	}
	if _, row, ok = parseA1("A" + t); ok && t != "" && t[0] >= '0' && t[0] <= '9' {
		return 0, row, true
	}
	return 0, 0, false
}

// area resolves a range on a tab, whole columns and rows taken up to the extent.
func (e *expander) area(tab, s string) (r0, c0, r1, c1 int, whole bool, err error) {
	if r0, c0, r1, c1, err = parseRange(s); err != nil {
		return
	}
	n, c := e.g.Extent(tab)
	if r0 == 0 {
		r0, r1, whole = 1, n, true
	}
	if c0 == 0 {
		c0, c1, whole = 1, c, true
	}
	return
}

func a1(r, c int) string { return fmt.Sprintf("%s%d", colName(c), r) }

func (e *expander) set(tab string, op A1Op) error {
	r0, c0, r1, c1, err := parseRange(op.Set)
	if err == nil && (r0 == 0 || c0 == 0) {
		err = fmt.Errorf("set cần ô hoặc vùng ô, không nhận %q", op.Set)
	}
	if err != nil {
		return err
	}
	single := r0 == r1 && c0 == c1
	if op.Inputs == nil {
		switch {
		case op.Input == nil:
			return errors.New("set cần input hoặc inputs")
		case !single:
			return errors.New("input chỉ dành cho một ô; dùng inputs cho một vùng")
		}
		if err := e.grow(tab, r0, c0); err != nil {
			return err
		}
		return e.editCell(tab, r0, c0, e.setter(tab, op.Input, op.Fmt))
	}
	rows, cols := len(op.Inputs), 0
	for _, row := range op.Inputs {
		cols = max(cols, len(row))
	}
	if rows == 0 || cols == 0 {
		return errors.New("inputs trống")
	}
	if !single {
		for _, row := range op.Inputs {
			if rows != r1-r0+1 || len(row) != c1-c0+1 {
				return fmt.Errorf("vùng %s có %d dòng × %d cột, inputs không khớp", op.Set, r1-r0+1, c1-c0+1)
			}
		}
	}
	if err := e.grow(tab, r0+rows-1, c0+cols-1); err != nil {
		return err
	}
	for i, row := range op.Inputs {
		for j, v := range row {
			if err := e.editCell(tab, r0+i, c0+j, e.setter(tab, v, op.Fmt)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *expander) setter(tab string, v any, f map[string]any) func(map[string]json.RawMessage) error {
	return func(cell map[string]json.RawMessage) error {
		in, err := e.input(tab, v)
		if err != nil {
			return err
		}
		if in == nil {
			delete(cell, "in")
		} else {
			cell["in"] = in
		}
		setFmt(cell, f)
		return nil
	}
}

// setFmt leaves the format alone when f is nil and removes it when f is empty.
func setFmt(cell map[string]json.RawMessage, f map[string]any) {
	switch {
	case f == nil:
	case len(f) == 0:
		delete(cell, "fmt")
	default:
		cell["fmt"] = js(f)
	}
}

// input stores a value as typed: strings go through ParseInput, formulas to id form; nil means no value.
func (e *expander) input(tab string, v any) (json.RawMessage, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case bool, float64, int:
		return js(v), nil
	case string:
		if v == "" {
			return nil, nil
		}
		if !strings.HasPrefix(v, "=") {
			return js(ParseInput(v)), nil
		}
		s, err := ToIDForm(e.g, tab, v)
		if outs := outsides(err); len(outs) > 0 {
			for _, o := range outs {
				if err := e.grow(o.Tab, o.Rows, o.Cols); err != nil {
					return nil, err
				}
			}
			s, err = ToIDForm(e.g, tab, v)
		}
		return js(s), err
	}
	return nil, errors.New("giá trị phải là số, chuỗi hoặc true/false")
}

// outsides lists the tabs a formula needs grown, from one OutsideError or several joined.
func outsides(err error) []*OutsideError {
	errs := []error{err}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		errs = j.Unwrap()
	}
	var out []*OutsideError
	for _, x := range errs {
		var o *OutsideError
		if errors.As(x, &o) {
			out = append(out, o)
		}
	}
	return out
}

// editCell changes one cell inside the extent; an emptied cell is removed from its row.
func (e *expander) editCell(tab string, r, c int, f func(map[string]json.RawMessage) error) error {
	rowID, _ := e.g.RowID(tab, r)
	colID, _ := e.g.ColID(tab, c)
	row := e.get("rows", rowID)
	cell := map[string]json.RawMessage{}
	if raw, ok := row[colID]; ok {
		_ = json.Unmarshal(raw, &cell)
	}
	if err := f(cell); err != nil {
		return fmt.Errorf("ô %s: %w", a1(r, c), err)
	}
	if e.g.inputs[rowID] == nil {
		e.g.inputs[rowID] = map[string]any{}
	}
	delete(e.g.inputs[rowID], colID)
	if len(cell) == 0 {
		if _, had := row[colID]; !had {
			return nil
		}
		delete(row, colID)
		return e.put("rows", rowID, row)
	}
	b := js(cell)
	if err := validCell(b); err != nil {
		return fmt.Errorf("ô %s: %w", a1(r, c), err)
	}
	var in any
	if json.Unmarshal(cell["in"], &in) == nil && in != nil {
		e.g.inputs[rowID][colID] = in
	}
	row[colID] = b
	return e.put("rows", rowID, row)
}

func (e *expander) clear(tab, s string) error {
	r0, c0, r1, c1, _, err := e.area(tab, s)
	if err != nil {
		return err
	}
	n, c := e.g.Extent(tab)
	for r := r0; r <= min(r1, n); r++ {
		rowID, _ := e.g.RowID(tab, r)
		row := e.get("rows", rowID)
		for col := c0; col <= min(c1, c); col++ {
			colID, _ := e.g.ColID(tab, col)
			if _, ok := row[colID]; !ok {
				continue
			}
			if err := e.editCell(tab, r, col, func(cell map[string]json.RawMessage) error { delete(cell, "in"); return nil }); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *expander) format(tab, s string, f map[string]any) error {
	if f == nil {
		return errors.New("format cần fmt")
	}
	r0, c0, r1, c1, whole, err := e.area(tab, s)
	if err != nil {
		return err
	}
	if !whole {
		if err := e.grow(tab, r1, c1); err != nil {
			return err
		}
	} else if err := e.budget(r1 - r0 + 1); err != nil {
		return err
	}
	for r := r0; r <= r1; r++ {
		for c := c0; c <= c1; c++ {
			if err := e.editCell(tab, r, c, func(cell map[string]json.RawMessage) error { setFmt(cell, f); return nil }); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *expander) width(tab, s string, px int) error {
	if px < 1 || px > maxSize {
		return fmt.Errorf("px phải từ 1 đến %d", maxSize)
	}
	r0, c0, _, c1, err := parseRange(s)
	if err == nil && (r0 != 0 || c0 == 0) {
		err = fmt.Errorf("width cần cột như A:A hoặc B:D, không nhận %q", s)
	}
	if err != nil {
		return err
	}
	if err := e.grow(tab, 1, c1); err != nil {
		return err
	}
	for c := c0; c <= c1; c++ {
		id, _ := e.g.ColID(tab, c)
		m := e.get("cols", id)
		m["w"] = js(px)
		if err := e.put("cols", id, m); err != nil {
			return err
		}
	}
	return nil
}

// parseSeed applies sheet.json to a new default sheet; a broken file is logged and leaves just the default.
func parseSeed(b []byte) ([]live.Op, error) {
	ops, err := seedOps(b)
	if err == nil {
		out, err2 := expand(Load(nil), ops, seedIDs(), MaxRecords+1)
		if err2 == nil {
			return out, nil
		}
		err = err2
	}
	log.Printf("sheet.json: %v; seeding the default sheet", err)
	return expand(Load(nil), nil, seedIDs(), MaxRecords+1)
}

func seedIDs() func() string {
	n := 0
	return func() string { n++; return fmt.Sprint("s", n) }
}

func seedOps(b []byte) ([]A1Op, error) {
	t := bytes.TrimSpace(b)
	if t == nil {
		return nil, nil
	}
	if len(t) > 0 && t[0] == '[' {
		var ops []A1Op
		return ops, json.Unmarshal(t, &ops)
	}
	tabs, err := seedTabs(t)
	if err != nil {
		return nil, err
	}
	// All tabs first, so a formula may reference a tab later in the file.
	var ops, blocks []A1Op
	for i, tb := range tabs {
		if i == 0 {
			ops = append(ops, A1Op{RenameTab: []string{DefaultTabName, tb.name}})
		} else {
			ops = append(ops, A1Op{AddTab: tb.name})
		}
		if slices.ContainsFunc(tb.rows, func(r []any) bool { return len(r) > 0 }) {
			blocks = append(blocks, A1Op{Tab: tb.name, Set: "A1", Inputs: tb.rows})
		}
	}
	return append(ops, blocks...), nil
}

type seedTab struct {
	name string
	rows [][]any
}

// seedTabs reads {tabs:{name:rows}} keeping the file's tab order, which a Go map would lose.
func seedTabs(b []byte) ([]seedTab, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	delim := func(want json.Delim) error {
		tok, err := dec.Token()
		if err == nil && tok != want {
			err = fmt.Errorf("cần %q", want)
		}
		return err
	}
	if err := delim('{'); err != nil {
		return nil, err
	}
	var out []seedTab
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if key != "tabs" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
			continue
		}
		if err := delim('{'); err != nil {
			return nil, err
		}
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				return nil, err
			}
			tb := seedTab{name: fmt.Sprint(name)}
			if err := dec.Decode(&tb.rows); err != nil {
				return nil, err
			}
			out = append(out, tb)
		}
		if err := delim('}'); err != nil {
			return nil, err
		}
	}
	return out, delim('}')
}

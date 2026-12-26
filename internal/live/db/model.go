package db

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

type Option struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type Rollup struct {
	Rel  string `json:"rel"`
	Prop string `json:"prop"`
	Fn   string `json:"fn"`
}

type Prop struct {
	ID      string   `json:"-"`
	At      string   `json:"at"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Options []Option `json:"options,omitempty"`
	Target  string   `json:"target,omitempty"`
	Rollup  *Rollup  `json:"rollup,omitempty"`
}

// Option finds a choice by id.
func (p Prop) Option(id string) (Option, bool) {
	i := slices.IndexFunc(p.Options, func(o Option) bool { return o.ID == id })
	if i < 0 {
		return Option{}, false
	}
	return p.Options[i], true
}

type Row struct {
	ID     string
	At     string
	Title  string
	Values map[string]json.RawMessage
}

type Filter struct {
	Prop string          `json:"prop"`
	Op   string          `json:"op"`
	Val  json.RawMessage `json:"val,omitempty"`
}

type Sort struct {
	Prop string `json:"prop"`
	Dir  string `json:"dir"`
}

type View struct {
	ID      string   `json:"-"`
	At      string   `json:"at"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Filters []Filter `json:"filters,omitempty"`
	Sorts   []Sort   `json:"sorts,omitempty"`
	Group   string   `json:"group,omitempty"`
	Date    string   `json:"date,omitempty"`
	End     string   `json:"end,omitempty"`
	Deps    string   `json:"deps,omitempty"`
	Props   []string `json:"props,omitempty"`
}

type Comment struct {
	ID       string `json:"id"`
	Row      string `json:"row"`
	Text     string `json:"text"`
	By       string `json:"by"`
	UID      int64  `json:"uid"`
	At       int64  `json:"at"`
	Parent   string `json:"parent,omitempty"`
	Resolved int    `json:"resolved,omitempty"`
	Gone     int    `json:"gone,omitempty"`
}

type bodyBlock struct {
	doc.Block
	Row string `json:"row"`
}

// DB is a loaded database in display order; body blocks and comments of deleted rows are left out.
type DB struct {
	props    []Prop
	rows     []Row
	views    []View
	body     map[string][]doc.Block
	comments []Comment
}

func byAt[T any](at func(T) (string, string)) func(x, y T) int {
	return func(x, y T) int {
		ax, ix := at(x)
		ay, iy := at(y)
		return cmp.Or(strings.Compare(ax, ay), strings.Compare(ix, iy))
	}
}

func Load(recs []live.Record) *DB {
	d := &DB{body: map[string][]doc.Block{}}
	var blocks []bodyBlock
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		switch r.Coll {
		case "props":
			var p Prop
			if json.Unmarshal(r.Data, &p) == nil {
				p.ID = r.ID
				d.props = append(d.props, p)
			}
		case "rows":
			var vals map[string]json.RawMessage
			if json.Unmarshal(r.Data, &vals) == nil {
				row := Row{ID: r.ID, At: str(vals["at"]), Title: str(vals[TitleProp]), Values: vals}
				delete(vals, "at")
				delete(vals, TitleProp)
				d.rows = append(d.rows, row)
			}
		case "views":
			var v View
			if json.Unmarshal(r.Data, &v) == nil {
				v.ID = r.ID
				d.views = append(d.views, v)
			}
		case "body":
			var b bodyBlock
			if json.Unmarshal(r.Data, &b) == nil {
				b.ID = r.ID
				blocks = append(blocks, b)
			}
		case "comments":
			var c Comment
			if json.Unmarshal(r.Data, &c) == nil && c.Gone != 1 {
				c.ID = r.ID
				d.comments = append(d.comments, c)
			}
		}
	}
	slices.SortFunc(d.props, byAt(func(p Prop) (string, string) { return p.At, p.ID }))
	slices.SortFunc(d.rows, byAt(func(r Row) (string, string) { return r.At, r.ID }))
	slices.SortFunc(d.views, byAt(func(v View) (string, string) { return v.At, v.ID }))
	slices.SortFunc(blocks, byAt(func(b bodyBlock) (string, string) { return b.At, b.ID }))
	alive := map[string]bool{}
	for _, r := range d.rows {
		alive[r.ID] = true
	}
	for _, b := range blocks {
		if alive[b.Row] {
			d.body[b.Row] = append(d.body[b.Row], b.Block)
		}
	}
	d.comments = slices.DeleteFunc(d.comments, func(c Comment) bool { return c.Parent == "" && !alive[c.Row] })
	slices.SortFunc(d.comments, func(x, y Comment) int { return cmp.Or(cmp.Compare(x.At, y.At), strings.Compare(x.ID, y.ID)) })
	return d
}

func (d *DB) Props() []Prop { return slices.Clone(d.props) }
func (d *DB) Rows() []Row   { return slices.Clone(d.rows) }
func (d *DB) Views() []View { return slices.Clone(d.views) }

// Body lists a row's blocks in order.
func (d *DB) Body(row string) []doc.Block { return slices.Clone(d.body[row]) }

// Comments lists live comments by time, replies included.
func (d *DB) Comments() []Comment { return slices.Clone(d.comments) }

// CalendarProps are the date properties a calendar outside the page shows: those of the calendar views, or the first one.
func (d *DB) CalendarProps() []Prop {
	first := slices.IndexFunc(d.props, func(p Prop) bool { return p.Type == "date" })
	if first < 0 {
		return nil
	}
	var out []Prop
	for _, v := range d.views {
		if v.Type != "calendar" {
			continue
		}
		p, ok := d.Prop(v.Date)
		if !ok || p.Type != "date" {
			p = d.props[first]
		}
		if !slices.ContainsFunc(out, func(x Prop) bool { return x.ID == p.ID }) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return d.props[first : first+1]
	}
	return out
}

// Names reports whether a person property of the row holds uid.
func (d *DB) Names(r Row, uid int64) bool {
	return slices.ContainsFunc(d.props, func(p Prop) bool {
		var who []int64
		return p.Type == "person" && json.Unmarshal(r.Values[p.ID], &who) == nil && slices.Contains(who, uid)
	})
}

// Text is the row's value of a property that holds text, such as a day.
func (r Row) Text(prop string) string { return str(r.Values[prop]) }

func (d *DB) Prop(id string) (Prop, bool) {
	i := slices.IndexFunc(d.props, func(p Prop) bool { return p.ID == id })
	if i < 0 {
		return Prop{}, false
	}
	return d.props[i], true
}

// Resolver reads another database page's records with the reader's access; an error means the reader cannot view it.
type Resolver func(pageID string) ([]live.Record, error)

// Cell is one displayed value; Num is set for numbers and rollups.
type Cell struct {
	Text string
	Num  *float64
}

// Table returns the header (title first, then every property) and each row's cells, resolving relations and rollups
// through resolve once per target; names gives a member's display name (nil: ids).
func (d *DB) Table(resolve Resolver, names func(uid int64) string) ([]string, [][]Cell) {
	head := []string{"Tên"}
	for _, p := range d.props {
		head = append(head, p.Name)
	}
	targets := map[string]*DB{}
	target := func(page string) *DB {
		if t, ok := targets[page]; ok {
			return t
		}
		var t *DB
		if recs, err := resolve(page); err == nil {
			t = Load(recs)
		}
		targets[page] = t
		return t
	}
	rows := make([][]Cell, 0, len(d.rows))
	for _, r := range d.rows {
		cells := []Cell{{Text: r.Title}}
		for _, p := range d.props {
			cells = append(cells, d.cell(p, r, target, names))
		}
		rows = append(rows, cells)
	}
	return head, rows
}

func numCell(f float64) Cell { return Cell{Text: strconv.FormatFloat(f, 'f', -1, 64), Num: &f} }

func (d *DB) cell(p Prop, r Row, target func(string) *DB, names func(int64) string) Cell {
	raw := r.Values[p.ID]
	switch p.Type {
	case "number":
		var f float64
		if json.Unmarshal(raw, &f) == nil {
			return numCell(f)
		}
	case "checkbox":
		if string(raw) == "1" {
			return Cell{Text: "Có"}
		}
		return Cell{Text: "Không"}
	case "select", "multi":
		var out []string
		for _, id := range ids(raw) {
			if o, ok := p.Option(id); ok {
				out = append(out, o.Name)
			}
		}
		return Cell{Text: strings.Join(out, ", ")}
	case "person":
		var uids []int64
		_ = json.Unmarshal(raw, &uids)
		var out []string
		for _, id := range uids {
			if names != nil {
				out = append(out, names(id))
			} else {
				out = append(out, strconv.FormatInt(id, 10))
			}
		}
		return Cell{Text: strings.Join(out, ", ")}
	case "relation":
		t := target(p.Target)
		if t == nil {
			return Cell{Text: NoAccess}
		}
		var out []string
		for _, row := range t.related(ids(raw)) {
			out = append(out, row.Title)
		}
		return Cell{Text: strings.Join(out, ", ")}
	case "rollup":
		return d.rollupCell(p, r, target)
	default:
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return Cell{Text: s}
		}
	}
	return Cell{}
}

func (d *DB) rollupCell(p Prop, r Row, target func(string) *DB) Cell {
	rel, ok := d.Prop(p.Rollup.Rel)
	if !ok || rel.Type != "relation" {
		return Cell{}
	}
	t := target(rel.Target)
	if t == nil {
		return Cell{Text: NoAccess}
	}
	rows := t.related(ids(r.Values[rel.ID]))
	var vals []float64
	for _, row := range rows {
		var f float64
		if json.Unmarshal(row.Values[p.Rollup.Prop], &f) == nil {
			vals = append(vals, f)
		}
	}
	if v, ok := rollup(p.Rollup.Fn, vals, len(rows)); ok {
		return numCell(v)
	}
	return Cell{}
}

func (d *DB) related(want []string) []Row {
	var out []Row
	for _, id := range want {
		if i := slices.IndexFunc(d.rows, func(r Row) bool { return r.ID == id }); i >= 0 {
			out = append(out, d.rows[i])
		}
	}
	return out
}

func rollup(fn string, vals []float64, n int) (float64, bool) {
	switch fn {
	case "count":
		return float64(n), true
	case "sum":
		s := 0.0
		for _, v := range vals {
			s += v
		}
		return s, true
	}
	if len(vals) == 0 {
		return 0, false
	}
	switch fn {
	case "avg":
		s := 0.0
		for _, v := range vals {
			s += v
		}
		return s / float64(len(vals)), true
	case "min":
		return slices.Min(vals), true
	case "max":
		return slices.Max(vals), true
	}
	return 0, false
}

func ids(raw json.RawMessage) []string {
	var out []string
	if json.Unmarshal(raw, &out) == nil {
		return out
	}
	if s := str(raw); s != "" {
		return []string{s}
	}
	return nil
}

func Text(recs []live.Record) string {
	d := Load(recs)
	var parts []string
	for _, r := range d.rows {
		parts = append(parts, r.Title)
		for _, p := range d.props {
			if p.Type == "text" || p.Type == "url" {
				parts = append(parts, str(r.Values[p.ID]))
			}
		}
		for _, b := range d.body[r.ID] {
			parts = append(parts, doc.PlainText(b.Runs))
		}
	}
	return live.JoinText(parts)
}

package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

const maxDBOps = 500

const dbReadDesc = "Read a database page (Notion-like): properties (id, name, type, choices, relation target, rollup), shared views," +
	" and rows with each property's value as display text (choices by name, people by name, relations as target row titles," +
	" rollups computed; \"Không có quyền\" where you cannot view the related database). body: true adds each row's page body as Markdown." +
	" Any member who can view the page may read."

const dbWriteDesc = "Change a database page (edit access needed). Ops run in order and atomically:" +
	" {add_prop:{name, type, options?: [names], target?: database page id (relation), rollup?: {relation: relation prop name|id, prop: target prop name|id, fn: count|sum|avg|min|max}}}," +
	" {update_prop:{id, name?, options?: [names] (replaces; same names keep their ids)}}, {delete_prop:id}," +
	" {add_row:{title, values?: {prop name|id: value}, body?: markdown}}, {update_row:{id, title?, values?, body?: markdown (replaces)}}, {delete_row:id}," +
	" {comment:{row, text}}, {add_view:{name, type: table|board|calendar|gallery|timeline, group?, date?, end?, deps?}}, {update_view:{id, name?, type?, group?, date?, end?, deps?}}" +
	" (view props by name or id; \"\" clears: timeline bars run from date to end, or show one day without end; deps is a relation to this same database whose rows must finish first, drawn as arrows)." +
	" Types: text, number, select, multi, date (YYYY-MM-DD), person (member emails), checkbox (true/false), url, relation" +
	" (target row ids or titles), rollup (computed, not writable). A value of \"\", [] or false clears it; an unknown choice name adds the choice." +
	" A relation target must be a database page you can view; target this page's own id for dependencies between its rows. At most 500 ops per call."

type DBReadIn struct {
	ID   string `json:"id" jsonschema:"page id"`
	Body bool   `json:"body,omitempty" jsonschema:"include each row's page body as Markdown"`
}

type DBRollupOut struct {
	Relation string `json:"relation" jsonschema:"relation property id"`
	Prop     string `json:"prop" jsonschema:"property id in the target database"`
	Fn       string `json:"fn"`
}

type DBPropOut struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	Options []string     `json:"options,omitempty"`
	Target  string       `json:"target,omitempty" jsonschema:"relation target page id"`
	Rollup  *DBRollupOut `json:"rollup,omitempty"`
}

type DBViewOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Group string `json:"group,omitempty"`
	Date  string `json:"date,omitempty"`
	End   string `json:"end,omitempty"`
	Deps  string `json:"deps,omitempty"`
}

type DBViewIn struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Group string `json:"group,omitempty"`
	Date  string `json:"date,omitempty"`
	End   string `json:"end,omitempty"`
	Deps  string `json:"deps,omitempty"`
}

type DBViewUpdate struct {
	ID    string  `json:"id"`
	Name  *string `json:"name,omitempty"`
	Type  *string `json:"type,omitempty"`
	Group *string `json:"group,omitempty"`
	Date  *string `json:"date,omitempty"`
	End   *string `json:"end,omitempty"`
	Deps  *string `json:"deps,omitempty"`
}

type DBRowOut struct {
	ID     string            `json:"id"`
	Title  string            `json:"title"`
	Values map[string]string `json:"values" jsonschema:"display text by property name"`
	Body   string            `json:"body,omitempty"`
}

type DBReadOut struct {
	Title         string       `json:"title"`
	Seq           int64        `json:"seq" jsonschema:"database version; pass as if_seq to db_write"`
	EditorsOnline []string     `json:"editors_online"`
	Props         []DBPropOut  `json:"props"`
	Views         []DBViewOut  `json:"views"`
	Rows          []DBRowOut   `json:"rows"`
	Members       []TaskMember `json:"members" jsonschema:"who can view the page and so can be chosen in person properties"`
}

type DBRollupIn struct {
	Relation string `json:"relation"`
	Prop     string `json:"prop"`
	Fn       string `json:"fn"`
}

type DBPropIn struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Options []string    `json:"options,omitempty"`
	Target  string      `json:"target,omitempty"`
	Rollup  *DBRollupIn `json:"rollup,omitempty"`
}

type DBPropUpdate struct {
	ID      string   `json:"id"`
	Name    *string  `json:"name,omitempty"`
	Options []string `json:"options,omitempty"`
}

type DBRowIn struct {
	Title  string         `json:"title"`
	Values map[string]any `json:"values,omitempty"`
	Body   string         `json:"body,omitempty"`
}

type DBRowUpdate struct {
	ID     string         `json:"id"`
	Title  *string        `json:"title,omitempty"`
	Values map[string]any `json:"values,omitempty"`
	Body   *string        `json:"body,omitempty"`
}

type DBComment struct {
	Row  string `json:"row"`
	Text string `json:"text"`
}

type DBOp struct {
	AddProp    *DBPropIn     `json:"add_prop,omitempty"`
	UpdateProp *DBPropUpdate `json:"update_prop,omitempty"`
	DeleteProp string        `json:"delete_prop,omitempty"`
	AddRow     *DBRowIn      `json:"add_row,omitempty"`
	UpdateRow  *DBRowUpdate  `json:"update_row,omitempty"`
	DeleteRow  string        `json:"delete_row,omitempty"`
	Comment    *DBComment    `json:"comment,omitempty"`
	AddView    *DBViewIn     `json:"add_view,omitempty"`
	UpdateView *DBViewUpdate `json:"update_view,omitempty"`
}

type DBWriteIn struct {
	ID    string `json:"id" jsonschema:"page id"`
	IfSeq *int64 `json:"if_seq,omitempty" jsonschema:"refuse when the database changed after this seq (from db_read)"`
	Ops   []DBOp `json:"ops"`
}

type DBWriteOut struct {
	Seq int64    `json:"seq"`
	IDs []string `json:"ids" jsonschema:"ids of the properties, rows and comments this call created, in op order"`
}

func (h *handler) addDBTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "db_read", Description: dbReadDesc}, h.dbRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "db_write", Description: dbWriteDesc}, h.dbWrite)
}

func (h *handler) dbRead(ctx context.Context, req *mcp.CallToolRequest, in DBReadIn) (*mcp.CallToolResult, DBReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DBReadOut{}, toolErr("db_read", err)
	}
	members, err := h.members(ctx, in.ID)
	if err != nil {
		return nil, DBReadOut{}, liveErr("db_read", livedb.Kind.Name, err)
	}
	names := func(uid int64) string {
		if i := slices.IndexFunc(members, func(m TaskMember) bool { return m.ID == uid }); i >= 0 {
			return members[i].Name
		}
		return "(không còn quyền xem)"
	}
	v, head, rows, err := livedb.ViewTable(ctx, h.boards, u.ID, in.ID, names)
	if err != nil {
		return nil, DBReadOut{}, liveErr("db_read", livedb.Kind.Name, err)
	}
	d := livedb.Load(v.Records)
	out := DBReadOut{Title: v.Page.Title, Seq: v.Seq, EditorsOnline: []string{}, Props: []DBPropOut{}, Views: []DBViewOut{}, Rows: []DBRowOut{}, Members: members}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	for _, p := range d.Props() {
		po := DBPropOut{ID: p.ID, Name: p.Name, Type: p.Type, Target: p.Target}
		for _, o := range p.Options {
			po.Options = append(po.Options, o.Name)
		}
		if p.Rollup != nil {
			po.Rollup = &DBRollupOut{Relation: p.Rollup.Rel, Prop: p.Rollup.Prop, Fn: p.Rollup.Fn}
		}
		out.Props = append(out.Props, po)
	}
	for _, vw := range d.Views() {
		out.Views = append(out.Views, DBViewOut{ID: vw.ID, Name: vw.Name, Type: vw.Type, Group: vw.Group, Date: vw.Date, End: vw.End, Deps: vw.Deps})
	}
	for i, r := range d.Rows() {
		ro := DBRowOut{ID: r.ID, Title: r.Title, Values: map[string]string{}}
		for j, name := range head[1:] {
			ro.Values[name] = rows[i][j+1].Text
		}
		if in.Body {
			ro.Body = doc.ToMarkdown(d.Body(r.ID))
		}
		out.Rows = append(out.Rows, ro)
	}
	return nil, out, nil
}

func (h *handler) dbWrite(ctx context.Context, req *mcp.CallToolRequest, in DBWriteIn) (*mcp.CallToolResult, DBWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DBWriteOut{}, toolErr("db_write", err)
	}
	if len(in.Ops) > maxDBOps {
		return nil, DBWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxDBOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, DBWriteOut{}, toolErr("db_write", err)
	}
	members, err := h.members(ctx, in.ID)
	if err != nil {
		return nil, DBWriteOut{}, liveErr("db_write", livedb.Kind.Name, err)
	}
	targets := map[string]*livedb.DB{}
	target := func(page string) (*livedb.DB, error) {
		if t, ok := targets[page]; ok {
			return t, nil
		}
		v, err := h.boards.View(ctx, u.ID, page, livedb.Kind.Name)
		if err != nil || v.Page.DeletedAt != nil {
			return nil, errors.New("không xem được cơ sở dữ liệu đích " + page)
		}
		targets[page] = livedb.Load(v.Records)
		return targets[page], nil
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, livedb.Kind.Name, livedb.MaxRecords, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the database"}
		}
		e := &dbEdit{d: livedb.Load(recs), ids: ids, members: members, page: in.ID, added: map[string]string{}}
		e.target = func(page string) (*livedb.DB, error) {
			if page == in.ID {
				return e.d, nil
			}
			return target(page)
		}
		e.views = e.d.Views()
		e.props = e.d.Props()
		for _, r := range e.d.Rows() {
			e.rows = append(e.rows, r.ID)
			e.lastRow = r.At
		}
		for i, o := range in.Ops {
			if err := e.one(o); err != nil {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
			}
		}
		made = e.made
		return e.ops, e.err
	})
	if err != nil {
		return nil, DBWriteOut{}, liveErr("db_write", livedb.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, DBWriteOut{Seq: seq, IDs: made}, nil
}

type dbEdit struct {
	d       *livedb.DB
	props   []livedb.Prop
	rows    []string
	lastRow string
	members []TaskMember
	ids     func() string
	target  func(page string) (*livedb.DB, error)
	page    string
	added   map[string]string
	views   []livedb.View
	ops     []live.Op
	made    []string
	err     error
}

func (e *dbEdit) set(coll, id string, v any) {
	data, err := doc.Marshal(v)
	if err != nil {
		e.err = err
	}
	e.ops = append(e.ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
}

func (e *dbEdit) one(o DBOp) error {
	switch {
	case o.AddProp != nil:
		return e.addProp(*o.AddProp)
	case o.UpdateProp != nil:
		return e.updateProp(*o.UpdateProp)
	case o.DeleteProp != "":
		i, err := e.prop(o.DeleteProp)
		if err != nil {
			return err
		}
		e.ops = append(e.ops, live.Op{Op: "delete", Coll: "props", ID: e.props[i].ID})
		e.props = slices.Delete(e.props, i, i+1)
		return nil
	case o.AddRow != nil:
		return e.addRow(*o.AddRow)
	case o.UpdateRow != nil:
		return e.updateRow(*o.UpdateRow)
	case o.DeleteRow != "":
		if !slices.Contains(e.rows, o.DeleteRow) {
			return fmt.Errorf("không có dòng %q", o.DeleteRow)
		}
		e.ops = append(e.ops, live.Op{Op: "delete", Coll: "rows", ID: o.DeleteRow})
		e.clearBody(o.DeleteRow)
		e.rows = slices.DeleteFunc(e.rows, func(id string) bool { return id == o.DeleteRow })
		return nil
	case o.AddView != nil:
		return e.addView(*o.AddView)
	case o.UpdateView != nil:
		return e.updateView(*o.UpdateView)
	case o.Comment != nil:
		if !slices.Contains(e.rows, o.Comment.Row) {
			return fmt.Errorf("không có dòng %q", o.Comment.Row)
		}
		id := e.ids()
		e.set("comments", id, map[string]string{"row": o.Comment.Row, "text": o.Comment.Text})
		e.made = append(e.made, id)
		return nil
	}
	return errors.New("thao tác trống")
}

func (e *dbEdit) prop(ref string) (int, error) {
	if i := slices.IndexFunc(e.props, func(p livedb.Prop) bool { return p.ID == ref }); i >= 0 {
		return i, nil
	}
	if i := slices.IndexFunc(e.props, func(p livedb.Prop) bool { return strings.EqualFold(p.Name, ref) }); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("không có thuộc tính %q", ref)
}

func (e *dbEdit) addProp(in DBPropIn) error {
	last := ""
	if len(e.props) > 0 {
		last = e.props[len(e.props)-1].At
	}
	at, err := sheet.KeyBetween(last, "")
	if err != nil {
		return err
	}
	p := livedb.Prop{ID: e.ids(), At: at, Name: strings.TrimSpace(in.Name), Type: in.Type}
	if p.Type == "select" || p.Type == "multi" {
		for _, n := range in.Options {
			p.Options = choose(p.Options, n)
		}
	}
	switch p.Type {
	case "relation":
		if _, err := e.target(in.Target); err != nil {
			return err
		}
		p.Target = in.Target
	case "rollup":
		if in.Rollup == nil {
			return errors.New("thuộc tính tổng hợp cần rollup")
		}
		r, err := e.rollup(*in.Rollup)
		if err != nil {
			return err
		}
		p.Rollup = &r
	}
	e.props = append(e.props, p)
	e.set("props", p.ID, p)
	e.made = append(e.made, p.ID)
	return nil
}

func (e *dbEdit) rollup(in DBRollupIn) (livedb.Rollup, error) {
	i, err := e.prop(in.Relation)
	if err != nil || e.props[i].Type != "relation" {
		return livedb.Rollup{}, fmt.Errorf("không có thuộc tính quan hệ %q", in.Relation)
	}
	t, err := e.target(e.props[i].Target)
	if err != nil {
		return livedb.Rollup{}, err
	}
	tp := slices.IndexFunc(t.Props(), func(p livedb.Prop) bool { return p.ID == in.Prop || strings.EqualFold(p.Name, in.Prop) })
	if tp < 0 {
		return livedb.Rollup{}, fmt.Errorf("cơ sở dữ liệu đích không có thuộc tính %q", in.Prop)
	}
	return livedb.Rollup{Rel: e.props[i].ID, Prop: t.Props()[tp].ID, Fn: in.Fn}, nil
}

func choose(opts []livedb.Option, name string, taken ...livedb.Option) []livedb.Option {
	name = strings.TrimSpace(name)
	if name == "" || slices.ContainsFunc(opts, func(o livedb.Option) bool { return strings.EqualFold(o.Name, name) }) {
		return opts
	}
	used := func(id string) bool {
		return slices.ContainsFunc(append(slices.Clone(opts), taken...), func(o livedb.Option) bool { return o.ID == id })
	}
	id := "o" + strconv.Itoa(len(opts)+1)
	for used(id) {
		id += "x"
	}
	return append(opts, livedb.Option{ID: id, Name: name, Color: livedb.Colors[(len(opts)+1)%len(livedb.Colors)]})
}

func (e *dbEdit) updateProp(in DBPropUpdate) error {
	i, err := e.prop(in.ID)
	if err != nil {
		return err
	}
	p := e.props[i]
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Options != nil {
		var opts []livedb.Option
		for _, n := range in.Options {
			j := slices.IndexFunc(p.Options, func(o livedb.Option) bool { return strings.EqualFold(o.Name, strings.TrimSpace(n)) })
			if j >= 0 && !slices.Contains(opts, p.Options[j]) {
				opts = append(opts, p.Options[j])
			} else if j < 0 {
				opts = choose(opts, n, p.Options...)
			}
		}
		p.Options = opts
	}
	e.props[i] = p
	e.set("props", p.ID, p)
	return nil
}

func (e *dbEdit) addRow(in DBRowIn) error {
	at, err := sheet.KeyBetween(e.lastRow, "")
	if err != nil {
		return err
	}
	e.lastRow = at
	id := e.ids()
	row := map[string]any{"at": at, livedb.TitleProp: in.Title}
	if err := e.values(row, in.Values, false); err != nil {
		return err
	}
	e.set("rows", id, row)
	e.added[id] = in.Title
	e.rows = append(e.rows, id)
	e.made = append(e.made, id)
	e.addBody(id, in.Body)
	return nil
}

func (e *dbEdit) updateRow(in DBRowUpdate) error {
	if !slices.Contains(e.rows, in.ID) {
		return fmt.Errorf("không có dòng %q", in.ID)
	}
	fields := map[string]any{}
	if in.Title != nil {
		fields[livedb.TitleProp] = *in.Title
	}
	if err := e.values(fields, in.Values, true); err != nil {
		return err
	}
	patch := map[string]json.RawMessage{}
	for k, v := range fields {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		patch[k] = b
	}
	if len(patch) > 0 {
		e.ops = append(e.ops, live.Op{Op: "patch", Coll: "rows", ID: in.ID, Fields: patch})
	}
	if in.Body != nil {
		e.clearBody(in.ID)
		e.addBody(in.ID, *in.Body)
	}
	return nil
}

func (e *dbEdit) clearBody(row string) {
	for _, b := range e.d.Body(row) {
		e.ops = append(e.ops, live.Op{Op: "delete", Coll: "body", ID: b.ID})
	}
}

func (e *dbEdit) addBody(row, md string) {
	blocks := doc.FromMarkdown(md)
	keys, err := sheet.NKeysBetween("", "", len(blocks))
	if err != nil {
		e.err = err
		return
	}
	for i, b := range blocks {
		b.At = keys[i]
		data, err := doc.Marshal(b)
		if err != nil {
			e.err = err
			return
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		m["row"] = row
		e.set("body", e.ids(), m)
	}
}

func (e *dbEdit) values(out map[string]any, in map[string]any, clear bool) error {
	for ref, given := range in {
		raw, err := json.Marshal(given)
		if err != nil {
			return err
		}
		i, err := e.prop(ref)
		if err != nil {
			return err
		}
		v, err := e.value(&e.props[i], raw)
		if err != nil {
			return fmt.Errorf("%s: %w", e.props[i].Name, err)
		}
		if v != nil || clear {
			out[e.props[i].ID] = v
		}
	}
	return nil
}

func emptyValue(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == `""` || s == "[]" || s == "false" || s == "null"
}

func (e *dbEdit) value(p *livedb.Prop, raw json.RawMessage) (any, error) {
	if emptyValue(raw) {
		return nil, nil
	}
	var s string
	isStr := json.Unmarshal(raw, &s) == nil
	var list []string
	if json.Unmarshal(raw, &list) != nil && isStr {
		list = strings.Split(s, ",")
	}
	switch p.Type {
	case "text", "url":
		if !isStr {
			return nil, errors.New("cần chữ")
		}
		return s, nil
	case "date":
		if _, err := time.Parse(livedb.DateLayout, s); err != nil {
			return nil, errors.New("ngày có dạng YYYY-MM-DD")
		}
		return s, nil
	case "number":
		var f float64
		if json.Unmarshal(raw, &f) == nil {
			return f, nil
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); isStr && err == nil {
			return f, nil
		}
		return nil, errors.New("cần số")
	case "checkbox":
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, errors.New("cần true hoặc false")
		}
		return 1, nil
	case "select", "multi":
		var ids []string
		for _, n := range list {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			p.Options = choose(p.Options, n)
			ids = append(ids, p.Options[slices.IndexFunc(p.Options, func(o livedb.Option) bool { return strings.EqualFold(o.Name, n) })].ID)
		}
		e.set("props", p.ID, *p)
		if len(ids) == 0 {
			return nil, nil
		}
		if p.Type == "select" {
			return ids[0], nil
		}
		return slices.Compact(ids), nil
	case "person":
		var out []int64
		for _, email := range list {
			i := slices.IndexFunc(e.members, func(m TaskMember) bool { return strings.EqualFold(m.Email, strings.TrimSpace(email)) })
			if i < 0 {
				return nil, fmt.Errorf("%s không xem được trang", email)
			}
			out = append(out, e.members[i].ID)
		}
		return out, nil
	case "relation":
		return e.relation(p, list)
	}
	return nil, errors.New("thuộc tính này được tính tự động")
}

func (e *dbEdit) relation(p *livedb.Prop, refs []string) (any, error) {
	t, err := e.target(p.Target)
	if err != nil {
		return nil, err
	}
	rows := t.Rows()
	if p.Target == e.page {
		for _, id := range e.rows {
			if title, ok := e.added[id]; ok {
				rows = append(rows, livedb.Row{ID: id, Title: title})
			}
		}
	}
	var out []string
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		i := slices.IndexFunc(rows, func(r livedb.Row) bool { return r.ID == ref })
		if i < 0 {
			i = slices.IndexFunc(rows, func(r livedb.Row) bool { return strings.EqualFold(r.Title, ref) })
		}
		if i < 0 {
			return nil, fmt.Errorf("cơ sở dữ liệu đích không có dòng %q", ref)
		}
		if !slices.Contains(out, rows[i].ID) {
			out = append(out, rows[i].ID)
		}
	}
	return out, nil
}

func (e *dbEdit) viewProp(ref string, types ...string) (string, error) {
	if ref == "" {
		return "", nil
	}
	i, err := e.prop(ref)
	if err != nil {
		return "", err
	}
	p := e.props[i]
	if !slices.Contains(types, p.Type) || p.Type == "relation" && p.Target != e.page {
		return "", fmt.Errorf("thuộc tính %q không dùng được ở đây", p.Name)
	}
	return p.ID, nil
}

func (e *dbEdit) fillView(v *livedb.View, group, date, end, deps *string) error {
	var err error
	for _, f := range []struct {
		in    *string
		out   *string
		types []string
	}{{group, &v.Group, []string{"select"}}, {date, &v.Date, []string{"date"}}, {end, &v.End, []string{"date"}}, {deps, &v.Deps, []string{"relation"}}} {
		if f.in == nil {
			continue
		}
		if *f.out, err = e.viewProp(strings.TrimSpace(*f.in), f.types...); err != nil {
			return err
		}
	}
	return nil
}

func (e *dbEdit) addView(in DBViewIn) error {
	last := ""
	if len(e.views) > 0 {
		last = e.views[len(e.views)-1].At
	}
	at, err := sheet.KeyBetween(last, "")
	if err != nil {
		return err
	}
	v := livedb.View{ID: e.ids(), At: at, Name: strings.TrimSpace(in.Name), Type: in.Type}
	if err := e.fillView(&v, &in.Group, &in.Date, &in.End, &in.Deps); err != nil {
		return err
	}
	e.views = append(e.views, v)
	e.set("views", v.ID, v)
	e.made = append(e.made, v.ID)
	return nil
}

func (e *dbEdit) updateView(in DBViewUpdate) error {
	i := slices.IndexFunc(e.views, func(v livedb.View) bool { return v.ID == in.ID })
	if i < 0 {
		return fmt.Errorf("không có chế độ xem %q", in.ID)
	}
	v := e.views[i]
	v.Name, v.Type = derefOr(in.Name, v.Name), derefOr(in.Type, v.Type)
	if err := e.fillView(&v, in.Group, in.Date, in.End, in.Deps); err != nil {
		return err
	}
	e.views[i] = v
	e.set("views", v.ID, v)
	return nil
}

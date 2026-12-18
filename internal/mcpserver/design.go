package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/design"
)

// maxDesignOps caps the caller's ops per design_write; one op may expand to several record ops.
const maxDesignOps = 50

const (
	designReadDesc = "Read a design page's live canvas: artboards in order (size, position, prototype start, an outline of headings," +
		" buttons and links, HTML size), comment threads (open first) with replies, who is editing, and seq." +
		" Pass artboard (id or exact name) to also get its full html and html_seq, which an html update needs." +
		" Also lists the page's components (masters: id, name, html, css). Any member who can view the page may read."
	designWriteDesc = "Change a design page's live canvas (edit access needed); people watching see it at once under your name." +
		" Ops, at most 50, applied in order and atomically, each with exactly one action:" +
		" {add:{name, kind?, w?, h?, x?, y?, html}} (placed 80 px right of the rightmost artboard when x/y are omitted; size from kind)," +
		" {update:{artboard, name?, kind?, w?, h?, x?, y?, html?, html_seq?, start?}}, {delete:artboard} (soft, people can undo)," +
		" {comment:{artboard, x, y, text}} (x, y = pin as fractions 0-1 of the artboard), {reply:{thread, text}}, {resolve:thread}, {reopen:thread}," +
		" {order:[artboards]} (canvas and presentation order), {component:{id?, name?, html?, css?}} (no id creates a master and needs name and html;" +
		" with id it changes the given fields), {delete_component:id}. Artboards are named by id or exact name." +
		" Components: a master is an HTML fragment plus CSS stored once on the page; an artboard shows an instance with" +
		" <div data-component=\"ID\" data-overrides='{\"slot\":\"text\"}'></div>, rendered from the master with its CSS, so changing the master" +
		" changes every instance. Text elements in the master marked data-slot=\"name\" take the instance's override text for that name." +
		" An update that changes html must carry html_seq from design_read with that artboard; if a person edited it since, the call is refused:" +
		" read again, merge their change, and retry, never overwrite it." +
		" Each artboard is one complete HTML document with inline CSS and scripts, no required external fonts, small data-URL images," +
		" and plain text in text elements so people can edit it on the canvas. Prototype links: <a href=\"#artboard:Name\"> or data-goto=\"Name\";" +
		" start:1 marks the prototype start. Decks: kind \"slide\" artboards (1920x1080), presented in order." +
		" To apply feedback: read the open threads, change the artboards, then reply to each thread and resolve it."
)

type DesignReadIn struct {
	ID       string `json:"id" jsonschema:"page id of a design page"`
	Artboard string `json:"artboard,omitempty" jsonschema:"artboard id or exact name; also returns its full html and html_seq"`
}

type DesignArtboardOut struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind" jsonschema:"web, mobile, slide, doc or other"`
	W         float64  `json:"w"`
	H         float64  `json:"h"`
	X         float64  `json:"x"`
	Y         float64  `json:"y"`
	Start     bool     `json:"start" jsonschema:"true for the prototype start artboard"`
	HTMLBytes int      `json:"html_bytes"`
	Outline   []string `json:"outline" jsonschema:"headings, buttons and links of the artboard, for orientation"`
}

type DesignReplyOut struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	By   string `json:"by"`
	At   string `json:"at" jsonschema:"RFC 3339 time"`
}

type DesignThreadOut struct {
	ID       string           `json:"id"`
	Artboard string           `json:"artboard" jsonschema:"artboard id"`
	X        float64          `json:"x" jsonschema:"pin position as a fraction 0-1 of the artboard width"`
	Y        float64          `json:"y" jsonschema:"pin position as a fraction 0-1 of the artboard height"`
	Text     string           `json:"text"`
	By       string           `json:"by"`
	At       string           `json:"at" jsonschema:"RFC 3339 time"`
	Resolved bool             `json:"resolved"`
	Replies  []DesignReplyOut `json:"replies"`
}

type DesignReadOut struct {
	Title         string               `json:"title"`
	Seq           int64                `json:"seq" jsonschema:"design version; pass as if_seq to design_write to refuse writing over newer changes"`
	EditorsOnline []string             `json:"editors_online" jsonschema:"names of editors with the design open"`
	Artboards     []DesignArtboardOut  `json:"artboards" jsonschema:"artboards in canvas and presentation order"`
	Threads       []DesignThreadOut    `json:"threads" jsonschema:"comment threads, open first"`
	Components    []DesignComponentOut `json:"components" jsonschema:"component masters by id"`
	HTML          string               `json:"html,omitempty" jsonschema:"the requested artboard's full HTML"`
	HTMLSeq       int64                `json:"html_seq,omitempty" jsonschema:"pass as html_seq when updating that artboard's html"`
}

type DesignComponentOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	HTML string `json:"html" jsonschema:"the master's HTML fragment"`
	CSS  string `json:"css" jsonschema:"CSS rendered with every instance"`
}

type DesignComponentIn struct {
	ID   string  `json:"id,omitempty" jsonschema:"component id to change; omit to create a master"`
	Name *string `json:"name,omitempty"`
	HTML *string `json:"html,omitempty" jsonschema:"HTML fragment; mark text elements with data-slot=\"name\" to allow overrides"`
	CSS  *string `json:"css,omitempty"`
}

type DesignAdd struct {
	Name string   `json:"name"`
	Kind string   `json:"kind,omitempty" jsonschema:"web (default, 1440x900), mobile (390x844), slide (1920x1080), doc (1200 wide) or other"`
	W    *float64 `json:"w,omitempty" jsonschema:"width in CSS px; default from kind"`
	H    *float64 `json:"h,omitempty" jsonschema:"height in CSS px; default from kind"`
	X    *float64 `json:"x,omitempty" jsonschema:"canvas position; default 80 px right of the rightmost artboard"`
	Y    *float64 `json:"y,omitempty" jsonschema:"canvas position; default the rightmost artboard's y"`
	HTML string   `json:"html" jsonschema:"one complete HTML document"`
}

type DesignUpdate struct {
	Artboard string   `json:"artboard" jsonschema:"artboard id or exact name"`
	Name     *string  `json:"name,omitempty"`
	Kind     *string  `json:"kind,omitempty"`
	W        *float64 `json:"w,omitempty"`
	H        *float64 `json:"h,omitempty"`
	X        *float64 `json:"x,omitempty"`
	Y        *float64 `json:"y,omitempty"`
	HTML     *string  `json:"html,omitempty" jsonschema:"the new complete HTML document; needs html_seq"`
	HTMLSeq  *int64   `json:"html_seq,omitempty" jsonschema:"html_seq from design_read with this artboard"`
	Start    *int     `json:"start,omitempty" jsonschema:"1 makes it the prototype start (clearing the others), 0 clears it"`
}

type DesignReplyIn struct {
	Thread string `json:"thread" jsonschema:"thread id"`
	Text   string `json:"text"`
}

type DesignCommentIn struct {
	Artboard string  `json:"artboard" jsonschema:"artboard id or exact name"`
	X        float64 `json:"x" jsonschema:"pin as a fraction 0-1 of the artboard width"`
	Y        float64 `json:"y" jsonschema:"pin as a fraction 0-1 of the artboard height"`
	Text     string  `json:"text"`
}

// DesignOp is one design_write op; exactly one field is set.
type DesignOp struct {
	Add             *DesignAdd         `json:"add,omitempty"`
	Update          *DesignUpdate      `json:"update,omitempty"`
	Delete          string             `json:"delete,omitempty" jsonschema:"artboard id or exact name; soft delete, people can undo"`
	Reply           *DesignReplyIn     `json:"reply,omitempty"`
	Resolve         string             `json:"resolve,omitempty" jsonschema:"thread id to close"`
	Reopen          string             `json:"reopen,omitempty" jsonschema:"thread id to reopen"`
	Comment         *DesignCommentIn   `json:"comment,omitempty" jsonschema:"a new comment thread pinned on an artboard"`
	Order           []string           `json:"order,omitempty" jsonschema:"artboard ids or names in the new order; unlisted ones keep their order after them"`
	Component       *DesignComponentIn `json:"component,omitempty" jsonschema:"create (no id) or change a component master"`
	DeleteComponent string             `json:"delete_component,omitempty" jsonschema:"component id to delete; its instances render their own content"`
}

type DesignWriteIn struct {
	ID    string     `json:"id" jsonschema:"page id of a design page"`
	Ops   []DesignOp `json:"ops" jsonschema:"up to 50 ops, applied in order and atomically"`
	IfSeq *int64     `json:"if_seq,omitempty" jsonschema:"refuse when the design changed after this seq (from design_read)"`
}

type DesignWriteOut struct {
	Seq int64    `json:"seq" jsonschema:"design version after the write"`
	IDs []string `json:"ids" jsonschema:"ids of the artboards, comments and components this call created, in op order"`
}

func (h *handler) designRead(ctx context.Context, req *mcp.CallToolRequest, in DesignReadIn) (*mcp.CallToolResult, DesignReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DesignReadOut{}, toolErr("design_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, design.Kind.Name)
	if err != nil {
		return nil, DesignReadOut{}, liveErr("design_read", design.Kind.Name, err)
	}
	d := design.Load(v.Records)
	boards := d.Artboards()
	out := DesignReadOut{Title: cmp.Or(d.Title(), v.Page.Title), Seq: v.Seq, EditorsOnline: make([]string, 0, len(v.Online)),
		Artboards: make([]DesignArtboardOut, 0, len(boards)), Threads: []DesignThreadOut{}, Components: []DesignComponentOut{}}
	for _, c := range d.Components() {
		out.Components = append(out.Components, DesignComponentOut(c))
	}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	started := false
	for _, a := range boards {
		html, _ := d.HTML(a.ID)
		// The first start in order wins when several are marked.
		out.Artboards = append(out.Artboards, DesignArtboardOut{ID: a.ID, Name: a.Name, Kind: a.Kind, W: a.W, H: a.H, X: a.X, Y: a.Y,
			Start: a.Start && !started, HTMLBytes: len(html), Outline: design.Outline(html)})
		started = started || a.Start
	}
	// Resolved threads are listed too, after the open ones, so they can be reopened.
	for _, c := range d.Threads(false) {
		th := DesignThreadOut{ID: c.ID, Artboard: c.Board, X: c.X, Y: c.Y, Text: c.Text, By: c.By, At: unixTime(c.At),
			Resolved: c.Resolved, Replies: make([]DesignReplyOut, 0, len(c.Replies))}
		for _, r := range c.Replies {
			th.Replies = append(th.Replies, DesignReplyOut{ID: r.ID, Text: r.Text, By: r.By, At: unixTime(r.At)})
		}
		out.Threads = append(out.Threads, th)
	}
	if in.Artboard != "" {
		i, err := findArtboard(boards, in.Artboard)
		if err != nil {
			return nil, DesignReadOut{}, err
		}
		out.HTML, out.HTMLSeq = d.HTML(boards[i].ID)
	}
	return nil, out, nil
}

func unixTime(s int64) string { return time.Unix(s, 0).UTC().Format(time.RFC3339) }

func (h *handler) designWrite(ctx context.Context, req *mcp.CallToolRequest, in DesignWriteIn) (*mcp.CallToolResult, DesignWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DesignWriteOut{}, toolErr("design_write", err)
	}
	if len(in.Ops) > maxDesignOps {
		return nil, DesignWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxDesignOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, DesignWriteOut{}, toolErr("design_write", err)
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, design.Kind.Name, design.MaxRecords, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the design"}
		}
		e := newDesignEdit(design.Load(recs), ids)
		if err := e.apply(in.Ops); err != nil {
			return nil, &live.RefusedError{Reason: err.Error()}
		}
		made = e.made // fn may rerun; keep the last run's ids
		return e.ops, nil
	})
	if err != nil {
		return nil, DesignWriteOut{}, liveErr("design_write", design.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, DesignWriteOut{Seq: seq, IDs: made}, nil
}

// findArtboard resolves a reference by id first, then by exact name.
func findArtboard(boards []design.Artboard, ref string) (int, error) {
	if i := slices.IndexFunc(boards, func(a design.Artboard) bool { return a.ID == ref }); i >= 0 {
		return i, nil
	}
	var hits []int
	var ids []string
	for i, a := range boards {
		if a.Name == ref {
			hits, ids = append(hits, i), append(ids, a.ID)
		}
	}
	switch len(hits) {
	case 0:
		return 0, fmt.Errorf("không tìm thấy artboard %q", ref)
	case 1:
		return hits[0], nil
	}
	return 0, fmt.Errorf("có %d artboard tên %q (%s) — hãy dùng mã", len(hits), ref, strings.Join(ids, ", "))
}

// designEdit turns design_write ops into record ops against a working copy, so later ops see earlier ones.
type designEdit struct {
	d            *design.Design
	boards       []design.Artboard // live artboards in order
	order        []string          // meta.order, gone ids kept so a restore keeps its place
	orderTouched bool
	threads      map[string]design.Comment
	comps        map[string]bool
	ids          func() string
	ops          []live.Op
	made         []string
}

func newDesignEdit(d *design.Design, ids func() string) *designEdit {
	e := &designEdit{d: d, boards: d.Artboards(), order: d.Order(), threads: map[string]design.Comment{}, comps: map[string]bool{}, ids: ids}
	for _, c := range d.Components() {
		e.comps[c.ID] = true
	}
	for _, a := range e.boards {
		if !slices.Contains(e.order, a.ID) {
			e.order = append(e.order, a.ID)
		}
	}
	for _, c := range d.Threads(false) {
		e.threads[c.ID] = c
	}
	return e
}

func (e *designEdit) apply(ops []DesignOp) error {
	for i, o := range ops {
		if err := e.one(o); err != nil {
			return fmt.Errorf("op %d: %w", i+1, err)
		}
	}
	if e.orderTouched && !slices.Equal(e.order, e.d.Order()) {
		e.patch("meta", "design", map[string]any{"order": e.order})
	}
	return nil
}

func (e *designEdit) one(o DesignOp) error {
	set := 0
	for _, b := range []bool{o.Add != nil, o.Update != nil, o.Delete != "", o.Reply != nil, o.Resolve != "", o.Reopen != "", o.Comment != nil, len(o.Order) > 0, o.Component != nil, o.DeleteComponent != ""} {
		if b {
			set++
		}
	}
	if set != 1 {
		return errors.New("mỗi op cần đúng một hành động: add, update, delete, comment, reply, resolve, reopen, order, component hoặc delete_component")
	}
	switch {
	case o.Add != nil:
		return e.add(o.Add)
	case o.Update != nil:
		return e.update(o.Update)
	case o.Delete != "":
		i, err := findArtboard(e.boards, o.Delete)
		if err != nil {
			return err
		}
		e.patch("artboards", e.boards[i].ID, map[string]any{"gone": 1})
		e.boards = slices.Delete(e.boards, i, i+1)
	case o.Comment != nil:
		i, err := findArtboard(e.boards, o.Comment.Artboard)
		if err != nil {
			return err
		}
		id := e.ids()
		e.set("comments", id, map[string]any{"board": e.boards[i].ID, "x": o.Comment.X, "y": o.Comment.Y, "text": o.Comment.Text})
		e.made = append(e.made, id)
	case o.Reply != nil:
		th, err := e.thread(o.Reply.Thread)
		if err != nil {
			return err
		}
		id := e.ids()
		e.set("comments", id, map[string]any{"board": th.Board, "parent": th.ID, "text": o.Reply.Text})
		e.made = append(e.made, id)
	case o.Resolve != "":
		th, err := e.thread(o.Resolve)
		if err != nil {
			return err
		}
		e.patch("comments", th.ID, map[string]any{"resolved": 1})
	case o.Reopen != "":
		th, err := e.thread(o.Reopen)
		if err != nil {
			return err
		}
		e.patch("comments", th.ID, map[string]any{"resolved": nil})
	case o.Component != nil:
		return e.component(o.Component)
	case o.DeleteComponent != "":
		if !e.comps[o.DeleteComponent] {
			return fmt.Errorf("không tìm thấy component %q", o.DeleteComponent)
		}
		delete(e.comps, o.DeleteComponent)
		e.ops = append(e.ops, live.Op{Op: "delete", Coll: "components", ID: o.DeleteComponent})
	default:
		return e.reorder(o.Order)
	}
	return nil
}

func (e *designEdit) component(c *DesignComponentIn) error {
	f := map[string]any{}
	for k, v := range map[string]*string{"name": c.Name, "html": c.HTML, "css": c.CSS} {
		if v != nil {
			f[k] = *v
		}
	}
	if c.ID != "" {
		if !e.comps[c.ID] {
			return fmt.Errorf("không tìm thấy component %q", c.ID)
		}
		if len(f) > 0 {
			e.patch("components", c.ID, f)
		}
		return nil
	}
	if c.Name == nil || c.HTML == nil {
		return errors.New("tạo component cần name và html")
	}
	id := e.ids()
	e.set("components", id, f)
	e.comps[id] = true
	e.made = append(e.made, id)
	return nil
}

func (e *designEdit) thread(id string) (design.Comment, error) {
	th, ok := e.threads[id]
	if !ok {
		return th, fmt.Errorf("không tìm thấy chuỗi bình luận %q (dùng mã bình luận đầu chuỗi)", id)
	}
	return th, nil
}

func (e *designEdit) add(a *DesignAdd) error {
	kind := cmp.Or(a.Kind, "web")
	size, ok := design.Sizes[kind]
	if !ok {
		return errors.New("kind chỉ nhận web, mobile, slide, doc, other")
	}
	x, y := 0.0, 0.0
	for i, b := range e.boards {
		if i == 0 || b.X+b.W+design.Gap > x {
			x, y = b.X+b.W+design.Gap, b.Y
		}
	}
	ab := design.Artboard{ID: e.ids(), Name: a.Name, Kind: kind, X: orNum(a.X, x), Y: orNum(a.Y, y), W: orNum(a.W, size[0]), H: orNum(a.H, size[1])}
	e.set("artboards", ab.ID, map[string]any{"name": ab.Name, "kind": ab.Kind, "x": ab.X, "y": ab.Y, "w": ab.W, "h": ab.H})
	e.set("html", ab.ID, map[string]any{"html": a.HTML})
	e.boards = append(e.boards, ab)
	e.order = append(e.order, ab.ID)
	e.orderTouched = true
	e.made = append(e.made, ab.ID)
	return nil
}

func (e *designEdit) update(u *DesignUpdate) error {
	i, err := findArtboard(e.boards, u.Artboard)
	if err != nil {
		return err
	}
	ab := &e.boards[i]
	f := map[string]any{}
	for k, v := range map[string]*float64{"x": u.X, "y": u.Y, "w": u.W, "h": u.H} {
		if v != nil {
			f[k] = *v
		}
	}
	if u.Name != nil {
		f["name"], ab.Name = *u.Name, *u.Name
	}
	if u.Kind != nil {
		f["kind"] = *u.Kind
	}
	if u.Start != nil {
		switch *u.Start {
		case 1:
			for j := range e.boards {
				if j != i && e.boards[j].Start {
					e.patch("artboards", e.boards[j].ID, map[string]any{"start": nil})
					e.boards[j].Start = false
				}
			}
			f["start"] = 1
		case 0:
			f["start"] = nil
		default:
			return errors.New("start chỉ nhận 1 hoặc 0")
		}
		ab.Start = *u.Start == 1
	}
	if len(f) > 0 {
		e.patch("artboards", ab.ID, f)
	}
	ab.X, ab.Y, ab.W = orNum(u.X, ab.X), orNum(u.Y, ab.Y), orNum(u.W, ab.W)
	if u.HTML == nil {
		return nil
	}
	if u.HTMLSeq == nil {
		return errors.New("đổi html cần html_seq từ design_read với artboard này")
	}
	if _, cur := e.d.HTML(ab.ID); cur != *u.HTMLSeq {
		return errors.New("Artboard đã được sửa sau lần đọc — đọc lại rồi ghép thay đổi")
	}
	e.set("html", ab.ID, map[string]any{"html": *u.HTML})
	e.ops[len(e.ops)-1].IfSeq = u.HTMLSeq
	return nil
}

func (e *designEdit) reorder(refs []string) error {
	var listed []string
	for _, ref := range refs {
		i, err := findArtboard(e.boards, ref)
		if err != nil {
			return err
		}
		if slices.Contains(listed, e.boards[i].ID) {
			return fmt.Errorf("artboard %q có hai lần trong order", ref)
		}
		listed = append(listed, e.boards[i].ID)
	}
	rest := slices.DeleteFunc(slices.Clone(e.order), func(id string) bool { return slices.Contains(listed, id) })
	e.order = append(listed, rest...)
	slices.SortStableFunc(e.boards, func(a, b design.Artboard) int {
		return slices.Index(e.order, a.ID) - slices.Index(e.order, b.ID)
	})
	e.orderTouched = true
	return nil
}

// Values come from decoded JSON, so they always encode.
func (e *designEdit) set(coll, id string, v map[string]any) {
	b, _ := design.Marshal(v)
	e.ops = append(e.ops, live.Op{Op: "set", Coll: coll, ID: id, Data: b})
}

// patch removes fields whose value is nil.
func (e *designEdit) patch(coll, id string, v map[string]any) {
	f := make(map[string]json.RawMessage, len(v))
	for k, x := range v {
		f[k], _ = design.Marshal(x)
	}
	e.ops = append(e.ops, live.Op{Op: "patch", Coll: coll, ID: id, Fields: f})
}

func orNum(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

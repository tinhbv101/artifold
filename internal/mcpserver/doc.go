package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

const maxDocOps = 200

const docReadDesc = "Read a document page's live blocks in order (id, type, text as inline Markdown), the whole document as Markdown," +
	" comment threads per block, pending suggestions (track changes; block text and Markdown show only accepted text), and who is editing now. Images appear in the Markdown as ![alt](image:<block id>); keep that form to keep the image." +
	" A block shared from another document comes back as a link (page, source_block), never as its text: read the source page with doc_read." +
	" Any member who can view the page may read."

const docWriteDesc = "Change a document page's live blocks (edit access needed); people watching see it at once under your name. Ops run in order and atomically:" +
	" {insert:{type, text?, level?, fold?, tone?, lang?, checked?, rows?, src?, alt?, after?: block id | first?: true}} (default: at the end)," +
	" {update:{id, type?, text?, level?, fold?, tone?, lang?, checked?, rows?, alt?}}, {delete:id}, {move:{id, after?|first?}}," +
	" {markdown:{text, mode: replace|append}} (replace swaps every block, comments stay), {comment:{block, text}}, {reply:{thread, text}}, {resolve:thread}," +
	" {accept:suggestion id | \"all\"}, {reject:suggestion id | \"all\"} (an update with text drops that block's pending suggestions)." +
	" Types: heading (level 1-3), paragraph, bullet, number, check, quote, code (text kept as typed), table (rows of cell texts, first row is the header), image (src data:image/png|jpeg|webp|svg+xml, ≤200 KB), divider, toc (table of contents of the headings, no fields)." +
	" A quote with tone note|tip|warning|danger is a callout (Markdown > [!NOTE], [!TIP], [!WARNING], [!CAUTION])." +
	" A code block takes lang, e.g. go, python, sql, json (Markdown ```go); lang mermaid is drawn as a diagram (flowchart, sequenceDiagram, erDiagram, classDiagram; ≤200 nodes) and lang math as a formula (LaTeX, ≤4000 characters, no \\def or \\newcommand)." +
	" A heading with fold open|closed lets readers fold its section, which starts in that state (Markdown # Title <!-- fold:closed -->); every section shows in print and PDF. In an update, \"\" clears tone, lang or fold." +
	" text is inline Markdown: **bold**, *italic*, `code`, [link](https://…). Read first and write only what changes; at most 200 ops per call."

type DocReadIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type DocBlockOut struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Level      int        `json:"level,omitempty"`
	Fold       string     `json:"fold,omitempty"`
	Tone       string     `json:"tone,omitempty"`
	Lang       string     `json:"lang,omitempty"`
	Text       string     `json:"text,omitempty"`
	Checked    bool       `json:"checked,omitempty"`
	Rows       [][]string `json:"rows,omitempty"`
	Alt        string     `json:"alt,omitempty"`
	ImageBytes int        `json:"image_bytes,omitempty"`
	Page       string     `json:"page,omitempty" jsonschema:"embed: the page it shows"`
	Source     string     `json:"source_block,omitempty" jsonschema:"embed: the block of page it shows, a heading with its section; read it with doc_read on page, which needs your own access"`
}

type DocReplyOut struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	By   string `json:"by"`
	At   string `json:"at"`
}

type DocThreadOut struct {
	ID       string        `json:"id"`
	Block    string        `json:"block"`
	Text     string        `json:"text"`
	By       string        `json:"by"`
	At       string        `json:"at"`
	Resolved bool          `json:"resolved"`
	Replies  []DocReplyOut `json:"replies"`
}

type DocReadOut struct {
	Title         string           `json:"title"`
	Seq           int64            `json:"seq" jsonschema:"document version; pass as if_seq to doc_write to refuse writing over newer changes"`
	EditorsOnline []string         `json:"editors_online"`
	Blocks        []DocBlockOut    `json:"blocks"`
	Markdown      string           `json:"markdown"`
	Threads       []DocThreadOut   `json:"threads"`
	Suggestions   []doc.Suggestion `json:"suggestions"`
}

type DocInsert struct {
	Type    string     `json:"type"`
	Text    string     `json:"text,omitempty"`
	Level   int        `json:"level,omitempty"`
	Fold    string     `json:"fold,omitempty" jsonschema:"heading: open or closed"`
	Tone    string     `json:"tone,omitempty" jsonschema:"quote: note, tip, warning or danger"`
	Lang    string     `json:"lang,omitempty" jsonschema:"code: language, or mermaid or math"`
	Checked bool       `json:"checked,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
	Src     string     `json:"src,omitempty"`
	Alt     string     `json:"alt,omitempty"`
	After   string     `json:"after,omitempty"`
	First   bool       `json:"first,omitempty"`
}

type DocUpdate struct {
	ID      string     `json:"id"`
	Type    *string    `json:"type,omitempty"`
	Text    *string    `json:"text,omitempty"`
	Level   *int       `json:"level,omitempty"`
	Fold    *string    `json:"fold,omitempty"`
	Tone    *string    `json:"tone,omitempty"`
	Lang    *string    `json:"lang,omitempty"`
	Checked *bool      `json:"checked,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
	Alt     *string    `json:"alt,omitempty"`
}

type DocMove struct {
	ID    string `json:"id"`
	After string `json:"after,omitempty"`
	First bool   `json:"first,omitempty"`
}

type DocMarkdown struct {
	Text string `json:"text"`
	Mode string `json:"mode" jsonschema:"replace or append"`
}

type DocComment struct {
	Block string `json:"block"`
	Text  string `json:"text"`
}

type DocReply struct {
	Thread string `json:"thread"`
	Text   string `json:"text"`
}

type DocOp struct {
	Insert   *DocInsert   `json:"insert,omitempty"`
	Update   *DocUpdate   `json:"update,omitempty"`
	Delete   string       `json:"delete,omitempty"`
	Move     *DocMove     `json:"move,omitempty"`
	Markdown *DocMarkdown `json:"markdown,omitempty"`
	Comment  *DocComment  `json:"comment,omitempty"`
	Reply    *DocReply    `json:"reply,omitempty"`
	Resolve  string       `json:"resolve,omitempty"`
	Accept   string       `json:"accept,omitempty"`
	Reject   string       `json:"reject,omitempty"`
}

type DocWriteIn struct {
	ID    string  `json:"id" jsonschema:"page id"`
	IfSeq *int64  `json:"if_seq,omitempty" jsonschema:"refuse when the document changed after this seq (from doc_read)"`
	Ops   []DocOp `json:"ops"`
}

type DocWriteOut struct {
	Seq int64    `json:"seq"`
	IDs []string `json:"ids" jsonschema:"ids of the blocks and comments this call created, in op order"`
}

var imageRefRe = regexp.MustCompile(`(?m)^(\s*!\[.*\]\()image:([A-Za-z0-9_.~:@+-]{1,40})\)\s*$`)

func mcpBlocks(blocks []doc.Block) []doc.Block {
	out := slices.Clone(blocks)
	for i := range out {
		if out[i].Type == "image" {
			out[i].Src = "image:" + out[i].ID
		}
	}
	return out
}

func (h *handler) docRead(ctx context.Context, req *mcp.CallToolRequest, in DocReadIn) (*mcp.CallToolResult, DocReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DocReadOut{}, toolErr("doc_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, doc.Kind.Name)
	if err != nil {
		return nil, DocReadOut{}, liveErr("doc_read", doc.Kind.Name, err)
	}
	d := doc.Load(v.Records)
	blocks := d.Blocks()
	out := DocReadOut{Title: v.Page.Title, Seq: v.Seq, EditorsOnline: make([]string, 0, len(v.Online)),
		Blocks: make([]DocBlockOut, 0, len(blocks)), Markdown: doc.ToMarkdown(mcpBlocks(blocks)), Threads: []DocThreadOut{},
		Suggestions: append([]doc.Suggestion{}, doc.Suggestions(blocks)...)}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	for _, b := range blocks {
		out.Blocks = append(out.Blocks, docBlockOut(b))
	}
	for _, c := range d.Threads() {
		th := DocThreadOut{ID: c.ID, Block: c.Block, Text: c.Text, By: c.By, At: unixTime(c.At), Resolved: c.Resolved == 1, Replies: []DocReplyOut{}}
		for _, r := range c.Replies {
			th.Replies = append(th.Replies, DocReplyOut{ID: r.ID, Text: r.Text, By: r.By, At: unixTime(r.At)})
		}
		out.Threads = append(out.Threads, th)
	}
	return nil, out, nil
}

func docBlockOut(b doc.Block) DocBlockOut {
	o := DocBlockOut{ID: b.ID, Type: b.Type, Level: b.Level, Fold: b.Fold, Tone: b.Tone, Lang: b.Lang, Checked: b.Checked == 1, Alt: b.Alt, ImageBytes: len(b.Src), Page: b.Page, Source: b.Block}
	if b.Type == "code" {
		o.Text = doc.PlainText(b.Runs)
	} else {
		o.Text = doc.Inline(b.Runs)
	}
	for _, r := range b.Rows {
		cells := make([]string, len(r))
		for j, c := range r {
			cells[j] = doc.Inline(c)
		}
		o.Rows = append(o.Rows, cells)
	}
	return o
}

func (h *handler) docWrite(ctx context.Context, req *mcp.CallToolRequest, in DocWriteIn) (*mcp.CallToolResult, DocWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DocWriteOut{}, toolErr("doc_write", err)
	}
	if len(in.Ops) > maxDocOps {
		return nil, DocWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxDocOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, DocWriteOut{}, toolErr("doc_write", err)
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, doc.Kind.Name, doc.MaxRecords, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the document"}
		}
		d := doc.Load(recs)
		e := &docEdit{blocks: d.Blocks(), threads: map[string]doc.Comment{}, ids: ids}
		for _, c := range d.Threads() {
			e.threads[c.ID] = c
		}
		for i, o := range in.Ops {
			if err := e.one(o); err != nil {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
			}
		}
		made = e.made
		return e.ops, nil
	})
	if err != nil {
		return nil, DocWriteOut{}, liveErr("doc_write", doc.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, DocWriteOut{Seq: seq, IDs: made}, nil
}

type docEdit struct {
	blocks  []doc.Block
	threads map[string]doc.Comment
	ids     func() string
	ops     []live.Op
	made    []string
}

func (e *docEdit) index(id string) (int, error) {
	if i := slices.IndexFunc(e.blocks, func(b doc.Block) bool { return b.ID == id }); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("không có khối %q", id)
}

func (e *docEdit) target(after string, first bool) (int, error) {
	switch {
	case first:
		return 0, nil
	case after == "":
		return len(e.blocks), nil
	}
	i, err := e.index(after)
	return i + 1, err
}

func (e *docEdit) emit(op live.Op, v any) error {
	if v != nil {
		data, err := doc.Marshal(v)
		if err != nil {
			return err
		}
		op.Data = data
	}
	e.ops = append(e.ops, op)
	return nil
}

func (e *docEdit) put(b doc.Block) error {
	return e.emit(live.Op{Op: "set", Coll: "blocks", ID: b.ID}, b)
}

func (e *docEdit) place(i int, b doc.Block) error {
	a, z := "", ""
	if i > 0 {
		a = e.blocks[i-1].At
	}
	if i < len(e.blocks) {
		z = e.blocks[i].At
	}
	k, err := sheet.KeyBetween(a, z)
	if err != nil {
		keys := sheet.Rekey(len(e.blocks) + 1)
		for j := range e.blocks {
			e.blocks[j].At = keys[j]
			if j >= i {
				e.blocks[j].At = keys[j+1]
			}
			if err := e.put(e.blocks[j]); err != nil {
				return err
			}
		}
		k = keys[i]
	}
	b.At = k
	e.blocks = slices.Insert(e.blocks, i, b)
	return e.put(b)
}

func shape(b doc.Block, text string, rows [][]string) doc.Block {
	if b.Type == "code" {
		b.Runs = nil
		if text != "" {
			b.Runs = []doc.Run{{T: text}}
		}
	} else if text != "" {
		b.Runs = doc.ParseInline(text)
	}
	if rows != nil {
		b.Rows = make([][][]doc.Run, len(rows))
		for i, r := range rows {
			b.Rows[i] = make([][]doc.Run, len(r))
			for j, c := range r {
				b.Rows[i][j] = doc.ParseInline(c)
			}
		}
	}
	if b.Type != "heading" {
		b.Level, b.Fold = 0, ""
	} else if b.Level == 0 {
		b.Level = 1
	}
	if b.Type != "quote" {
		b.Tone = ""
	}
	if b.Type != "code" {
		b.Lang = ""
	}
	if b.Type != "check" {
		b.Checked = 0
	}
	if b.Type == "table" || b.Type == "image" || b.Type == "divider" {
		b.Runs = nil
	}
	if b.Type != "table" {
		b.Rows = nil
	}
	if b.Type != "image" {
		b.Src, b.Alt = "", ""
	}
	return b
}

func flag(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (e *docEdit) one(o DocOp) error {
	switch {
	case o.Insert != nil:
		in := o.Insert
		i, err := e.target(in.After, in.First)
		if err != nil {
			return err
		}
		b := shape(doc.Block{ID: e.ids(), Type: in.Type, Level: in.Level, Fold: in.Fold, Tone: in.Tone, Lang: in.Lang, Checked: flag(in.Checked), Src: in.Src, Alt: in.Alt}, in.Text, in.Rows)
		e.made = append(e.made, b.ID)
		return e.place(i, b)
	case o.Update != nil:
		up := o.Update
		i, err := e.index(up.ID)
		if err != nil {
			return err
		}
		b := e.blocks[i]
		if typ := cmp.Or(derefOr(up.Type, ""), b.Type); typ != b.Type {
			b.Type, b.Fold, b.Tone, b.Lang = typ, "", "", ""
		}
		b.Level = derefOr(up.Level, b.Level)
		b.Alt = derefOr(up.Alt, b.Alt)
		b.Fold, b.Tone, b.Lang = derefOr(up.Fold, b.Fold), derefOr(up.Tone, b.Tone), derefOr(up.Lang, b.Lang)
		if up.Checked != nil {
			b.Checked = flag(*up.Checked)
		}
		if up.Text != nil && *up.Text == "" {
			b.Runs = nil
		}
		b = shape(b, derefOr(up.Text, ""), up.Rows)
		e.blocks[i] = b
		return e.put(b)
	case o.Delete != "":
		i, err := e.index(o.Delete)
		if err != nil {
			return err
		}
		e.blocks = slices.Delete(e.blocks, i, i+1)
		return e.emit(live.Op{Op: "delete", Coll: "blocks", ID: o.Delete}, nil)
	case o.Move != nil:
		i, err := e.index(o.Move.ID)
		if err != nil {
			return err
		}
		b := e.blocks[i]
		e.blocks = slices.Delete(e.blocks, i, i+1)
		j, err := e.target(o.Move.After, o.Move.First)
		if err != nil {
			return err
		}
		return e.place(j, b)
	case o.Markdown != nil:
		return e.markdown(*o.Markdown)
	case o.Comment != nil:
		return e.comment(o.Comment.Block, "", o.Comment.Text)
	case o.Reply != nil:
		t, ok := e.threads[o.Reply.Thread]
		if !ok {
			return fmt.Errorf("không có chuỗi bình luận %q", o.Reply.Thread)
		}
		return e.comment(t.Block, t.ID, o.Reply.Text)
	case o.Resolve != "":
		if _, ok := e.threads[o.Resolve]; !ok {
			return fmt.Errorf("không có chuỗi bình luận %q", o.Resolve)
		}
		return e.emit(live.Op{Op: "patch", Coll: "comments", ID: o.Resolve, Fields: map[string]json.RawMessage{"resolved": json.RawMessage("1")}}, nil)
	case o.Accept != "":
		return e.settle(o.Accept, doc.Accept)
	case o.Reject != "":
		return e.settle(o.Reject, doc.Reject)
	}
	return errors.New("mỗi thao tác cần đúng một trường")
}

func derefOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

func (e *docEdit) markdown(m DocMarkdown) error {
	src := map[string]string{}
	for _, b := range e.blocks {
		if b.Type == "image" {
			src[b.ID] = b.Src
		}
	}
	text := imageRefRe.ReplaceAllStringFunc(m.Text, func(line string) string {
		g := imageRefRe.FindStringSubmatch(line)
		return g[1] + src[g[2]] + ")"
	})
	switch m.Mode {
	case "replace":
		for _, b := range e.blocks {
			if err := e.emit(live.Op{Op: "delete", Coll: "blocks", ID: b.ID}, nil); err != nil {
				return err
			}
		}
		e.blocks = nil
	case "append":
	default:
		return errors.New(`mode chỉ nhận "replace" hoặc "append"`)
	}
	for _, b := range doc.FromMarkdown(text) {
		b.ID = e.ids()
		e.made = append(e.made, b.ID)
		if err := e.place(len(e.blocks), b); err != nil {
			return err
		}
	}
	return nil
}

func (e *docEdit) comment(block, parent, text string) error {
	if _, err := e.index(block); err != nil {
		return err
	}
	c := map[string]any{"block": block, "text": text, "by": "", "uid": 0, "at": 0}
	if parent != "" {
		c["parent"] = parent
	}
	id := e.ids()
	e.made = append(e.made, id)
	return e.emit(live.Op{Op: "set", Coll: "comments", ID: id}, c)
}

func (e *docEdit) settle(id string, apply func([]doc.Run, string) []doc.Run) error {
	sid := id
	if id == "all" {
		sid = ""
	}
	found := false
	for i, b := range e.blocks {
		if !slices.ContainsFunc(b.Runs, func(r doc.Run) bool { return r.S != "" && (sid == "" || r.S == sid) }) {
			continue
		}
		found = true
		e.blocks[i].Runs = apply(b.Runs, sid)
		if err := e.put(e.blocks[i]); err != nil {
			return err
		}
	}
	if !found && sid != "" {
		return fmt.Errorf("không có đề xuất %q", id)
	}
	return nil
}

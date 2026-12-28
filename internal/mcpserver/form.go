package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
)

const maxFormOps = 200

const formReadDesc = "Read a form page: its settings (title, description, thank-you text, whether it is closed and whether it takes answers through the public link)," +
	" its questions in order, how many responses it got and the id of the linked sheet page that holds them, one row per response" +
	" (read them with sheet_read; columns Thời gian, Người gửi — member name or \"Khách\" for public-link visitors — then one per question;" +
	" the sheet belongs to the form's owner and is private until they share it)." +
	" Any member who can view the page may read."

const formWriteDesc = "Change a form page (edit access needed); people watching see it at once. Ops run in order and atomically:" +
	" {settings:{title?, description?, confirm?, public?: bool, closed?: bool, files?: bool}}," +
	" {add_field:{type, label, help?, required?, options?, page?, show?, kinds?, after?: field id | first?: true}} (default: last)," +
	" {update_field:{id, type?, label?, help?, required?, options?, rename_option?: {from, to}, page?, show?, kinds?}} (a given list replaces the old one; show with an empty if removes the condition;" +
	" rename an option with rename_option, not options, so that conditions and the answer key of a quiz follow), {move_field:{id, after?|first?}}, {delete_field:id}." +
	" Types: text, longtext, number, date, choice (options), multi (options), rating (1–5), file (up to 5 files of 10 MB), heading (a section title, no answer; page:true starts a new page there)." +
	" show:{if:[{q: id of an earlier question, op, v}], any?: 1} shows a question or heading only when all (any:1: one) of up to 5 conditions hold;" +
	" op: is, not, has (contains: text, or one option of multi), gt, lt (numbers, ratings, dates), set (is answered, no v); an unanswered or hidden question meets none." +
	" At most 100 questions, 50 options each. Renamed questions keep their response column; deleted ones keep their old answers in the sheet." +
	" public:true lets visitors of the page's public link answer (anonymously); closed:true stops all answers; files:true also takes files from those visitors; only the page owner may change public, closed or files."

type FormReadIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type FormSettingsOut struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Confirm     string `json:"confirm"`
	Public      bool   `json:"public"`
	Closed      bool   `json:"closed"`
	Files       bool   `json:"files" jsonschema:"public-link visitors may send files"`
}

type FormFieldOut struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Label    string     `json:"label"`
	Help     string     `json:"help,omitempty"`
	Required bool       `json:"required"`
	Options  []string   `json:"options,omitempty"`
	Page     bool       `json:"page,omitempty" jsonschema:"on a heading: starts a new page"`
	Show     *form.Show `json:"show,omitempty" jsonschema:"shown only when these conditions on earlier questions hold"`
	Kinds    []string   `json:"kinds,omitempty" jsonschema:"file questions: the accepted kinds among pdf, image, doc, text, zip; left out on a new question means all"`
}

type FormReadOut struct {
	Title          string          `json:"title"`
	Seq            int64           `json:"seq" jsonschema:"form version; pass as if_seq to form_write to refuse writing over newer changes"`
	EditorsOnline  []string        `json:"editors_online"`
	Settings       FormSettingsOut `json:"settings"`
	Fields         []FormFieldOut  `json:"fields"`
	Responses      int             `json:"responses"`
	ResponsesSheet string          `json:"responses_sheet,omitempty" jsonschema:"page id of the sheet holding the responses"`
}

type FormSettingsIn struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Confirm     *string `json:"confirm,omitempty"`
	Public      *bool   `json:"public,omitempty"`
	Closed      *bool   `json:"closed,omitempty"`
	Files       *bool   `json:"files,omitempty"`
}

type FormFieldIn struct {
	Type     string     `json:"type"`
	Label    string     `json:"label"`
	Help     string     `json:"help,omitempty"`
	Required bool       `json:"required,omitempty"`
	Options  []string   `json:"options,omitempty"`
	Page     bool       `json:"page,omitempty" jsonschema:"on a heading: starts a new page"`
	Show     *form.Show `json:"show,omitempty" jsonschema:"shown only when these conditions on earlier questions hold"`
	Kinds    []string   `json:"kinds,omitempty" jsonschema:"file questions: the accepted kinds among pdf, image, doc, text, zip; left out on a new question means all"`
	After    string     `json:"after,omitempty"`
	First    bool       `json:"first,omitempty"`
}

type FormFieldUpdate struct {
	ID       string      `json:"id"`
	Type     *string     `json:"type,omitempty"`
	Label    *string     `json:"label,omitempty"`
	Help     *string     `json:"help,omitempty"`
	Required *bool       `json:"required,omitempty"`
	Options  []string    `json:"options,omitempty"`
	Rename   *FormRename `json:"rename_option,omitempty" jsonschema:"rename one option; conditions and the answer key follow"`
	Page     *bool       `json:"page,omitempty" jsonschema:"on a heading: starts a new page"`
	Show     *form.Show  `json:"show,omitempty" jsonschema:"shown only when these conditions on earlier questions hold"`
	Kinds    []string    `json:"kinds,omitempty" jsonschema:"file questions: the accepted kinds among pdf, image, doc, text, zip; left out on a new question means all"`
}

type FormRename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type FormMove struct {
	ID    string `json:"id"`
	After string `json:"after,omitempty"`
	First bool   `json:"first,omitempty"`
}

type FormOp struct {
	Settings    *FormSettingsIn  `json:"settings,omitempty"`
	AddField    *FormFieldIn     `json:"add_field,omitempty"`
	UpdateField *FormFieldUpdate `json:"update_field,omitempty"`
	MoveField   *FormMove        `json:"move_field,omitempty"`
	DeleteField string           `json:"delete_field,omitempty"`
}

type FormWriteIn struct {
	ID    string   `json:"id" jsonschema:"page id"`
	IfSeq *int64   `json:"if_seq,omitempty" jsonschema:"refuse when the form changed after this seq (from form_read)"`
	Ops   []FormOp `json:"ops"`
}

type FormWriteOut struct {
	Seq int64    `json:"seq"`
	IDs []string `json:"ids" jsonschema:"ids of the questions this call added, in op order"`
}

func (h *handler) addFormTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "form_read", Description: formReadDesc}, h.formRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "form_write", Description: formWriteDesc}, h.formWrite)
}

func (h *handler) formRead(ctx context.Context, req *mcp.CallToolRequest, in FormReadIn) (*mcp.CallToolResult, FormReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, FormReadOut{}, toolErr("form_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, form.Kind.Name)
	if err != nil {
		return nil, FormReadOut{}, liveErr("form_read", form.Kind.Name, err)
	}
	f := form.Load(v.Records)
	s := f.Settings
	out := FormReadOut{Title: v.Page.Title, Seq: v.Seq, EditorsOnline: []string{}, Fields: []FormFieldOut{},
		Settings:  FormSettingsOut{Title: s.Title, Description: s.Description, Confirm: s.Confirm, Public: s.Public == 1, Closed: s.Closed == 1, Files: s.Files == 1},
		Responses: f.Sys.Count, ResponsesSheet: f.Sys.Sheet}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	for _, fl := range f.Fields {
		out.Fields = append(out.Fields, FormFieldOut{ID: fl.ID, Type: fl.Type, Label: fl.Label, Help: fl.Help, Required: fl.Required == 1, Options: fl.Options,
			Page: fl.Page == 1, Show: fl.Show, Kinds: fl.Kinds})
	}
	return nil, out, nil
}

func (h *handler) formWrite(ctx context.Context, req *mcp.CallToolRequest, in FormWriteIn) (*mcp.CallToolResult, FormWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, FormWriteOut{}, toolErr("form_write", err)
	}
	if len(in.Ops) > maxFormOps {
		return nil, FormWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxFormOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, FormWriteOut{}, toolErr("form_write", err)
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, form.Kind.Name, maxFormOps, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the form"}
		}
		e := &formEdit{f: form.Load(recs), ids: ids, touched: map[string]bool{}, settings: map[string]json.RawMessage{}, renamed: map[string][][2]string{}}
		for i, o := range in.Ops {
			if err := e.one(o); err != nil {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
			}
		}
		made = e.made
		return e.flush()
	})
	if err != nil {
		return nil, FormWriteOut{}, liveErr("form_write", form.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, FormWriteOut{Seq: seq, IDs: made}, nil
}

type formEdit struct {
	f        *form.Form
	ids      func() string
	settings map[string]json.RawMessage
	touched  map[string]bool
	deleted  []string
	made     []string
	renamed  map[string][][2]string
}

func (e *formEdit) rename(i int, r FormRename) error {
	f, to := &e.f.Fields[i], strings.TrimSpace(r.To)
	at := slices.Index(f.Options, r.From)
	if at < 0 || to == "" || slices.Contains(f.Options, to) {
		return errors.New("rename_option cần một lựa chọn đang có và một tên mới chưa dùng")
	}
	f.Options = slices.Clone(f.Options)
	f.Options[at] = to
	e.renamed[f.ID] = append(e.renamed[f.ID], [2]string{r.From, to})
	for j := range e.f.Fields {
		d := &e.f.Fields[j]
		if d.Show == nil {
			continue
		}
		show := form.Show{Any: d.Show.Any, If: slices.Clone(d.Show.If)}
		for k, c := range show.If {
			if c.Q == f.ID && c.V == any(r.From) {
				show.If[k].V, e.touched[d.ID] = to, true
			}
		}
		d.Show = &show
	}
	return nil
}

func (e *formEdit) index(id string) (int, error) {
	i := slices.IndexFunc(e.f.Fields, func(f form.Field) bool { return f.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("không có câu hỏi %q", id)
	}
	return i, nil
}

func (e *formEdit) one(o FormOp) error {
	switch {
	case o.Settings != nil:
		e.applySettings(*o.Settings)
		return nil
	case o.AddField != nil:
		a := o.AddField
		f := form.Field{ID: e.ids(), Type: a.Type, Label: a.Label, Help: a.Help, Options: a.Options, Required: one(a.Required),
			Page: one(a.Page), Show: a.Show, Kinds: a.Kinds}
		e.made = append(e.made, f.ID)
		return e.place(f, a.After, a.First)
	case o.UpdateField != nil:
		return e.update(*o.UpdateField)
	case o.MoveField != nil:
		i, err := e.index(o.MoveField.ID)
		if err != nil {
			return err
		}
		f := e.f.Fields[i]
		e.f.Fields = slices.Delete(e.f.Fields, i, i+1)
		return e.place(f, o.MoveField.After, o.MoveField.First)
	case o.DeleteField != "":
		i, err := e.index(o.DeleteField)
		if err != nil {
			return err
		}
		e.f.Fields = slices.Delete(e.f.Fields, i, i+1)
		e.deleted = append(e.deleted, o.DeleteField)
		delete(e.touched, o.DeleteField)
		return nil
	}
	return errors.New("thao tác trống")
}

func (e *formEdit) applySettings(in FormSettingsIn) {
	for k, v := range map[string]*string{"title": in.Title, "description": in.Description, "confirm": in.Confirm} {
		if v != nil {
			e.settings[k] = rawOrNull(*v != "", *v)
		}
	}
	for k, v := range map[string]*bool{"public": in.Public, "closed": in.Closed, "files": in.Files} {
		if v != nil {
			e.settings[k] = rawOrNull(*v, 1)
		}
	}
}

func rawOrNull(keep bool, v any) json.RawMessage {
	if !keep {
		return json.RawMessage("null")
	}
	b, _ := json.Marshal(v)
	return b
}

func (e *formEdit) update(up FormFieldUpdate) error {
	i, err := e.index(up.ID)
	if err != nil {
		return err
	}
	f := &e.f.Fields[i]
	for dst, src := range map[*string]*string{&f.Type: up.Type, &f.Label: up.Label, &f.Help: up.Help} {
		if src != nil {
			*dst = *src
		}
	}
	if up.Required != nil {
		f.Required = one(*up.Required)
	}
	if up.Options != nil {
		f.Options = up.Options
	}
	if up.Rename != nil {
		if err := e.rename(i, *up.Rename); err != nil {
			return err
		}
	}
	if f.Type != "choice" && f.Type != "multi" {
		f.Options = nil
	}
	if up.Page != nil {
		f.Page = one(*up.Page)
	}
	if up.Show != nil {
		f.Show = up.Show
		if len(up.Show.If) == 0 {
			f.Show = nil
		}
	}
	if up.Kinds != nil {
		f.Kinds = up.Kinds
	}
	if f.Type == "heading" {
		f.Required = 0
	} else {
		f.Page = 0
	}
	if f.Type != "file" || len(f.Kinds) == 0 {
		f.Kinds = nil
	}
	e.touched[f.ID] = true
	return nil
}

func (e *formEdit) place(f form.Field, after string, first bool) error {
	at := len(e.f.Fields)
	switch {
	case first:
		at = 0
	case after != "":
		i, err := e.index(after)
		if err != nil {
			return err
		}
		at = i + 1
	}
	prev, next := "", ""
	if at > 0 {
		prev = e.f.Fields[at-1].At
	}
	if at < len(e.f.Fields) {
		next = e.f.Fields[at].At
	}
	key, err := sheet.KeyBetween(prev, next)
	if err != nil {
		return err
	}
	f.At = key
	e.f.Fields = slices.Insert(e.f.Fields, at, f)
	e.touched[f.ID] = true
	return nil
}

func (e *formEdit) flush() ([]live.Op, error) {
	for _, id := range e.f.UnfitConditions() {
		if e.touched[id] {
			return nil, &live.RefusedError{IDs: []string{id}, Reason: "điều kiện phải hỏi về một câu phía trên, với phép so sánh và giá trị hợp với câu đó"}
		}
	}
	var ops []live.Op
	if len(e.settings) > 0 {
		ops = append(ops, live.Op{Op: "patch", Coll: "settings", ID: "form", Fields: e.settings})
	}
	for _, f := range e.f.Fields {
		if !e.touched[f.ID] {
			continue
		}
		data, err := json.Marshal(struct {
			form.Field
			Renamed [][2]string `json:"renamed,omitempty"`
		}{f, e.renamed[f.ID]})
		if err != nil {
			return nil, err
		}
		ops = append(ops, live.Op{Op: "set", Coll: "fields", ID: f.ID, Data: data})
	}
	for _, id := range e.deleted {
		if !slices.Contains(e.made, id) {
			ops = append(ops, live.Op{Op: "delete", Coll: "fields", ID: id})
		}
	}
	return ops, nil
}

func one(b bool) int {
	if b {
		return 1
	}
	return 0
}

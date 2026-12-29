package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
)

const maxTaskOps = 200

const tasksReadDesc = "Read a task board (kanban) page: columns in order with their cards (title, description as inline Markdown, assignees," +
	" start and due date, estimate in hours, dependencies, milestone flag, repeat rule, labels, checklist, page links), the board's labels, the members who can be assigned, comment threads per card and who is editing now." +
	" Any member who can view the page may read."

const tasksWriteDesc = "Change a task board page (edit access needed); people watching see it at once under your name. Ops run in order and atomically:" +
	" {add_column:{title, color?, done?, after?: column id | first?: true}}, {update_column:{id, title?, color?, done?}} (done: cards there are finished, no due reminders; a column titled Xong is done unless set false), {move_column:{id, after?|first?}}," +
	" {delete_column:id} (only when it has no cards)," +
	" {add_card:{column, title, desc?, assignees?: [emails], due?: YYYY-MM-DD, estimate?: hours of work (0.25–1000 in quarter steps, for the workload screen), labels?: [label ids or names], checklist?: [texts], links?: [{id: page id, title}], start?: YYYY-MM-DD, deps?: [card ids or titles], milestone?: bool," +
	" recur?: {every: daily|weekly|monthly, interval: 1–365, weekday?: 1 Monday…7 Sunday (weekly), day?: 1–31 (monthly)}, after?: card id | first?}} (default: end of the column)," +
	" deps are finish-to-start and may not form a cycle; when a repeating card reaches a done column the server adds its next occurrence with dates advanced," +
	" {update_card:{id, title?, desc?, assignees?, due? (\"\" clears), start? (\"\" clears), estimate? (0 clears), deps?, milestone?, recur? ({every:\"\"} clears), labels?, checklist?: [{text, done}], links?}} (a given list replaces the old one)," +
	" {move_card:{id, column?, after?|first?}}, {delete_card:id}, {add_label:{name, color}}, {update_label:{id, name?, color?}}, {delete_label:id} (also removed from cards)," +
	" {comment:{card, text}}, {reply:{thread, text}}, {resolve:thread}. Colours: yellow, peach, pink, green, blue, purple, white." +
	" desc is inline Markdown: **bold**, *italic*, `code`, [link](https://…). Assignees must be members who can view the page (see members). At most 200 ops per call."

type TasksReadIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type TaskMember struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type TaskLabelOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type TaskCheck struct {
	Text string `json:"text"`
	Done bool   `json:"done,omitempty"`
}

type TaskLink struct {
	ID    string `json:"id" jsonschema:"Artifold page id"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty" jsonschema:"a GitHub pull request or GitLab merge request address, sent alone instead of id and title"`
}

type TaskCardOut struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Desc      string         `json:"desc,omitempty"`
	Assignees []TaskMember   `json:"assignees"`
	Due       string         `json:"due,omitempty"`
	Labels    []TaskLabelOut `json:"labels"`
	Checklist []TaskCheck    `json:"checklist"`
	Links     []TaskLink     `json:"links"`
	Start     string         `json:"start,omitempty"`
	Deps      []string       `json:"deps,omitempty" jsonschema:"ids of cards that must finish before this one starts"`
	Milestone bool           `json:"milestone,omitempty"`
	Recur     *tasks.Recur   `json:"recur,omitempty"`
	Estimate  float64        `json:"estimate,omitempty" jsonschema:"hours of work"`
}

type TaskColumnOut struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Color string        `json:"color,omitempty"`
	Done  bool          `json:"done" jsonschema:"cards here count as finished and get no due reminders"`
	Cards []TaskCardOut `json:"cards"`
}

type TaskThreadOut struct {
	ID       string        `json:"id"`
	Card     string        `json:"card"`
	Text     string        `json:"text"`
	By       string        `json:"by"`
	At       string        `json:"at"`
	Resolved bool          `json:"resolved"`
	Replies  []DocReplyOut `json:"replies"`
}

type TasksReadOut struct {
	Title         string          `json:"title"`
	Seq           int64           `json:"seq" jsonschema:"board version; pass as if_seq to tasks_write to refuse writing over newer changes"`
	EditorsOnline []string        `json:"editors_online"`
	Columns       []TaskColumnOut `json:"columns"`
	Labels        []TaskLabelOut  `json:"labels"`
	Members       []TaskMember    `json:"members" jsonschema:"who can view the page and so can be assigned"`
	Threads       []TaskThreadOut `json:"threads"`
}

type TaskColumnIn struct {
	Title string `json:"title"`
	Color string `json:"color,omitempty"`
	Done  *bool  `json:"done,omitempty"`
	After string `json:"after,omitempty"`
	First bool   `json:"first,omitempty"`
}

type TaskColumnUpdate struct {
	ID    string  `json:"id"`
	Title *string `json:"title,omitempty"`
	Color *string `json:"color,omitempty"`
	Done  *bool   `json:"done,omitempty"`
}

type TaskCardIn struct {
	Column    string       `json:"column"`
	Title     string       `json:"title"`
	Desc      string       `json:"desc,omitempty"`
	Assignees []string     `json:"assignees,omitempty"`
	Due       string       `json:"due,omitempty"`
	Labels    []string     `json:"labels,omitempty"`
	Checklist []string     `json:"checklist,omitempty"`
	Links     []TaskLink   `json:"links,omitempty"`
	Start     string       `json:"start,omitempty"`
	Deps      []string     `json:"deps,omitempty" jsonschema:"card ids or titles this card waits for (finish-to-start)"`
	Milestone bool         `json:"milestone,omitempty"`
	Recur     *tasks.Recur `json:"recur,omitempty"`
	Estimate  float64      `json:"estimate,omitempty" jsonschema:"hours of work, 0.25 to 1000 in quarter steps"`
	After     string       `json:"after,omitempty"`
	First     bool         `json:"first,omitempty"`
}

type TaskCardUpdate struct {
	ID        string       `json:"id"`
	Title     *string      `json:"title,omitempty"`
	Desc      *string      `json:"desc,omitempty"`
	Assignees []string     `json:"assignees,omitempty"`
	Due       *string      `json:"due,omitempty"`
	Labels    []string     `json:"labels,omitempty"`
	Checklist []TaskCheck  `json:"checklist,omitempty"`
	Links     []TaskLink   `json:"links,omitempty"`
	Start     *string      `json:"start,omitempty"`
	Deps      []string     `json:"deps,omitempty"`
	Milestone *bool        `json:"milestone,omitempty"`
	Recur     *tasks.Recur `json:"recur,omitempty" jsonschema:"every \"\" clears"`
	Estimate  *float64     `json:"estimate,omitempty" jsonschema:"hours of work; 0 clears"`
}

type TaskMove struct {
	ID     string `json:"id"`
	Column string `json:"column,omitempty"`
	After  string `json:"after,omitempty"`
	First  bool   `json:"first,omitempty"`
}

type TaskLabelIn struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type TaskLabelUpdate struct {
	ID    string  `json:"id"`
	Name  *string `json:"name,omitempty"`
	Color *string `json:"color,omitempty"`
}

type TaskComment struct {
	Card string `json:"card"`
	Text string `json:"text"`
}

type TaskOp struct {
	AddColumn    *TaskColumnIn     `json:"add_column,omitempty"`
	UpdateColumn *TaskColumnUpdate `json:"update_column,omitempty"`
	MoveColumn   *TaskMove         `json:"move_column,omitempty"`
	DeleteColumn string            `json:"delete_column,omitempty"`
	AddCard      *TaskCardIn       `json:"add_card,omitempty"`
	UpdateCard   *TaskCardUpdate   `json:"update_card,omitempty"`
	MoveCard     *TaskMove         `json:"move_card,omitempty"`
	DeleteCard   string            `json:"delete_card,omitempty"`
	AddLabel     *TaskLabelIn      `json:"add_label,omitempty"`
	UpdateLabel  *TaskLabelUpdate  `json:"update_label,omitempty"`
	DeleteLabel  string            `json:"delete_label,omitempty"`
	Comment      *TaskComment      `json:"comment,omitempty"`
	Reply        *DocReply         `json:"reply,omitempty"`
	Resolve      string            `json:"resolve,omitempty"`
}

type TasksWriteIn struct {
	ID    string   `json:"id" jsonschema:"page id"`
	IfSeq *int64   `json:"if_seq,omitempty" jsonschema:"refuse when the board changed after this seq (from tasks_read)"`
	Ops   []TaskOp `json:"ops"`
}

type TasksWriteOut struct {
	Seq int64    `json:"seq"`
	IDs []string `json:"ids" jsonschema:"ids of the columns, cards, labels and comments this call created, in op order"`
}

func (h *handler) addTaskTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "tasks_read", Description: tasksReadDesc}, h.tasksRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "tasks_write", Description: tasksWriteDesc}, h.tasksWrite)
}

func (h *handler) members(ctx context.Context, pageID string) ([]TaskMember, error) {
	viewers, err := h.svc.Viewers(ctx, pageID)
	if err != nil {
		return nil, err
	}
	out := make([]TaskMember, len(viewers))
	for i, v := range viewers {
		out[i] = TaskMember{ID: v.ID, Name: v.Name, Email: v.Email}
	}
	return out, nil
}

func (h *handler) tasksRead(ctx context.Context, req *mcp.CallToolRequest, in TasksReadIn) (*mcp.CallToolResult, TasksReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TasksReadOut{}, toolErr("tasks_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, tasks.Kind.Name)
	if err != nil {
		return nil, TasksReadOut{}, liveErr("tasks_read", tasks.Kind.Name, err)
	}
	members, err := h.members(ctx, in.ID)
	if err != nil {
		return nil, TasksReadOut{}, toolErr("tasks_read", err)
	}
	byID := map[int64]TaskMember{}
	for _, m := range members {
		byID[m.ID] = m
	}
	b := tasks.Load(v.Records)
	out := TasksReadOut{Title: v.Page.Title, Seq: v.Seq, EditorsOnline: []string{}, Columns: []TaskColumnOut{}, Labels: []TaskLabelOut{},
		Members: members, Threads: taskThreads(b)}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	for _, l := range b.Labels() {
		out.Labels = append(out.Labels, TaskLabelOut{l.ID, l.Name, l.Color})
	}
	for _, col := range b.Columns() {
		co := TaskColumnOut{ID: col.ID, Title: col.Title, Color: col.Color, Done: col.IsDone(), Cards: []TaskCardOut{}}
		for _, c := range b.Cards(col.ID) {
			co.Cards = append(co.Cards, cardOut(b, c, byID))
		}
		out.Columns = append(out.Columns, co)
	}
	return nil, out, nil
}

func cardOut(b *tasks.Board, c tasks.Card, byID map[int64]TaskMember) TaskCardOut {
	o := TaskCardOut{ID: c.ID, Title: c.Title, Desc: doc.Inline(c.Desc), Due: c.Due, Assignees: []TaskMember{}, Labels: []TaskLabelOut{},
		Checklist: []TaskCheck{}, Links: []TaskLink{}, Start: c.Start, Deps: c.Deps, Milestone: c.Milestone == 1, Recur: c.Recur, Estimate: c.Estimate}
	for _, id := range c.Assignees {
		m, ok := byID[id]
		if !ok {
			m = TaskMember{ID: id, Name: "(không còn quyền xem)"}
		}
		o.Assignees = append(o.Assignees, m)
	}
	for _, id := range c.Labels {
		if l, ok := b.Label(id); ok {
			o.Labels = append(o.Labels, TaskLabelOut{l.ID, l.Name, l.Color})
		}
	}
	for _, it := range c.Checklist {
		o.Checklist = append(o.Checklist, TaskCheck{Text: it.T, Done: it.Done == 1})
	}
	for _, l := range c.Links {
		o.Links = append(o.Links, TaskLink(l))
	}
	return o
}

func taskThreads(b *tasks.Board) []TaskThreadOut {
	out := []TaskThreadOut{}
	idx := map[string]int{}
	cards := map[string]bool{}
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			cards[c.ID] = true
		}
	}
	for _, c := range b.Comments() {
		if c.Parent == "" && cards[c.Card] {
			idx[c.ID] = len(out)
			out = append(out, TaskThreadOut{ID: c.ID, Card: c.Card, Text: c.Text, By: c.By, At: unixTime(c.At), Resolved: c.Resolved == 1, Replies: []DocReplyOut{}})
		}
	}
	for _, c := range b.Comments() {
		if i, ok := idx[c.Parent]; ok {
			out[i].Replies = append(out[i].Replies, DocReplyOut{ID: c.ID, Text: c.Text, By: c.By, At: unixTime(c.At)})
		}
	}
	return out
}

func (h *handler) tasksWrite(ctx context.Context, req *mcp.CallToolRequest, in TasksWriteIn) (*mcp.CallToolResult, TasksWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TasksWriteOut{}, toolErr("tasks_write", err)
	}
	if len(in.Ops) > maxTaskOps {
		return nil, TasksWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxTaskOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, TasksWriteOut{}, toolErr("tasks_write", err)
	}
	members, err := h.members(ctx, in.ID)
	if err != nil {
		return nil, TasksWriteOut{}, toolErr("tasks_write", err)
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, tasks.Kind.Name, tasks.MaxRecords, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the board"}
		}
		e := newTaskEdit(recs, ids, members)
		for i, o := range in.Ops {
			if err := e.one(o); err != nil {
				return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
			}
		}
		made = e.made
		return e.flush()
	})
	if err != nil {
		return nil, TasksWriteOut{}, liveErr("tasks_write", tasks.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, TasksWriteOut{Seq: seq, IDs: made}, nil
}

type taskEdit struct {
	cols     []tasks.Column
	cards    map[string]tasks.Card
	labels   map[string]tasks.Label
	threads  map[string]string
	members  []TaskMember
	ids      func() string
	order    []string
	sets     map[string]any
	deleted  map[string]bool
	comments []live.Op
	made     []string
}

func newTaskEdit(recs []live.Record, ids func() string, members []TaskMember) *taskEdit {
	b := tasks.Load(recs)
	e := &taskEdit{cols: b.Columns(), cards: map[string]tasks.Card{}, labels: map[string]tasks.Label{}, threads: map[string]string{},
		members: members, ids: ids, sets: map[string]any{}, deleted: map[string]bool{}}
	for _, col := range e.cols {
		for _, c := range b.Cards(col.ID) {
			c.Column = col.ID
			c.Assignees = slices.DeleteFunc(c.Assignees, func(id int64) bool {
				return !slices.ContainsFunc(members, func(m TaskMember) bool { return m.ID == id })
			})
			e.cards[c.ID] = c
		}
	}
	for id, c := range e.cards {
		c.Deps = slices.DeleteFunc(c.Deps, func(d string) bool { _, ok := e.cards[d]; return !ok })
		e.cards[id] = c
	}
	for _, l := range b.Labels() {
		e.labels[l.ID] = l
	}
	for _, c := range b.Comments() {
		if c.Parent == "" {
			e.threads[c.ID] = c.Card
		}
	}
	return e
}

func (e *taskEdit) touch(coll, id string, v any) {
	key := coll + "\x00" + id
	if _, ok := e.sets[key]; !ok && !e.deleted[key] {
		e.order = append(e.order, key)
	}
	delete(e.deleted, key)
	e.sets[key] = v
}

func (e *taskEdit) remove(coll, id string) {
	key := coll + "\x00" + id
	if _, ok := e.sets[key]; !ok && !e.deleted[key] {
		e.order = append(e.order, key)
	}
	delete(e.sets, key)
	e.deleted[key] = true
}

func (e *taskEdit) flush() ([]live.Op, error) {
	var ops []live.Op
	for _, key := range e.order {
		coll, id, _ := strings.Cut(key, "\x00")
		if e.deleted[key] {
			ops = append(ops, live.Op{Op: "delete", Coll: coll, ID: id})
			continue
		}
		data, err := doc.Marshal(e.sets[key])
		if err != nil {
			return nil, err
		}
		ops = append(ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
	}
	return append(ops, e.comments...), nil
}

func (e *taskEdit) colIndex(id string) (int, error) {
	if i := slices.IndexFunc(e.cols, func(c tasks.Column) bool { return c.ID == id }); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("không có cột %q", id)
}

func (e *taskEdit) card(id string) (tasks.Card, error) {
	c, ok := e.cards[id]
	if !ok {
		return c, fmt.Errorf("không có thẻ %q", id)
	}
	return c, nil
}

func (e *taskEdit) columnCards(col string) []tasks.Card {
	var out []tasks.Card
	for _, c := range e.cards {
		if c.Column == col {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b tasks.Card) int { return strings.Compare(a.At+"\x00"+a.ID, b.At+"\x00"+b.ID) })
	return out
}

func slot(n int, idAt func(int) string, after string, first bool, self string) (int, error) {
	switch {
	case first:
		return 0, nil
	case after == "":
		return n, nil
	case after == self:
		return 0, errors.New("không đặt được sau chính nó")
	}
	for i := range n {
		if idAt(i) == after {
			return i + 1, nil
		}
	}
	return 0, fmt.Errorf("không có %q", after)
}

func keyAt(keys []string, i int) (string, []string) {
	a, z := "", ""
	if i > 0 {
		a = keys[i-1]
	}
	if i < len(keys) {
		z = keys[i]
	}
	if k, err := sheet.KeyBetween(a, z); err == nil {
		return k, nil
	}
	fresh := sheet.Rekey(len(keys) + 1)
	return fresh[i], slices.Concat(fresh[:i], fresh[i+1:])
}

func (e *taskEdit) placeColumn(c tasks.Column, after string, first bool) error {
	others := slices.DeleteFunc(slices.Clone(e.cols), func(x tasks.Column) bool { return x.ID == c.ID })
	i, err := slot(len(others), func(i int) string { return others[i].ID }, after, first, c.ID)
	if err != nil {
		return err
	}
	keys := make([]string, len(others))
	for j, o := range others {
		keys[j] = o.At
	}
	k, rest := keyAt(keys, i)
	for j := range rest {
		others[j].At = rest[j]
		e.touch("columns", others[j].ID, others[j])
	}
	c.At = k
	e.cols = slices.Insert(others, i, c)
	e.touch("columns", c.ID, c)
	return nil
}

func (e *taskEdit) placeCard(c tasks.Card, after string, first bool) error {
	others := slices.DeleteFunc(e.columnCards(c.Column), func(x tasks.Card) bool { return x.ID == c.ID })
	if after != "" {
		if a, ok := e.cards[after]; ok && a.Column != c.Column {
			return fmt.Errorf("thẻ %q không ở cột này", after)
		}
	}
	i, err := slot(len(others), func(i int) string { return others[i].ID }, after, first, c.ID)
	if err != nil {
		return err
	}
	keys := make([]string, len(others))
	for j, o := range others {
		keys[j] = o.At
	}
	k, rest := keyAt(keys, i)
	for j := range rest {
		others[j].At = rest[j]
		e.cards[others[j].ID] = others[j]
		e.touch("cards", others[j].ID, others[j])
	}
	c.At = k
	e.cards[c.ID] = c
	e.touch("cards", c.ID, c)
	return nil
}

func (e *taskEdit) assignees(emails []string) ([]int64, error) {
	var out []int64
	for _, em := range emails {
		want := auth.NormalizeEmail(em)
		i := slices.IndexFunc(e.members, func(m TaskMember) bool { return auth.NormalizeEmail(m.Email) == want })
		if i < 0 {
			return nil, fmt.Errorf("%s không xem được trang nên không giao việc được", em)
		}
		if !slices.Contains(out, e.members[i].ID) {
			out = append(out, e.members[i].ID)
		}
	}
	return out, nil
}

func (e *taskEdit) labelIDs(refs []string) ([]string, error) {
	var out []string
	for _, r := range refs {
		id := r
		if _, ok := e.labels[r]; !ok {
			id = ""
			for _, l := range e.labels {
				if strings.EqualFold(l.Name, r) {
					id = l.ID
				}
			}
		}
		if id == "" {
			return nil, fmt.Errorf("không có nhãn %q", r)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func links(in []TaskLink) []tasks.Link {
	out := make([]tasks.Link, len(in))
	for i, l := range in {
		out[i] = tasks.Link(l)
	}
	return out
}

func (e *taskEdit) one(o TaskOp) error {
	switch {
	case o.AddColumn != nil, o.UpdateColumn != nil, o.MoveColumn != nil, o.DeleteColumn != "":
		return e.column(o)
	case o.AddCard != nil, o.UpdateCard != nil, o.MoveCard != nil, o.DeleteCard != "":
		return e.cardOp(o)
	case o.AddLabel != nil, o.UpdateLabel != nil, o.DeleteLabel != "":
		return e.label(o)
	case o.Comment != nil:
		if _, err := e.card(o.Comment.Card); err != nil {
			return err
		}
		return e.comment(o.Comment.Card, "", o.Comment.Text)
	case o.Reply != nil:
		card, ok := e.threads[o.Reply.Thread]
		if !ok {
			return fmt.Errorf("không có chuỗi bình luận %q", o.Reply.Thread)
		}
		return e.comment(card, o.Reply.Thread, o.Reply.Text)
	case o.Resolve != "":
		if _, ok := e.threads[o.Resolve]; !ok {
			return fmt.Errorf("không có chuỗi bình luận %q", o.Resolve)
		}
		e.comments = append(e.comments, live.Op{Op: "patch", Coll: "comments", ID: o.Resolve, Fields: map[string]json.RawMessage{"resolved": json.RawMessage("1")}})
		return nil
	}
	return errors.New("mỗi thao tác cần đúng một trường")
}

func doneFlag(b *bool) *int {
	if b == nil {
		return nil
	}
	v := 0
	if *b {
		v = 1
	}
	return &v
}

func (e *taskEdit) column(o TaskOp) error {
	switch {
	case o.AddColumn != nil:
		c := tasks.Column{ID: e.ids(), Title: o.AddColumn.Title, Color: o.AddColumn.Color, Done: doneFlag(o.AddColumn.Done)}
		e.made = append(e.made, c.ID)
		return e.placeColumn(c, o.AddColumn.After, o.AddColumn.First)
	case o.UpdateColumn != nil:
		i, err := e.colIndex(o.UpdateColumn.ID)
		if err != nil {
			return err
		}
		c := e.cols[i]
		c.Title, c.Color = derefOr(o.UpdateColumn.Title, c.Title), derefOr(o.UpdateColumn.Color, c.Color)
		if o.UpdateColumn.Done != nil {
			c.Done = doneFlag(o.UpdateColumn.Done)
		}
		e.cols[i] = c
		e.touch("columns", c.ID, c)
	case o.MoveColumn != nil:
		i, err := e.colIndex(o.MoveColumn.ID)
		if err != nil {
			return err
		}
		return e.placeColumn(e.cols[i], o.MoveColumn.After, o.MoveColumn.First)
	default:
		i, err := e.colIndex(o.DeleteColumn)
		if err != nil {
			return err
		}
		if len(e.columnCards(o.DeleteColumn)) > 0 {
			return errors.New("cột còn thẻ — hãy chuyển hoặc xoá thẻ trước")
		}
		e.cols = slices.Delete(e.cols, i, i+1)
		e.remove("columns", o.DeleteColumn)
	}
	return nil
}

func (e *taskEdit) cardOp(o TaskOp) error {
	switch {
	case o.AddCard != nil:
		in := o.AddCard
		if _, err := e.colIndex(in.Column); err != nil {
			return err
		}
		c := tasks.Card{ID: e.ids(), Column: in.Column, Title: in.Title, Desc: doc.ParseInline(in.Desc), Due: in.Due, Links: links(in.Links),
			Start: in.Start, Milestone: flag(in.Milestone), Recur: in.Recur, Estimate: in.Estimate}
		var err error
		if c.Deps, err = e.depIDs(in.Deps); err != nil {
			return err
		}
		if c.Assignees, err = e.assignees(in.Assignees); err != nil {
			return err
		}
		if c.Labels, err = e.labelIDs(in.Labels); err != nil {
			return err
		}
		for _, t := range in.Checklist {
			c.Checklist = append(c.Checklist, tasks.Check{T: t})
		}
		e.made = append(e.made, c.ID)
		return e.placeCard(c, in.After, in.First)
	case o.UpdateCard != nil:
		return e.updateCard(*o.UpdateCard)
	case o.MoveCard != nil:
		c, err := e.card(o.MoveCard.ID)
		if err != nil {
			return err
		}
		if o.MoveCard.Column != "" {
			if _, err := e.colIndex(o.MoveCard.Column); err != nil {
				return err
			}
			c.Column = o.MoveCard.Column
		}
		return e.placeCard(c, o.MoveCard.After, o.MoveCard.First)
	}
	if _, err := e.card(o.DeleteCard); err != nil {
		return err
	}
	delete(e.cards, o.DeleteCard)
	e.remove("cards", o.DeleteCard)
	for id, c := range e.cards {
		if slices.Contains(c.Deps, o.DeleteCard) {
			c.Deps = slices.DeleteFunc(c.Deps, func(d string) bool { return d == o.DeleteCard })
			e.cards[id] = c
			e.touch("cards", id, c)
		}
	}
	return nil
}

func (e *taskEdit) depIDs(refs []string) ([]string, error) {
	var out []string
	for _, r := range refs {
		id := r
		if _, ok := e.cards[r]; !ok {
			id = ""
			for _, c := range e.cards {
				if strings.EqualFold(c.Title, r) {
					id = c.ID
				}
			}
		}
		if id == "" {
			return nil, fmt.Errorf("không có thẻ %q để phụ thuộc", r)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (e *taskEdit) updateCard(up TaskCardUpdate) error {
	c, err := e.card(up.ID)
	if err != nil {
		return err
	}
	c.Title, c.Due = derefOr(up.Title, c.Title), derefOr(up.Due, c.Due)
	if up.Desc != nil {
		c.Desc = doc.ParseInline(*up.Desc)
	}
	if up.Assignees != nil {
		if c.Assignees, err = e.assignees(up.Assignees); err != nil {
			return err
		}
	}
	if up.Labels != nil {
		if c.Labels, err = e.labelIDs(up.Labels); err != nil {
			return err
		}
	}
	if up.Checklist != nil {
		c.Checklist = nil
		for _, it := range up.Checklist {
			c.Checklist = append(c.Checklist, tasks.Check{T: it.Text, Done: flag(it.Done)})
		}
	}
	if up.Links != nil {
		c.Links = links(up.Links)
	}
	c.Start, c.Estimate = derefOr(up.Start, c.Start), derefOr(up.Estimate, c.Estimate)
	if up.Deps != nil {
		if c.Deps, err = e.depIDs(up.Deps); err != nil {
			return err
		}
	}
	if up.Milestone != nil {
		c.Milestone = flag(*up.Milestone)
	}
	if up.Recur != nil {
		if old := c.Recur; old != nil && up.Recur.Every == "monthly" && up.Recur.Day == 0 && up.Recur.Anchor == 0 {
			up.Recur.Anchor = old.Anchor
		}
		c.Recur = up.Recur
		if up.Recur.Every == "" {
			c.Recur = nil
		}
	}
	e.cards[c.ID] = c
	e.touch("cards", c.ID, c)
	return nil
}

func (e *taskEdit) label(o TaskOp) error {
	switch {
	case o.AddLabel != nil:
		l := tasks.Label{ID: e.ids(), Name: o.AddLabel.Name, Color: o.AddLabel.Color}
		e.labels[l.ID] = l
		e.made = append(e.made, l.ID)
		e.touch("labels", l.ID, l)
		return nil
	case o.UpdateLabel != nil:
		l, ok := e.labels[o.UpdateLabel.ID]
		if !ok {
			return fmt.Errorf("không có nhãn %q", o.UpdateLabel.ID)
		}
		l.Name, l.Color = derefOr(o.UpdateLabel.Name, l.Name), derefOr(o.UpdateLabel.Color, l.Color)
		e.labels[l.ID] = l
		e.touch("labels", l.ID, l)
		return nil
	}
	if _, ok := e.labels[o.DeleteLabel]; !ok {
		return fmt.Errorf("không có nhãn %q", o.DeleteLabel)
	}
	delete(e.labels, o.DeleteLabel)
	e.remove("labels", o.DeleteLabel)
	for id, c := range e.cards {
		if slices.Contains(c.Labels, o.DeleteLabel) {
			c.Labels = slices.DeleteFunc(c.Labels, func(l string) bool { return l == o.DeleteLabel })
			e.cards[id] = c
			e.touch("cards", id, c)
		}
	}
	return nil
}

func (e *taskEdit) comment(card, parent, text string) error {
	c := map[string]any{"card": card, "text": text, "by": "", "uid": 0, "at": 0}
	if parent != "" {
		c["parent"] = parent
	}
	data, err := doc.Marshal(c)
	if err != nil {
		return err
	}
	id := e.ids()
	e.made = append(e.made, id)
	e.comments = append(e.comments, live.Op{Op: "set", Coll: "comments", ID: id, Data: data})
	return nil
}

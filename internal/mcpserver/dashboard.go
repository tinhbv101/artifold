package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const maxDashboardOps = 100

const dashboardReadDesc = "Read a dashboard page: its cards (id, type kpi|chart|table|text, grid position x, y, w, h on 12 columns, title," +
	" source, text as inline markdown) in reading order, whether the owner shows its data on the public link, and data: each bound card's" +
	" numbers computed now with your own access ({value} for kpi, {labels, series:[{name, values}]} for chart, {head, rows, more} for table," +
	" plus the source page's title, {denied: true} when you cannot view the source, {error} when the range, view or column no longer fits)." +
	" Any member who can view the page may read."

const dashboardWriteDesc = "Change a dashboard page (edit access needed); people watching see it at once. Ops run in order and atomically:" +
	" {add_card:{type, x?, y?, w?, h?, title?, text?, source?}} (no position: full-width text or a 4/6-column card below the last one)," +
	" {update_card:{id, x?, y?, w?, h?, title?, text?, source?, clear_source?: true}} (a given source replaces the old one), {delete_card:id}," +
	" {settings:{public_data: bool}} (owner only: show computed numbers on the public link and thumbnail, read with the owner's access;" +
	" a card shows there only if the member who last set its source can view it too; off by default, public viewers then see titles only)." +
	" Ask the user before binding a source (source in add_card or update_card) and before turning public_data on: name the source pages, and say that" +
	" with public data on anyone with the public link sees numbers from them. When the page is already public through its link or a published site and the write would show" +
	" data of new source pages, the first call answers needs confirm and names them; call again with that confirm once the user agrees." +
	" Grid: x 0–11, w 1–12 with x+w ≤ 12, y ≥ 0, h 1–24. text is inline markdown (**bold**, *italic*, `code`, [link](https://…)) for text cards." +
	" source: {page: sheet or database page id, kind: sheet|db, range: \"A1:C10\" or \"Tab!A1:C10\" (sheet), view: view id from db_read (db; omit for all rows)," +
	" agg: sum|avg|count|min|max (kpi only), col: column letter (sheet) or property id or \"title\" (db) that agg reads — none: every cell (sheet) or a row count (db)," +
	" chart: bar|line|pie (chart only), label: category column, series: up to 8 value columns}." +
	" A sheet card keeps its cells when rows, columns or tabs around them change, and dashboard_read gives their addresses of now." +
	" Sheet ranges: first column = labels and first row = headers for charts when the range has several columns; first row = table head."

type DashboardReadIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type DashboardCardOut struct {
	ID     string            `json:"id"`
	Type   string            `json:"type"`
	X      int               `json:"x"`
	Y      int               `json:"y"`
	W      int               `json:"w"`
	H      int               `json:"h"`
	Title  string            `json:"title,omitempty"`
	Text   string            `json:"text,omitempty" jsonschema:"text cards: inline markdown"`
	Source *dashboard.Source `json:"source,omitempty"`
}

type DashboardReadOut struct {
	Title         string                      `json:"title"`
	Seq           int64                       `json:"seq" jsonschema:"dashboard version; pass as if_seq to dashboard_write"`
	EditorsOnline []string                    `json:"editors_online"`
	PublicData    bool                        `json:"public_data"`
	Cards         []DashboardCardOut          `json:"cards"`
	Data          map[string]dashboard.Result `json:"data" jsonschema:"computed data by card id, read with your access"`
}

type DashboardCardIn struct {
	Type   string            `json:"type,omitempty" jsonschema:"kpi, chart, table or text (needed to add)"`
	X      *int              `json:"x,omitempty"`
	Y      *int              `json:"y,omitempty"`
	W      *int              `json:"w,omitempty"`
	H      *int              `json:"h,omitempty"`
	Title  *string           `json:"title,omitempty"`
	Text   *string           `json:"text,omitempty" jsonschema:"text cards: inline markdown"`
	Source *dashboard.Source `json:"source,omitempty"`
}

type DashboardCardUpdate struct {
	ID string `json:"id"`
	DashboardCardIn
	ClearSource bool `json:"clear_source,omitempty"`
}

type DashboardSettingsIn struct {
	PublicData *bool `json:"public_data,omitempty"`
}

type DashboardOp struct {
	AddCard    *DashboardCardIn     `json:"add_card,omitempty"`
	UpdateCard *DashboardCardUpdate `json:"update_card,omitempty"`
	DeleteCard string               `json:"delete_card,omitempty"`
	Settings   *DashboardSettingsIn `json:"settings,omitempty"`
}

type DashboardWriteIn struct {
	ID      string        `json:"id" jsonschema:"page id"`
	IfSeq   *int64        `json:"if_seq,omitempty" jsonschema:"refuse when the dashboard changed after this seq (from dashboard_read)"`
	Ops     []DashboardOp `json:"ops"`
	Confirm string        `json:"confirm,omitempty" jsonschema:"only after a needs confirm answer and the user's yes: the value it gave"`
}

type DashboardWriteOut struct {
	Seq int64    `json:"seq"`
	IDs []string `json:"ids" jsonschema:"ids of the cards this call added, in op order"`
}

func (h *handler) addDashboardTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "dashboard_read", Description: dashboardReadDesc}, h.dashboardRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "dashboard_write", Description: dashboardWriteDesc}, h.dashboardWrite)
}

func (h *handler) dashboardRead(ctx context.Context, req *mcp.CallToolRequest, in DashboardReadIn) (*mcp.CallToolResult, DashboardReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DashboardReadOut{}, toolErr("dashboard_read", err)
	}
	v, err := h.boards.View(ctx, u.ID, in.ID, dashboard.Kind.Name)
	if err != nil {
		return nil, DashboardReadOut{}, liveErr("dashboard_read", dashboard.Kind.Name, err)
	}
	d := dashboard.Load(v.Records)
	out := DashboardReadOut{Title: v.Page.Title, Seq: v.Seq, EditorsOnline: []string{}, PublicData: d.Public, Cards: []DashboardCardOut{}}
	for _, a := range v.Online {
		out.EditorsOnline = append(out.EditorsOnline, a.Name)
	}
	for _, c := range d.Cards {
		out.Cards = append(out.Cards, DashboardCardOut{ID: c.ID, Type: c.Type, X: c.X, Y: c.Y, W: c.W, H: c.H, Title: c.Title, Text: doc.Inline(c.Body), Source: c.Source})
	}
	release, err := sheet.AcquireRead(ctx)
	if err != nil {
		return nil, DashboardReadOut{}, toolErr("dashboard_read", err)
	}
	defer release()
	out.Data = dashboard.Compute(ctx, dashboard.MemberReader(ctx, h.boards, u.ID), d, nil)
	for i, c := range out.Cards {
		out.Cards[i].Source = readable(c.Source, out.Data[c.ID])
	}
	return nil, out, nil
}

// readable is a card's source as its reader should see it: the addresses of now, or the stored source with its pin when those are not
// known, so that writing it back changes nothing.
func readable(s *dashboard.Source, r dashboard.Result) *dashboard.Source {
	if s != nil && r.Meta != nil && r.Meta.Now != nil {
		return r.Meta.Now
	}
	return s
}

func (h *handler) dashboardWrite(ctx context.Context, req *mcp.CallToolRequest, in DashboardWriteIn) (*mcp.CallToolResult, DashboardWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, DashboardWriteOut{}, toolErr("dashboard_write", err)
	}
	if len(in.Ops) > maxDashboardOps {
		return nil, DashboardWriteOut{}, fmt.Errorf("tối đa %d thao tác mỗi lần — hãy chia nhỏ", maxDashboardOps)
	}
	ids, err := idGen()
	if err != nil {
		return nil, DashboardWriteOut{}, toolErr("dashboard_write", err)
	}
	if err := dashboard.ConfirmChange(ctx, h.boards, h.svc, u, in.ID, in.Confirm, func(p pages.Page, now []live.Record) (*dashboard.Dashboard, error) {
		e, err := editDash(now, in.Ops, ids)
		if err != nil || e.settings != nil && p.OwnerID != u.ID {
			return nil, nil
		}
		return e.result(now, u.ID), nil
	}); err != nil {
		return nil, DashboardWriteOut{}, liveErr("dashboard_write", dashboard.Kind.Name, err)
	}
	var made []string
	seq, err := h.boards.Update(ctx, u.ID, in.ID, dashboard.Kind.Name, maxDashboardOps+1, func(seq int64, recs []live.Record) ([]live.Op, error) {
		if in.IfSeq != nil && seq > *in.IfSeq {
			return nil, &live.ConflictError{ID: "the dashboard"}
		}
		e, err := editDash(recs, in.Ops, ids)
		if err != nil {
			return nil, err
		}
		made = e.made
		return e.ops()
	})
	if err != nil {
		return nil, DashboardWriteOut{}, liveErr("dashboard_write", dashboard.Kind.Name, err)
	}
	if made == nil {
		made = []string{}
	}
	return nil, DashboardWriteOut{Seq: seq, IDs: made}, nil
}

type dashEdit struct {
	cards    map[string]dashboard.Card
	order    []string
	deleted  []string
	settings *bool
	ids      func() string
	made     []string
}

func editDash(recs []live.Record, ops []DashboardOp, ids func() string) (*dashEdit, error) {
	e := &dashEdit{cards: map[string]dashboard.Card{}, ids: ids}
	for _, c := range dashboard.Load(recs).Cards {
		e.cards[c.ID] = c
	}
	for i, o := range ops {
		if err := e.one(o); err != nil {
			return nil, &live.RefusedError{Reason: fmt.Sprintf("thao tác %d: %v", i+1, err)}
		}
	}
	return e, nil
}

// result is the dashboard after the edit, with uid as the binder of the cards it touched.
func (e *dashEdit) result(now []live.Record, uid int64) *dashboard.Dashboard {
	d := &dashboard.Dashboard{Public: dashboard.Load(now).Public}
	if e.settings != nil {
		d.Public = *e.settings
	}
	for id, c := range e.cards {
		if slices.Contains(e.order, id) {
			c.By = uid
		}
		d.Cards = append(d.Cards, c)
	}
	return d
}

func (e *dashEdit) touch(id string) {
	if !slices.Contains(e.order, id) {
		e.order = append(e.order, id)
	}
}

func (e *dashEdit) one(o DashboardOp) error {
	switch {
	case o.AddCard != nil:
		c, err := e.add(*o.AddCard)
		if err != nil {
			return err
		}
		c.ID = e.ids()
		e.cards[c.ID], e.made = c, append(e.made, c.ID)
		e.touch(c.ID)
	case o.UpdateCard != nil:
		c, ok := e.cards[o.UpdateCard.ID]
		if !ok {
			return fmt.Errorf("không có thẻ %q", o.UpdateCard.ID)
		}
		apply(&c, o.UpdateCard.DashboardCardIn)
		if o.UpdateCard.ClearSource {
			c.Source = nil
		}
		e.cards[c.ID] = c
		e.touch(c.ID)
	case o.DeleteCard != "":
		if _, ok := e.cards[o.DeleteCard]; !ok {
			return fmt.Errorf("không có thẻ %q", o.DeleteCard)
		}
		delete(e.cards, o.DeleteCard)
		e.deleted = append(e.deleted, o.DeleteCard)
	case o.Settings != nil:
		e.settings = o.Settings.PublicData
	default:
		return fmt.Errorf("thao tác trống")
	}
	return nil
}

func (e *dashEdit) add(in DashboardCardIn) (dashboard.Card, error) {
	c := dashboard.Card{Type: in.Type, W: 4, H: 2}
	switch in.Type {
	case "text":
		c.W = 12
	case "chart", "table":
		c.W, c.H = 6, 4
	case "kpi":
	default:
		return c, fmt.Errorf("loại thẻ %q không được hỗ trợ", in.Type)
	}
	for _, o := range e.cards {
		c.Y = max(c.Y, o.Y+o.H)
	}
	apply(&c, in)
	return c, nil
}

func apply(c *dashboard.Card, in DashboardCardIn) {
	if in.Type != "" {
		c.Type = in.Type
	}
	for _, f := range []struct {
		dst *int
		src *int
	}{{&c.X, in.X}, {&c.Y, in.Y}, {&c.W, in.W}, {&c.H, in.H}} {
		if f.src != nil {
			*f.dst = *f.src
		}
	}
	if in.Title != nil {
		c.Title = *in.Title
	}
	if in.Text != nil {
		c.Body = doc.ParseInline(*in.Text)
	}
	if in.Source != nil {
		c.Source = in.Source
	}
}

func (e *dashEdit) ops() ([]live.Op, error) {
	var out []live.Op
	for _, id := range e.order {
		c, ok := e.cards[id]
		if !ok {
			continue
		}
		data, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		out = append(out, live.Op{Op: "set", Coll: "cards", ID: id, Data: data})
	}
	for _, id := range e.deleted {
		out = append(out, live.Op{Op: "delete", Coll: "cards", ID: id})
	}
	if e.settings != nil {
		on := 0
		if *e.settings {
			on = 1
		}
		out = append(out, live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(fmt.Sprintf(`{"public":%d}`, on))})
	}
	return out, nil
}

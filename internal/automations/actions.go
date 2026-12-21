package automations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/webhooks"
)

var (
	errNoCard   = errors.New("không tìm thấy thẻ")
	errNoColumn = errors.New("bảng việc không có cột này")
	errNoLabel  = errors.New("bảng việc không có nhãn này")
	errNoPage   = errors.New("không có trang đích")
)

func clamp(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (s *Service) act(ctx context.Context, u auth.User, r row, ev events.Event, a Action, p map[string]string) error {
	page := cmp.Or(a.PageID, ev.PageID, r.PageID)
	if page == "" && a.Type != ActPostChannel {
		return errNoPage
	}
	if a.Type == ActNotify || a.Type == ActPostChannel {
		for _, id := range []string{cmp.Or(ev.PageID, r.PageID), a.PageID} {
			if id == "" {
				continue
			}
			if err := s.canEdit(ctx, u.ID, id); err != nil {
				return err
			}
		}
	}
	switch a.Type {
	case ActCreateCard:
		return s.createCard(ctx, u.ID, page, a, p)
	case ActMoveCard, ActAddLabel:
		return s.editCard(ctx, u.ID, page, a, p)
	case ActAddTag:
		tags, err := s.pageTags(ctx, page)
		if err != nil {
			return err
		}
		_, err = s.d.Pages.SetTags(ctx, u, page, append(tags, oneLine(render(a.Text, p))))
		return err
	case ActNotify:
		_, err := s.d.Notify.Automation(ctx, page, u.ID, a.Users, oneLine(render(a.Text, p)))
		return err
	case ActPostChannel:
		if err := s.channelAllowed(ctx, u, a.ChannelID); err != nil {
			return err
		}
		return s.d.Channels.Post(ctx, a.ChannelID, render(a.Text, p))
	case ActWebhook:
		data := make(map[string]any, len(p))
		for k, v := range p {
			data[k] = v
		}
		return s.d.Webhooks.SendAutomation(ctx, u.ID, a.WebhookID, events.Event{Type: "automation", PageID: page, ActorID: u.ID, At: s.d.Now(), Data: data})
	}
	return s.appendRow(ctx, u.ID, page, a, p)
}

// canEdit refuses notify and channel actions for an owner who cannot edit the page that triggered them.
func (s *Service) canEdit(ctx context.Context, uid int64, pageID string) error {
	p, err := s.d.Pages.Access(ctx, uid, pageID)
	if err != nil {
		return err
	}
	if p.MyRole < pages.RoleEdit {
		return pages.ErrForbidden
	}
	return nil
}

func (s *Service) pageTags(ctx context.Context, pageID string) ([]string, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT tag FROM page_tags WHERE page_id = ?`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func idGen() func() string {
	prefix, n := "a"+webhooks.NewToken()[:8]+":", 0
	return func() string { n++; return prefix + strconv.Itoa(n) }
}

func pickColumn(cols []tasks.Column, want string) (string, bool) {
	want = strings.TrimSpace(want)
	if len(cols) == 0 {
		return "", false
	}
	if want == "" {
		return cols[0].ID, true
	}
	for _, c := range cols {
		if c.ID == want || strings.EqualFold(strings.TrimSpace(c.Title), want) {
			return c.ID, true
		}
	}
	return "", false
}

func endOf(b *tasks.Board, col string) (string, error) {
	last := ""
	if cards := b.Cards(col); len(cards) > 0 {
		last = cards[len(cards)-1].At
	}
	return sheet.KeyBetween(last, "")
}

func (s *Service) createCard(ctx context.Context, uid int64, page string, a Action, p map[string]string) error {
	title := clamp(oneLine(render(a.Title, p)), tasks.MaxTitleRunes)
	if title == "" {
		title = "Việc từ tự động hoá"
	}
	card := tasks.Card{Title: title}
	if d := strings.TrimSpace(render(a.Text, p)); d != "" {
		card.Desc = []doc.Run{{T: clamp(d, tasks.MaxDescRunes)}}
	}
	ids := idGen()
	_, err := s.d.Live.Update(ctx, uid, page, tasks.Kind.Name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		b := tasks.Load(recs)
		c := card
		col, ok := pickColumn(b.Columns(), render(a.Column, p))
		if !ok {
			return nil, errNoColumn
		}
		at, err := endOf(b, col)
		if err != nil {
			return nil, err
		}
		c.Column, c.At = col, at
		data, err := doc.Marshal(c)
		return []live.Op{{Op: "set", Coll: "cards", ID: ids(), Data: data}}, err
	})
	return err
}

func findCard(b *tasks.Board, id string) (tasks.Card, bool) {
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			if c.ID == id {
				return c, true
			}
		}
	}
	return tasks.Card{}, false
}

func (s *Service) editCard(ctx context.Context, uid int64, page string, a Action, p map[string]string) error {
	cardID := strings.TrimSpace(render(cmp.Or(a.Card, "{{card_id}}"), p))
	_, err := s.d.Live.Update(ctx, uid, page, tasks.Kind.Name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		b := tasks.Load(recs)
		c, ok := findCard(b, cardID)
		if !ok {
			return nil, errNoCard
		}
		fields := map[string]json.RawMessage{}
		if a.Type == ActMoveCard {
			col, ok := pickColumn(b.Columns(), render(a.Column, p))
			if !ok || strings.TrimSpace(render(a.Column, p)) == "" {
				return nil, errNoColumn
			}
			if col == c.Column {
				return nil, nil
			}
			at, err := endOf(b, col)
			if err != nil {
				return nil, err
			}
			fields["column"], _ = json.Marshal(col)
			fields["at"], _ = json.Marshal(at)
		} else {
			name := strings.TrimSpace(render(a.Text, p))
			i := slices.IndexFunc(b.Labels(), func(l tasks.Label) bool { return strings.EqualFold(l.Name, name) || l.ID == name })
			if i < 0 {
				return nil, errNoLabel
			}
			id := b.Labels()[i].ID
			if slices.Contains(c.Labels, id) {
				return nil, nil
			}
			if len(c.Labels) >= tasks.MaxCardLabels {
				return nil, errors.New("thẻ đã đủ nhãn")
			}
			fields["labels"], _ = json.Marshal(append(c.Labels, id))
		}
		return []live.Op{{Op: "patch", Coll: "cards", ID: c.ID, Fields: fields}}, nil
	})
	return err
}

func (s *Service) appendRow(ctx context.Context, uid int64, page string, a Action, p map[string]string) error {
	cells := map[string]string{}
	for _, c := range a.Cells {
		cells[c.Col] = "'" + render(c.Value, p)
	}
	ids := idGen()
	_, err := s.d.Live.Update(ctx, uid, page, sheet.Kind.Name, sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		g := sheet.Load(recs)
		tab, tabName := "", ""
		for _, t := range g.Tabs() {
			if tab == "" || strings.EqualFold(t.Name, a.Tab) {
				tab, tabName = t.ID, t.Name
			}
		}
		if a.Tab != "" && !strings.EqualFold(tabName, a.Tab) {
			return nil, &live.RefusedError{Reason: "không có trang tính " + a.Tab}
		}
		rows, _ := g.Used(tab)
		var ops []sheet.A1Op
		for _, col := range slices.Sorted(maps.Keys(cells)) {
			ops = append(ops, sheet.A1Op{Tab: tabName, Set: col + strconv.Itoa(rows+1), Input: cells[col]})
		}
		return sheet.Expand(g, ops, ids)
	})
	return err
}

package webhooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const defaultCardTitle = "Việc từ webhook"

type hookRow struct {
	Incoming
	owner int64
}

func reply(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]any{"error": msg})
}

// ServeIncoming answers POST /hooks/in/{token}: the IP limit runs before the token lookup, so tokens cannot be guessed fast.
func (s *Service) ServeIncoming(w http.ResponseWriter, r *http.Request) {
	if !s.perIP.Allow(ratelimit.ClientIP(r)) {
		fail(w, http.StatusTooManyRequests, "Quá nhiều yêu cầu, hãy thử lại sau")
		return
	}
	tok := r.PathValue("token")
	if !validToken(tok) {
		fail(w, http.StatusNotFound, "Không có webhook này")
		return
	}
	ctx := r.Context()
	in, owner, err := scanIncoming(s.d.DB.QueryRowContext(ctx, incomingSelect+`WHERE h.token_hash = ?`, HashToken(tok)))
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusNotFound, "Không có webhook này")
		return
	}
	if err != nil {
		log.Printf("webhook in: %v", err)
		fail(w, http.StatusInternalServerError, "Lỗi máy chủ")
		return
	}
	h := hookRow{in, owner}
	if !s.perToken.Allow(HashToken(tok)) {
		fail(w, http.StatusTooManyRequests, "Webhook này nhận quá nhiều yêu cầu, hãy thử lại sau")
		return
	}
	status, msg, seq := s.receive(ctx, h, r.Body)
	if err := s.logDelivery(context.WithoutCancel(ctx), "in", h.ID, "in", status, status == http.StatusOK, 1, msg); err != nil {
		log.Printf("webhook in log %d: %v", h.ID, err)
	}
	if status != http.StatusOK {
		fail(w, status, msg)
		return
	}
	reply(w, status, map[string]any{"ok": true, "seq": seq})
}

func (s *Service) receive(ctx context.Context, h hookRow, body io.Reader) (int, string, int64) {
	if h.Paused != "" {
		return http.StatusForbidden, "Webhook đang tạm dừng: " + h.Paused, 0
	}
	b, err := io.ReadAll(io.LimitReader(body, MaxPayloadBytes+1))
	if err != nil {
		return http.StatusBadRequest, "Không đọc được nội dung", 0
	}
	if len(b) > MaxPayloadBytes {
		return http.StatusRequestEntityTooLarge, "Nội dung vượt 64 KB", 0
	}
	payload, err := decodePayload(b)
	if err != nil {
		return http.StatusBadRequest, "Nội dung không phải JSON hợp lệ", 0
	}
	_, why, err := s.editable(ctx, h.owner, h.PageID, h.Target)
	if err == nil && why != "" {
		err = s.pause(ctx, h.ID, why)
		if err == nil {
			return http.StatusForbidden, why + "; webhook đã tạm dừng", 0
		}
	}
	if err != nil {
		log.Printf("webhook in %d: %v", h.ID, err)
		return http.StatusInternalServerError, "Lỗi máy chủ", 0
	}
	var seq int64
	note := ""
	if h.Target == TargetSheet {
		seq, err = s.appendRow(ctx, h, payload)
	} else {
		seq, note, err = s.createCard(ctx, h, payload)
	}
	return s.writeResult(ctx, h, seq, note, err)
}

func (s *Service) writeResult(ctx context.Context, h hookRow, seq int64, note string, err error) (int, string, int64) {
	var refused *live.RefusedError
	switch {
	case err == nil:
		return http.StatusOK, strings.TrimSpace("Đã ghi. " + note), seq
	case errors.Is(err, pages.ErrForbidden), errors.Is(err, pages.ErrNotFound):
		why := "Người tạo không còn quyền sửa trang đích"
		if perr := s.pause(ctx, h.ID, why); perr != nil {
			log.Printf("webhook in %d pause: %v", h.ID, perr)
		}
		return http.StatusForbidden, why + "; webhook đã tạm dừng", 0
	case errors.Is(err, live.ErrRate):
		return http.StatusTooManyRequests, err.Error(), 0
	case errors.Is(err, pages.ErrLocked):
		return http.StatusLocked, "Trang đã chốt nên không nhận dữ liệu; gửi lại sau khi trang được mở chốt", 0
	case errors.As(err, &refused):
		return http.StatusBadRequest, "Trang từ chối: " + refused.Reason, 0
	case errors.Is(err, live.ErrLimit), errors.Is(err, sheet.ErrTooMany), errors.Is(err, errNoColumn):
		return http.StatusBadRequest, err.Error(), 0
	}
	log.Printf("webhook in %d write: %v", h.ID, err)
	return http.StatusInternalServerError, "Lỗi máy chủ", 0
}

func idGen() func() string {
	prefix, n := "w"+NewToken()[:8]+":", 0
	return func() string { n++; return prefix + strconv.Itoa(n) }
}

func (s *Service) appendRow(ctx context.Context, h hookRow, payload any) (int64, error) {
	cells := sheetCells(h.Mapping, payload)
	if len(cells) == 0 {
		return 0, nil
	}
	ids := idGen()
	return s.d.Live.Update(ctx, h.owner, h.PageID, sheet.Kind.Name, sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		g := sheet.Load(recs)
		tab, tabName := "", ""
		for _, t := range g.Tabs() {
			if tab == "" || strings.EqualFold(t.Name, h.Mapping.Tab) {
				tab, tabName = t.ID, t.Name
			}
		}
		if h.Mapping.Tab != "" && !strings.EqualFold(tabName, h.Mapping.Tab) {
			return nil, &live.RefusedError{Reason: "không có trang tính " + h.Mapping.Tab}
		}
		rows, _ := g.Used(tab)
		var ops []sheet.A1Op
		for _, col := range slices.Sorted(maps.Keys(cells)) {
			ops = append(ops, sheet.A1Op{Tab: tabName, Set: col + strconv.Itoa(rows+1), Input: cells[col]})
		}
		return sheet.Expand(g, ops, ids)
	})
}

var errNoColumn = errors.New("bảng việc không có cột này")

func clampRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func (s *Service) createCard(ctx context.Context, h hookRow, payload any) (int64, string, error) {
	m := h.Mapping
	title, _ := lookupText(payload, m.Title)
	title = clampRunes(strings.TrimSpace(strings.Join(strings.Fields(title), " ")), tasks.MaxTitleRunes)
	if title == "" {
		title = defaultCardTitle
	}
	card := tasks.Card{Title: title}
	if m.Desc != "" {
		if d, ok := lookupText(payload, m.Desc); ok && strings.TrimSpace(d) != "" {
			card.Desc = []doc.Run{{T: clampRunes(d, tasks.MaxDescRunes)}}
		}
	}
	if m.Due != "" {
		if d, ok := lookupText(payload, m.Due); ok {
			card.Due = dueDate(d)
		}
	}
	skipped := 0
	for _, email := range lookupList(payload, m.Assignee) {
		u, err := s.d.Users.UserByEmail(ctx, email)
		if err == nil {
			if _, err = s.d.Pages.Access(ctx, u.ID, h.PageID); err == nil && len(card.Assignees) < tasks.MaxAssignees && !slices.Contains(card.Assignees, u.ID) {
				card.Assignees = append(card.Assignees, u.ID)
				continue
			}
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, pages.ErrNotFound) {
			return 0, "", err
		}
		skipped++
	}
	note := ""
	if skipped > 0 {
		note = "Bỏ qua " + strconv.Itoa(skipped) + " người được giao không xem được trang."
	}
	labels := lookupList(payload, m.Labels)
	ids := idGen()
	seq, err := s.d.Live.Update(ctx, h.owner, h.PageID, tasks.Kind.Name, 2, func(_ int64, recs []live.Record) ([]live.Op, error) {
		b := tasks.Load(recs)
		c := card
		col, ok := pickColumn(b.Columns(), m.Column)
		if !ok {
			return nil, errNoColumn
		}
		c.Column = col
		last := ""
		if cards := b.Cards(col); len(cards) > 0 {
			last = cards[len(cards)-1].At
		}
		at, err := sheet.KeyBetween(last, "")
		if err != nil {
			return nil, err
		}
		c.At = at
		for _, name := range labels {
			for _, l := range b.Labels() {
				if (strings.EqualFold(l.Name, name) || l.ID == name) && !slices.Contains(c.Labels, l.ID) && len(c.Labels) < tasks.MaxCardLabels {
					c.Labels = append(c.Labels, l.ID)
				}
			}
		}
		data, err := doc.Marshal(c)
		if err != nil {
			return nil, err
		}
		return []live.Op{{Op: "set", Coll: "cards", ID: ids(), Data: data}}, nil
	})
	return seq, note, err
}

func pickColumn(cols []tasks.Column, want string) (string, bool) {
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

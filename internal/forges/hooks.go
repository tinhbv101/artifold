package forges

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
	"teampages/internal/webhooks"
)

const (
	hookIPPerMinute = 120
	maxHookBody     = 1 << 20
	maxHooksPerUser = 20
)

var hookTokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Hook moves a board's cards to a column when GitHub or GitLab reports that a linked item merged; it acts as its creator.
type Hook struct {
	ID          int64     `json:"id"`
	PageID      string    `json:"page_id"`
	PageTitle   string    `json:"page_title"`
	Column      string    `json:"column"`
	ColumnTitle string    `json:"column_title"`
	Paused      string    `json:"paused,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// NoAccessTitle stands in for the title of a board the hook's creator can no longer view.
const NoAccessTitle = "(trang bạn không còn xem được)"

// HookURL is the address to paste into the forge's webhook settings.
func (s *Service) HookURL(token string) string {
	return strings.TrimRight(s.d.AppOrigin, "/") + "/hooks/forge/" + token
}

func (s *Service) column(ctx context.Context, uid int64, pageID, want string) (tasks.Column, pages.Page, error) {
	v, err := s.d.Live.View(ctx, uid, pageID, tasks.Kind.Name)
	if err != nil {
		return tasks.Column{}, pages.Page{}, err
	}
	if v.Page.MyRole < pages.RoleEdit {
		return tasks.Column{}, v.Page, pages.ErrForbidden
	}
	want = strings.TrimSpace(want)
	for _, c := range tasks.Load(v.Records).Columns() {
		if c.ID == want || strings.EqualFold(strings.TrimSpace(c.Title), want) {
			return c, v.Page, nil
		}
	}
	return tasks.Column{}, v.Page, invalid("bảng việc không có cột %q", want)
}

// CreateHook adds a forge webhook to a board u can edit and returns its secret address and signing secret once.
func (s *Service) CreateHook(ctx context.Context, u auth.User, pageID, column string) (Hook, string, string, error) {
	col, p, err := s.column(ctx, u.ID, pageID, column)
	if err != nil {
		return Hook{}, "", "", err
	}
	var n int
	if err := s.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM forge_hooks WHERE creator_id = ?`, u.ID).Scan(&n); err != nil {
		return Hook{}, "", "", err
	}
	if n >= maxHooksPerUser {
		return Hook{}, "", "", invalid("mỗi người tạo tối đa %d webhook GitHub/GitLab", maxHooksPerUser)
	}
	tok, secret := webhooks.NewToken(), "fhsec_"+webhooks.NewToken()
	sealed, err := s.d.Sealer.Seal(u.ID, []byte(secret))
	if err != nil {
		return Hook{}, "", "", err
	}
	h := Hook{PageID: p.ID, PageTitle: p.Title, Column: col.ID, ColumnTitle: col.Title, CreatedAt: time.Unix(s.d.Now().Unix(), 0).UTC()}
	err = s.d.DB.QueryRowContext(ctx, `INSERT INTO forge_hooks(page_id, creator_id, token_hash, secret, column_id, created_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		p.ID, u.ID, webhooks.HashToken(tok), sealed, col.ID, h.CreatedAt.Unix()).Scan(&h.ID)
	return h, tok, secret, err
}

type hookRow struct {
	Hook
	creator int64
	sealed  []byte
}

const hookSelect = `SELECT h.id, h.page_id, COALESCE(p.title, ''), h.column_id, h.paused, h.created_at, h.creator_id, h.secret
	FROM forge_hooks h LEFT JOIN pages p ON p.id = h.page_id `

func scanHook(sc interface{ Scan(...any) error }) (hookRow, error) {
	var h hookRow
	var at int64
	err := sc.Scan(&h.ID, &h.PageID, &h.PageTitle, &h.Column, &h.Paused, &at, &h.creator, &h.sealed)
	h.CreatedAt = time.Unix(at, 0).UTC()
	return h, err
}

func (s *Service) Hooks(ctx context.Context, uid int64) ([]Hook, error) {
	rows, err := s.d.DB.QueryContext(ctx, hookSelect+`WHERE h.creator_id = ? ORDER BY h.id`, uid)
	if err != nil {
		return nil, err
	}
	out := []Hook{}
	for rows.Next() {
		h, err := scanHook(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, h.Hook)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, h := range out {
		out[i].ColumnTitle = h.Column
		if _, err := s.d.Pages.Access(ctx, uid, h.PageID); errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
			out[i].PageTitle, out[i].ColumnTitle = NoAccessTitle, ""
			continue
		} else if err != nil {
			return nil, err
		}
		if _, recs, err := s.d.Snapshot(ctx, h.PageID); err == nil {
			for _, c := range tasks.Load(recs).Columns() {
				if c.ID == h.Column {
					out[i].ColumnTitle = c.Title
				}
			}
		}
	}
	return out, nil
}

func (s *Service) DeleteHook(ctx context.Context, uid, id int64) error {
	res, err := s.d.DB.ExecContext(ctx, `DELETE FROM forge_hooks WHERE id = ? AND creator_id = ?`, id, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	return nil
}

// ResumeHook clears a pause once the creator can edit the board and its column still exists.
func (s *Service) ResumeHook(ctx context.Context, u auth.User, id int64) error {
	h, err := scanHook(s.d.DB.QueryRowContext(ctx, hookSelect+`WHERE h.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && h.creator != u.ID) {
		return pages.ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, _, err := s.column(ctx, u.ID, h.PageID, h.Column); err != nil {
		return err
	}
	_, err = s.d.DB.ExecContext(ctx, `UPDATE forge_hooks SET paused = '' WHERE id = ?`, id)
	return err
}

func reply(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// verify checks GitHub's X-Hub-Signature-256 HMAC or GitLab's X-Gitlab-Token in constant time, before the body is parsed.
func verify(r *http.Request, secret, body []byte) bool {
	if sig := r.Header.Get("X-Hub-Signature-256"); sig != "" {
		got, err := hex.DecodeString(strings.TrimPrefix(sig, "sha256="))
		if err != nil || !strings.HasPrefix(sig, "sha256=") {
			return false
		}
		m := hmac.New(sha256.New, secret)
		m.Write(body)
		return hmac.Equal(got, m.Sum(nil))
	}
	if tok := r.Header.Get("X-Gitlab-Token"); tok != "" {
		return subtle.ConstantTimeCompare([]byte(tok), secret) == 1
	}
	return false
}

// mergedURL reads the merged item's address from a GitHub pull_request or GitLab merge request event; "" for anything else.
func mergedURL(r *http.Request, body []byte) string {
	var ev struct {
		Action      string `json:"action"`
		PullRequest struct {
			Merged  bool   `json:"merged"`
			HTMLURL string `json:"html_url"`
		} `json:"pull_request"`
		ObjectKind string `json:"object_kind"`
		Attrs      struct {
			Action string `json:"action"`
			URL    string `json:"url"`
		} `json:"object_attributes"`
	}
	if json.Unmarshal(body, &ev) != nil {
		return ""
	}
	if r.Header.Get("X-GitHub-Event") == "pull_request" && ev.Action == "closed" && ev.PullRequest.Merged {
		return ev.PullRequest.HTMLURL
	}
	if ev.ObjectKind == "merge_request" && ev.Attrs.Action == "merge" {
		return ev.Attrs.URL
	}
	return ""
}

// ServeHook answers POST /hooks/forge/{token}.
func (s *Service) ServeHook(w http.ResponseWriter, r *http.Request) {
	if !s.perIP.Allow(ratelimit.ClientIP(r)) {
		reply(w, http.StatusTooManyRequests, map[string]any{"error": "Quá nhiều yêu cầu"})
		return
	}
	tok := r.PathValue("token")
	h, err := scanHook(s.d.DB.QueryRowContext(r.Context(), hookSelect+`WHERE h.token_hash = ?`, webhooks.HashToken(tok)))
	if !hookTokenRe.MatchString(tok) || errors.Is(err, sql.ErrNoRows) {
		reply(w, http.StatusNotFound, map[string]any{"error": "Không có webhook này"})
		return
	}
	if err != nil {
		log.Printf("forge hook: %v", err)
		reply(w, http.StatusInternalServerError, map[string]any{"error": "Lỗi máy chủ"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	if err != nil {
		reply(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "Nội dung quá lớn"})
		return
	}
	secret, err := s.d.Sealer.Open(h.creator, h.sealed)
	if err != nil || !verify(r, secret, body) {
		reply(w, http.StatusUnauthorized, map[string]any{"error": "Chữ ký không hợp lệ"})
		return
	}
	if h.Paused != "" {
		reply(w, http.StatusForbidden, map[string]any{"error": "Webhook đang tạm dừng: " + h.Paused})
		return
	}
	l, ok := ParseLink(mergedURL(r, body))
	if !ok {
		reply(w, http.StatusOK, map[string]any{"ok": true, "moved": 0})
		return
	}
	moved, err := s.moveMerged(r.Context(), h, l)
	if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
		why := "người tạo không còn quyền sửa bảng việc"
		if _, perr := s.d.DB.ExecContext(r.Context(), `UPDATE forge_hooks SET paused = ? WHERE id = ?`, why, h.ID); perr != nil {
			log.Printf("forge hook %d pause: %v", h.ID, perr)
		}
		reply(w, http.StatusForbidden, map[string]any{"error": why + "; webhook đã tạm dừng"})
		return
	}
	if errors.Is(err, pages.ErrLocked) {
		log.Printf("forge hook %d: %v", h.ID, err)
		reply(w, http.StatusOK, map[string]any{"ok": true, "moved": 0, "error": "Bảng việc đã chốt nên không thẻ nào được chuyển"})
		return
	}
	if err != nil {
		log.Printf("forge hook %d: %v", h.ID, err)
		reply(w, http.StatusInternalServerError, map[string]any{"error": "Lỗi máy chủ"})
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true, "moved": moved})
}

// moveMerged moves every card linking l to the hook's column as the hook's creator and marks l merged in the statuses members already fetched and in the creator's.
func (s *Service) moveMerged(ctx context.Context, h hookRow, l Link) (int, error) {
	moved, linked := 0, false
	_, err := s.d.Live.Update(ctx, h.creator, h.PageID, tasks.Kind.Name, tasks.MaxRecords, func(_ int64, recs []live.Record) ([]live.Op, error) {
		moved, linked = 0, false
		b := tasks.Load(recs)
		if !slices.ContainsFunc(b.Columns(), func(c tasks.Column) bool { return c.ID == h.Column }) {
			return nil, nil
		}
		last := ""
		if cards := b.Cards(h.Column); len(cards) > 0 {
			last = cards[len(cards)-1].At
		}
		var ops []live.Op
		for _, col := range b.Columns() {
			for _, c := range b.Cards(col.ID) {
				if !slices.ContainsFunc(c.Links, func(x tasks.Link) bool { p, ok := ParseLink(x.URL); return ok && p.URL == l.URL }) {
					continue
				}
				linked = true
				if col.ID == h.Column {
					continue
				}
				at, err := sheet.KeyBetween(last, "")
				if err != nil {
					return nil, err
				}
				last = at
				colJSON, _ := json.Marshal(h.Column)
				atJSON, _ := json.Marshal(at)
				ops = append(ops, live.Op{Op: "patch", Coll: "cards", ID: c.ID, Fields: map[string]json.RawMessage{"column": colJSON, "at": atJSON}})
			}
		}
		moved = len(ops)
		return ops, nil
	})
	if err != nil || !linked {
		return 0, err
	}
	now := s.d.Now().Unix()
	if _, err := s.d.DB.ExecContext(ctx, `UPDATE forge_status SET state = 'merged', fetched_at = ? WHERE page_id = ? AND url = ?`, now, h.PageID, l.URL); err != nil {
		return moved, err
	}
	_, err = s.d.DB.ExecContext(ctx, `INSERT INTO forge_status(page_id, user_id, url, state, ci, approvals, title, error, fetched_at) VALUES (?, ?, ?, 'merged', '', 0, '', '', ?)
		ON CONFLICT(page_id, user_id, url) DO NOTHING`, h.PageID, h.creator, l.URL, now)
	return moved, err
}

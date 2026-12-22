package notify

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

const snippetRunes = 140

// Thread is an open comment thread the user started, replied to or was mentioned in; Ref is "t" and the root
// comment id for live pages, "c" and the newest comment id for a plain page's comments, or "f" and an attachment's id.
type Thread struct {
	PageID, PageTitle, Kind, Ref, Snippet string
	Unread                                bool
	UpdatedAt                             time.Time
}

type threadKey struct{ page, root string }

// MyThreads lists userID's open threads newest activity first, only on pages userID can still view.
func (s *Store) MyThreads(ctx context.Context, pv Viewer, userID int64, limit int) ([]Thread, error) {
	live, plain, files, err := s.involved(ctx, userID)
	if err != nil {
		return nil, err
	}
	unread, err := s.unreadRefs(ctx, userID)
	if err != nil {
		return nil, err
	}
	seen := map[string]*pages.Page{}
	viewable := func(id string) (*pages.Page, error) {
		if p, ok := seen[id]; ok {
			return p, nil
		}
		p, err := pv.Access(ctx, userID, id)
		if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
			seen[id] = nil
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		seen[id] = &p
		return &p, nil
	}
	var out []Thread
	for k := range live {
		p, err := viewable(k.page)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		th, open, err := s.liveThread(ctx, k)
		if err != nil {
			return nil, err
		}
		if open {
			th.PageTitle, th.Kind, th.Unread = p.Title, p.LiveKind, unread[k.page+"|"+th.Ref]
			out = append(out, th)
		}
	}
	for id := range plain {
		p, err := viewable(id)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		th, ok, err := s.plainThread(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		th.PageTitle, th.Kind, th.Unread = p.Title, p.LiveKind, unread[id+"|c"]
		out = append(out, th)
	}
	for k := range files {
		p, err := viewable(k.page)
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		th, ok, err := s.fileThread(ctx, k)
		if err != nil {
			return nil, err
		}
		if ok {
			th.PageTitle, th.Kind, th.Unread = p.Title, p.LiveKind, unread[k.page+"|"+th.Ref]
			out = append(out, th)
		}
	}
	slices.SortFunc(out, func(a, b Thread) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.PageID+a.Ref, b.PageID+b.Ref))
	})
	return out[:min(len(out), limit)], nil
}

// involved finds the live threads, plain pages and attachments where userID wrote a comment or is mentioned in one.
func (s *Store) involved(ctx context.Context, userID int64) (live map[threadKey]bool, plain map[string]bool, files map[threadKey]bool, err error) {
	live, plain, files = map[threadKey]bool{}, map[string]bool{}, map[threadKey]bool{}
	me := auth.User{ID: userID}
	if err := s.db.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, userID).Scan(&me.Email); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, err
	}
	local, _, _ := strings.Cut(auth.NormalizeEmail(me.Email), "@")
	rows, err := s.db.QueryContext(ctx, `
		WITH said(page, root, kind, uid, text) AS (
			SELECT r.page_id, COALESCE(NULLIF(json_extract(r.data, '$.parent'), ''), r.id), 't', json_extract(r.data, '$.uid'),
				CASE WHEN COALESCE(json_extract(r.data, '$.gone'), 0) THEN '' ELSE COALESCE(json_extract(r.data, '$.text'), '') END
				FROM live_records r WHERE r.coll = 'comments' AND r.deleted = 0
			UNION ALL SELECT c.page_id, '', 'c', c.user_id, c.body FROM page_comments c
			UNION ALL SELECT a.page_id, CAST(a.id AS TEXT), 'f', c.user_id, c.body FROM attachment_comments c JOIN attachments a ON a.id = c.attachment_id)
		SELECT said.page, said.root, said.kind, said.uid IS ?1, said.text FROM said JOIN pages p ON p.id = said.page AND p.deleted_at IS NULL
		WHERE said.uid IS ?1 OR (?2 <> '@' AND instr(lower(said.text), ?2) > 0) OR instr(said.text, ?3) > 0`, userID, "@"+local, GuestToken(me))
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var page, root, kind, text string
		var mine bool
		if err := rows.Scan(&page, &root, &kind, &mine, &text); err != nil {
			return nil, nil, nil, err
		}
		if !mine && len(Mentions(text, []auth.User{me})) == 0 {
			continue
		}
		switch kind {
		case "t":
			live[threadKey{page, root}] = true
		case "f":
			files[threadKey{page, root}] = true
		default:
			plain[page] = true
		}
	}
	return live, plain, files, rows.Err()
}

func (s *Store) fileThread(ctx context.Context, k threadKey) (Thread, bool, error) {
	var at int64
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body, created_at FROM attachment_comments WHERE attachment_id = ? ORDER BY id DESC LIMIT 1`, k.root).Scan(&body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, false, nil
	}
	return Thread{PageID: k.page, Ref: "f" + k.root, Snippet: snippet(body), UpdatedAt: time.Unix(at, 0).UTC()}, err == nil, err
}

func (s *Store) unreadRefs(ctx context.Context, userID int64) (map[string]bool, error) {
	notes, err := s.List(ctx, userID, 0, maxPerUser)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, n := range notes {
		if n.Read || n.Ref == "" {
			continue
		}
		out[n.PageID+"|"+n.Ref] = true
		if n.Ref[0] == 'c' {
			out[n.PageID+"|c"] = true
		}
	}
	return out, nil
}

func (s *Store) liveThread(ctx context.Context, k threadKey) (Thread, bool, error) {
	var text string
	var closed bool
	var updated int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(json_extract(data, '$.text'), ''),
			COALESCE(json_extract(data, '$.resolved'), 0) OR COALESCE(json_extract(data, '$.gone'), 0),
			(SELECT max(updated_at) FROM live_records c WHERE c.page_id = ?1 AND c.coll = 'comments' AND c.deleted = 0
				AND (c.id = ?2 OR json_extract(c.data, '$.parent') = ?2))
		FROM live_records WHERE page_id = ?1 AND coll = 'comments' AND id = ?2 AND deleted = 0`, k.page, k.root).Scan(&text, &closed, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, false, nil
	}
	if err != nil || closed {
		return Thread{}, false, err
	}
	return Thread{PageID: k.page, Ref: "t" + k.root, Snippet: snippet(text), UpdatedAt: time.Unix(updated, 0).UTC()}, true, nil
}

func (s *Store) plainThread(ctx context.Context, pageID string) (Thread, bool, error) {
	var id, at int64
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT id, body, created_at FROM page_comments WHERE page_id = ? ORDER BY id DESC LIMIT 1`,
		pageID).Scan(&id, &body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, false, nil
	}
	return Thread{PageID: pageID, Ref: "c" + strconv.FormatInt(id, 10), Snippet: snippet(body), UpdatedAt: time.Unix(at, 0).UTC()}, err == nil, err
}

func snippet(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > snippetRunes {
		return string(r[:snippetRunes-1]) + "…"
	}
	return string(r)
}

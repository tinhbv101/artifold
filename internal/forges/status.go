package forges

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const maxTitleRunes = 300

// links lists the parsed pull and merge request links of a board's cards, card id "" meaning every card.
func links(recs []live.Record, card string) []Link {
	b := tasks.Load(recs)
	var out []Link
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			if card != "" && c.ID != card {
				continue
			}
			for _, raw := range c.Links {
				if l, ok := ParseLink(raw.URL); ok && !slices.ContainsFunc(out, func(x Link) bool { return x.URL == l.URL }) {
					out = append(out, l)
				}
			}
		}
	}
	return out
}

func (s *Service) cached(ctx context.Context, uid int64, pageID string) (map[string]Status, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT url, state, ci, approvals, title, error, fetched_at FROM forge_status WHERE page_id = ? AND user_id = ?`, pageID, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Status{}
	for rows.Next() {
		var st Status
		if err := rows.Scan(&st.URL, &st.State, &st.CI, &st.Approvals, &st.Title, &st.Error, &st.FetchedAt); err != nil {
			return nil, err
		}
		out[st.URL] = st
	}
	return out, rows.Err()
}

func (s *Service) store(ctx context.Context, uid int64, pageID string, st Status) error {
	if utf8.RuneCountInString(st.Title) > maxTitleRunes {
		st.Title = string([]rune(st.Title)[:maxTitleRunes])
	}
	_, err := s.d.DB.ExecContext(ctx, `INSERT INTO forge_status(page_id, user_id, url, state, ci, approvals, title, error, fetched_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(page_id, user_id, url) DO UPDATE SET state = excluded.state, ci = excluded.ci, approvals = excluded.approvals, title = excluded.title,
		error = excluded.error, fetched_at = excluded.fetched_at`, pageID, uid, st.URL, st.State, st.CI, st.Approvals, st.Title, st.Error, st.FetchedAt)
	return err
}

// Statuses returns the cached statuses uid's own token fetched for a board uid can view.
func (s *Service) Statuses(ctx context.Context, uid int64, pageID string) (map[string]Status, error) {
	if _, err := s.d.Pages.Access(ctx, uid, pageID); err != nil {
		return nil, err
	}
	return s.cached(ctx, uid, pageID)
}

// fetchAndStore reads l with uid's token when uid has one for its host; ok is false when no request was made.
func (s *Service) fetchAndStore(ctx context.Context, uid int64, pageID string, l Link) (bool, error) {
	c, ok, err := s.credential(ctx, uid, l)
	if err != nil || !ok {
		return false, err
	}
	st, ferr := s.fetch(ctx, c, l)
	if ferr != nil {
		old, err := s.cached(ctx, uid, pageID)
		if err != nil {
			return true, err
		}
		st = old[l.URL]
		st.URL, st.Error = l.URL, ferr.Error()
	}
	st.FetchedAt = s.d.Now().Unix()
	return true, s.store(ctx, uid, pageID, st)
}

// Refresh fetches the links of one card with the viewer's own token, skipping items fetched in the last minute.
func (s *Service) Refresh(ctx context.Context, uid int64, pageID, card string) (map[string]Status, error) {
	v, err := s.d.Live.View(ctx, uid, pageID, tasks.Kind.Name)
	if err != nil {
		return nil, err
	}
	old, err := s.cached(ctx, uid, pageID)
	if err != nil {
		return nil, err
	}
	for _, l := range links(v.Records, card) {
		if s.d.Now().Unix()-old[l.URL].FetchedAt < int64(refreshAfter.Seconds()) {
			continue
		}
		if _, err := s.fetchAndStore(ctx, uid, pageID, l); err != nil {
			return nil, err
		}
	}
	return s.cached(ctx, uid, pageID)
}

// Poll fetches every linked item of the given boards with the token of each user who can view the board.
func (s *Service) Poll(ctx context.Context, boardIDs []string) {
	owners, err := s.tokenOwners(ctx)
	if err != nil || len(owners) == 0 {
		if err != nil {
			log.Printf("forges poll: %v", err)
		}
		return
	}
	for _, id := range boardIDs {
		if ctx.Err() != nil {
			return
		}
		_, recs, err := s.d.Snapshot(ctx, id)
		if err != nil {
			log.Printf("forges poll %s: %v", id, err)
			continue
		}
		for _, l := range links(recs, "") {
			s.pollOne(ctx, owners, id, l)
		}
	}
}

func (s *Service) pollOne(ctx context.Context, owners []int64, pageID string, l Link) {
	for _, uid := range owners {
		if _, err := s.d.Pages.Access(ctx, uid, pageID); errors.Is(err, pages.ErrNotFound) {
			continue
		} else if err != nil {
			log.Printf("forges poll %s: %v", pageID, err)
			return
		}
		if _, err := s.fetchAndStore(ctx, uid, pageID, l); err != nil {
			log.Printf("forges poll %s: %v", pageID, err)
			return
		}
	}
}

func (s *Service) tokenOwners(ctx context.Context) ([]int64, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT DISTINCT user_id FROM forge_tokens ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ServeLive answers /_live/forge for a viewer: GET lists cached statuses, POST {card} refreshes that card's links first.
func (s *Service) ServeLive(ctx context.Context, uid int64, pageID string, r *http.Request) (int, any) {
	var (
		st  map[string]Status
		err error
	)
	if r.Method == http.MethodPost {
		var body struct {
			Card string `json:"card"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || !live.ValidID(body.Card) {
			return http.StatusBadRequest, map[string]string{"error": "thiếu mã thẻ"}
		}
		st, err = s.Refresh(ctx, uid, pageID, body.Card)
	} else {
		st, err = s.Statuses(ctx, uid, pageID)
	}
	if errors.Is(err, pages.ErrNotFound) {
		return http.StatusForbidden, map[string]string{"error": "không có quyền truy cập"}
	}
	if err != nil {
		log.Printf("forges live %s: %v", pageID, err)
		return http.StatusInternalServerError, map[string]string{"error": "lỗi máy chủ"}
	}
	return http.StatusOK, map[string]any{"statuses": st}
}

// Run polls every task board every PollEvery until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(PollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ids, err := s.d.Pages.LivePageIDs(ctx, tasks.Kind.Name)
			if err != nil {
				log.Printf("forges poll: %v", err)
				continue
			}
			s.Poll(ctx, ids)
		}
	}
}

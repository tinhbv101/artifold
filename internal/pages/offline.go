package pages

import (
	"context"
	"errors"
	"time"
)

const maxOffline = 60

// OfflinePage is a page the user opened or pinned at Used.
type OfflinePage struct {
	Page
	Used time.Time
}

// OfflinePages lists the user's recently opened and pinned pages that a browser may keep, last used first.
func (s *Service) OfflinePages(ctx context.Context, userID int64) ([]OfflinePage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT page_id, max(at) AS used FROM (
		SELECT page_id, at FROM page_visits WHERE user_id = ?
		UNION ALL SELECT page_id, created_at * 1000 FROM page_pins WHERE user_id = ?)
		GROUP BY page_id ORDER BY used DESC, page_id LIMIT ?`, userID, userID, maxOffline)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var used []OfflinePage
	for rows.Next() {
		var p OfflinePage
		var at int64
		if err := rows.Scan(&p.ID, &at); err != nil {
			return nil, err
		}
		p.Used = time.UnixMilli(at)
		used = append(used, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out := []OfflinePage{}
	for _, u := range used {
		p, err := s.Offline(ctx, userID, u.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, OfflinePage{p, u.Used})
	}
	return out, nil
}

// Offline is Access for a copy kept by a browser; forms and the sheets that hold their answers are never kept.
func (s *Service) Offline(ctx context.Context, userID int64, pageID string) (Page, error) {
	p, err := s.Access(ctx, userID, pageID)
	if err != nil {
		return Page{}, err
	}
	var answers bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM form_sheets WHERE sheet_id = ?)`, pageID).Scan(&answers); err != nil {
		return Page{}, err
	}
	if answers || p.LiveKind == "form" {
		return Page{}, ErrNotFound
	}
	return p, nil
}

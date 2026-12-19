package notify

import (
	"context"
	"errors"
	"log"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/live"
)

const (
	KindAssign = "assign"
	KindDue    = "due"
)

// TaskAssignees syncs each card's recorded assignees with cards (nil: the card is gone) and notifies the newly assigned.
func (s *Service) TaskAssignees(ctx context.Context, pageID string, a live.Author, cards map[string][]int64) {
	if a.ID == 0 || len(cards) == 0 {
		return
	}
	var viewers []auth.User
	for card, ids := range cards {
		added, err := s.store.syncAssignees(ctx, pageID, card, ids)
		if err != nil {
			log.Printf("notify assign %s/%s: %v", pageID, card, err)
			continue
		}
		if len(added) == 0 {
			continue
		}
		if viewers == nil {
			if viewers, err = s.pages.Viewers(ctx, pageID); err != nil {
				log.Printf("notify assign %s: %v", pageID, err)
				return
			}
		}
		r := recipients{}
		for _, id := range added {
			r.add(id, KindAssign)
		}
		s.send(ctx, pageID, a.ID, "k"+card, r, viewers)
	}
}

// TaskDue reminds a card's assignees once per card and due date.
func (s *Service) TaskDue(ctx context.Context, pageID, card, due string, assignees []int64) {
	first, err := s.store.claim(ctx, pageID, card, 0, "due:"+due)
	if err != nil || !first {
		if err != nil {
			log.Printf("notify due %s/%s: %v", pageID, card, err)
		}
		return
	}
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		log.Printf("notify due %s: %v", pageID, err)
		return
	}
	r := recipients{}
	for _, id := range assignees {
		r.add(id, KindDue)
	}
	s.send(ctx, pageID, 0, "k"+card, r, viewers)
}

func (s *Store) claim(ctx context.Context, pageID, card string, uid int64, what string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO task_notices(page_id, card_id, user_id, what) VALUES (?, ?, ?, ?)`, pageID, card, uid, what)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) syncAssignees(ctx context.Context, pageID, card string, ids []int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM task_notices WHERE page_id = ? AND card_id = ? AND what = ?`, pageID, card, KindAssign)
	if err != nil {
		return nil, err
	}
	var gone []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !slices.Contains(ids, id) {
			gone = append(gone, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, id := range gone {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM task_notices WHERE page_id = ? AND card_id = ? AND user_id = ? AND what = ?`, pageID, card, id, KindAssign); err != nil {
			return nil, err
		}
	}
	var added []int64
	for _, id := range ids {
		first, err := s.claim(ctx, pageID, card, id, KindAssign)
		if err != nil {
			return nil, err
		}
		if first {
			added = append(added, id)
		}
	}
	return added, nil
}

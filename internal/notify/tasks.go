package notify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"slices"
	"strconv"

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

// CardsKnown records who has each card without telling them, so a later edit does not count as giving it to them.
func (s *Service) CardsKnown(ctx context.Context, pageID string, cards map[string][]int64) {
	for card, ids := range cards {
		if _, err := s.store.syncAssignees(ctx, pageID, card, ids); err != nil {
			log.Printf("record assignees %s/%s: %v", pageID, card, err)
		}
	}
}

// DocTasks notifies the people a batch newly gave a task to in a document.
func (s *Service) DocTasks(ctx context.Context, pageID string, a live.Author, given []live.Assigned) {
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		log.Printf("notify assign %s: %v", pageID, err)
		return
	}
	for _, g := range given {
		s.send(ctx, pageID, a.ID, "b"+g.Block, recipients{g.Who: KindAssign}, viewers)
	}
}

// TaskDue reminds a card's assignees once per card and due date.
func (s *Service) TaskDue(ctx context.Context, pageID, card, due string, assignees []int64) {
	s.taskDue(ctx, pageID, "k"+card, due, assignees, card)
}

// CardKnown records in the transaction that makes a page that uid knows of a card given to them, so a later edit of it does
// not tell them, and with due set neither does the reminder of that day.
func CardKnown(ctx context.Context, tx *sql.Tx, pageID, card string, uid int64, due string) error {
	_, err := claimIn(ctx, tx, pageID, card, uid, KindAssign)
	if err != nil || due == "" {
		return err
	}
	_, err = claimIn(ctx, tx, pageID, card, 0, "due:"+due)
	return err
}

// DocTaskKnown records in the transaction that makes a page that who needs no reminder of the task in block due that day.
func DocTaskKnown(ctx context.Context, tx *sql.Tx, pageID, block, due string, who int64) error {
	_, err := claimIn(ctx, tx, pageID, block+person(who), 0, "due:"+due)
	return err
}

func person(uid int64) string { return "@" + strconv.FormatInt(uid, 10) }

// DocTaskDue reminds the person of a task in a document once per day it is due, however often the line is edited, moved or rewritten.
func (s *Service) DocTaskDue(ctx context.Context, pageID, block, text, due string, who int64) {
	person := person(who)
	keys := []string{block + person}
	if text != "" {
		sum := sha256.Sum256([]byte(text))
		keys = append(keys, "text:"+hex.EncodeToString(sum[:])+person)
	}
	s.taskDue(ctx, pageID, "b"+block, due, []int64{who}, keys...)
}

func (s *Service) taskDue(ctx context.Context, pageID, ref, due string, assignees []int64, keys ...string) {
	first := true
	for _, key := range keys {
		mine, err := s.store.claim(ctx, pageID, key, 0, "due:"+due)
		if err != nil {
			log.Printf("notify due %s/%s: %v", pageID, ref, err)
			return
		}
		first = first && mine
	}
	if !first {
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
	s.send(ctx, pageID, 0, ref, r, viewers)
}

func (s *Store) claim(ctx context.Context, pageID, card string, uid int64, what string) (bool, error) {
	return claimIn(ctx, s.db, pageID, card, uid, what)
}

func claimIn(ctx context.Context, q interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}, pageID, card string, uid int64, what string) (bool, error) {
	res, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO task_notices(page_id, card_id, user_id, what) VALUES (?, ?, ?, ?)`, pageID, card, uid, what)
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

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const (
	maxAge     = 90 * 24 * time.Hour
	maxPerUser = 500
)

type Note struct {
	ID, UserID, ActorID int64
	Kind, PageID, Ref   string
	CreatedAt           time.Time
	Read                bool
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now}
}

// knownKinds replaces the CHECK constraint migrate_15 dropped from notifications.
var knownKinds = map[string]bool{"comment": true, "mention": true, "reply": true, "share": true,
	KindReviewRequest: true, KindReviewDecision: true, KindAssign: true, KindDue: true, KindSuggest: true, KindAutomation: true, KindRetention: true}

// Insert stores the notes in one transaction and returns them with ID and CreatedAt set.
func (s *Store) Insert(ctx context.Context, n []Note) ([]Note, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	out := make([]Note, 0, len(n))
	for _, note := range n {
		if !knownKinds[note.Kind] {
			return nil, fmt.Errorf("notify: unknown kind %q", note.Kind)
		}
		err := tx.QueryRowContext(ctx, `INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at)
			VALUES (?, ?, ?, ?, ?, ?) RETURNING id`, note.UserID, note.Kind, note.PageID, note.ActorID, note.Ref, now).Scan(&note.ID)
		if err != nil {
			return nil, err
		}
		note.CreatedAt, note.Read = time.Unix(now, 0).UTC(), false
		out = append(out, note)
	}
	return out, tx.Commit()
}

// List returns the user's notes newest first; beforeID > 0 pages past that id.
func (s *Store) List(ctx context.Context, userID int64, beforeID int64, limit int) ([]Note, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, actor_id, kind, page_id, ref, created_at, read_at IS NOT NULL
		FROM notifications WHERE user_id = ?1 AND (?2 = 0 OR id < ?2) ORDER BY id DESC LIMIT ?3`, userID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		var created int64
		if err := rows.Scan(&n.ID, &n.UserID, &n.ActorID, &n.Kind, &n.PageID, &n.Ref, &created, &n.Read); err != nil {
			return nil, err
		}
		n.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkRead marks the given notes of userID read; nil ids marks all of them.
func (s *Store) MarkRead(ctx context.Context, userID int64, ids []int64) error {
	now := s.now().Unix()
	if ids == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL`, now, userID)
		return err
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL
		AND id IN (SELECT value FROM json_each(?))`, now, userID, string(b))
	return err
}

func (s *Store) MarkPageRead(ctx context.Context, userID int64, pageID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND page_id = ? AND read_at IS NULL`,
		s.now().Unix(), userID, pageID)
	return err
}

func (s *Store) unreadGuestNote(ctx context.Context, userID int64, pageID string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = ? AND page_id = ? AND actor_id = 0 AND kind = 'comment' AND read_at IS NULL)`,
		userID, pageID).Scan(&found)
	return found, err
}

func (s *Store) Unread(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id = ? AND read_at IS NULL`, userID).Scan(&n)
	return n, err
}

// Purge deletes notes older than 90 days and all but each user's newest 500.
func (s *Store) Purge(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE created_at < ?`, s.now().Add(-maxAge).Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE id IN (
		SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY id DESC) AS rn FROM notifications)
		WHERE rn > ?)`, maxPerUser)
	return err
}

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
	SnoozedUntil        time.Time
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
	KindReviewRequest: true, KindReviewDecision: true, KindAssign: true, KindDue: true, KindSuggest: true, KindAutomation: true, KindRetention: true, KindVersion: true, KindAudience: true, KindPasskey: true, KindPasskeyRemoved: true, KindPasskeyClone: true, KindNewDevice: true,
	KindApproval: true, KindApprovalResult: true, KindApprovalStuck: true, KindAccessRequest: true,
	KindReadRequest: true, KindReadReminder: true, KindReviewDay: true, KindRetentionLocked: true, KindOwner: true, KindBulk: true, KindEvent: true, KindTimeOff: true, KindGoal: true}

// Insert stores the notes in one transaction and returns them with ID and CreatedAt set.
func (s *Store) Insert(ctx context.Context, n []Note) ([]Note, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out, err := insertNotes(ctx, tx, n, s.now().Unix())
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func insertNotes(ctx context.Context, tx *sql.Tx, n []Note, now int64) ([]Note, error) {
	out := make([]Note, 0, len(n))
	for _, note := range n {
		if !knownKinds[note.Kind] {
			return nil, fmt.Errorf("notify: unknown kind %q", note.Kind)
		}
		err := tx.QueryRowContext(ctx, `INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at)
			VALUES (?, ?, NULLIF(?, ''), ?, ?, ?) RETURNING id`, note.UserID, note.Kind, note.PageID, note.ActorID, note.Ref, now).Scan(&note.ID)
		if err != nil {
			return nil, err
		}
		note.CreatedAt, note.Read = time.Unix(now, 0).UTC(), false
		out = append(out, note)
	}
	return out, nil
}

// List returns the user's notes newest first; beforeID > 0 pages past that note.
func (s *Store) List(ctx context.Context, userID int64, beforeID int64, limit int) ([]Note, error) {
	return s.query(ctx, `SELECT `+noteCols+` FROM notifications WHERE user_id = ?1 AND `+awake+`
		AND (?2 = 0 OR (`+wokenAt+`, id) < (SELECT `+wokenAt+`, id FROM notifications WHERE id = ?2))
		ORDER BY `+wokenAt+` DESC, id DESC LIMIT ?3`, userID, beforeID, limit, s.now().Unix())
}

const (
	noteCols = `id, user_id, actor_id, kind, COALESCE(page_id, ''), ref, created_at, read_at IS NOT NULL, COALESCE(snoozed_until, 0)`
	awake    = `(snoozed_until IS NULL OR snoozed_until <= ?4)`
	wokenAt  = `COALESCE(snoozed_until, created_at)`
)

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) query(ctx context.Context, q string, args ...any) ([]Note, error) {
	return queryNotes(ctx, s.db, q, args...)
}

func queryNotes(ctx context.Context, db querier, q string, args ...any) ([]Note, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		var created, snoozed int64
		if err := rows.Scan(&n.ID, &n.UserID, &n.ActorID, &n.Kind, &n.PageID, &n.Ref, &created, &n.Read, &snoozed); err != nil {
			return nil, err
		}
		n.CreatedAt = time.Unix(created, 0).UTC()
		if snoozed > 0 {
			n.SnoozedUntil = time.Unix(snoozed, 0).UTC()
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkRead marks the given notes of userID read; nil ids marks all of them.
func (s *Store) MarkRead(ctx context.Context, userID int64, ids []int64) error {
	now := s.now().Unix()
	if ids == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ?4 WHERE user_id = ?1 AND read_at IS NULL AND `+awake,
			userID, nil, nil, now)
		return err
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ?4 WHERE user_id = ?1 AND read_at IS NULL AND `+awake+`
		AND id IN (SELECT value FROM json_each(?2))`, userID, string(b), nil, now)
	return err
}

func (s *Store) MarkPageRead(ctx context.Context, userID int64, pageID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ?4 WHERE user_id = ?1 AND page_id = ?2 AND read_at IS NULL AND `+awake,
		userID, pageID, nil, s.now().Unix())
	return err
}

func (s *Store) unreadKind(ctx context.Context, userID int64, pageID, kind string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = ? AND page_id = ? AND kind = ? AND read_at IS NULL)`,
		userID, pageID, kind).Scan(&found)
	return found, err
}

func (s *Store) unreadGuestNote(ctx context.Context, userID int64, pageID string) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = ? AND page_id = ? AND actor_id = 0 AND kind = 'comment' AND read_at IS NULL)`,
		userID, pageID).Scan(&found)
	return found, err
}

func (s *Store) Unread(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE user_id = ?1 AND read_at IS NULL AND `+awake,
		userID, nil, nil, s.now().Unix()).Scan(&n)
	return n, err
}

// Purge deletes notes older than 90 days and all but each user's newest 500.
func (s *Store) Purge(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE created_at < ?`, s.now().Add(-maxAge).Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE id IN (
		SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY created_at DESC, id DESC) AS rn FROM notifications)
		WHERE rn > ?)`, maxPerUser)
	return err
}

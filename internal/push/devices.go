package push

import (
	"context"
	"database/sql"
	"time"
)

// Device is one app install that can receive pushes.
type Device struct {
	ID, UserID      int64
	Platform, Token string
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB, now func() time.Time) *Store { return &Store{db: db, now: now} }

const maxDevices = 10

// Register adds the device or bumps it, then keeps only the user's 10 most recently seen devices. The device goes when
// the session (0: none) that registered it last ends.
func (s *Store) Register(ctx context.Context, userID, sessionID int64, platform, token string) error {
	now := s.now().Unix()
	// Re-own moves a token to the caller (one phone, new account); a member who learns another's token could re-point it, but the API never exposes tokens.
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_devices(user_id, platform, token, created_at, last_seen_at, session_id) VALUES (?, ?, ?, ?, ?, NULLIF(?, 0))
		ON CONFLICT(platform, token) DO UPDATE SET user_id = excluded.user_id, last_seen_at = excluded.last_seen_at, session_id = excluded.session_id`,
		userID, platform, token, now, now, sessionID)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE user_id = ?1 AND id NOT IN (
		SELECT id FROM push_devices WHERE user_id = ?1 ORDER BY last_seen_at DESC, id DESC LIMIT ?2)`, userID, maxDevices)
	return err
}

// Unregister deletes the device only if userID owns it.
func (s *Store) Unregister(ctx context.Context, userID int64, platform, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE user_id = ? AND platform = ? AND token = ?`, userID, platform, token)
	return err
}

func (s *Store) ForUser(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, platform, token FROM push_devices WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.UserID, &d.Platform, &d.Token); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) remove(ctx context.Context, d Device) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE id = ?`, d.ID)
	return err
}

// PurgeStale deletes devices not seen since before; apps re-register on every launch.
func (s *Store) PurgeStale(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE last_seen_at < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

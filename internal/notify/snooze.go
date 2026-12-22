package notify

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

const (
	SnoozeHour     = "1h"
	SnoozeTomorrow = "tomorrow"
	SnoozeNextWeek = "next_week"
	SnoozeOff      = "off"
	snoozeHour     = 8
)

var (
	ErrBadSnooze = errors.New("notify: unknown snooze preset")
	ErrNoNote    = errors.New("notify: no such notification")
)

// SnoozeUntil turns a preset into a wake time in now's location; SnoozeOff gives the zero time.
func SnoozeUntil(preset string, now time.Time) (time.Time, error) {
	morning := func(days int) time.Time {
		y, m, d := now.Date()
		return time.Date(y, m, d+days, snoozeHour, 0, 0, 0, now.Location())
	}
	switch preset {
	case SnoozeHour:
		return now.Add(time.Hour), nil
	case SnoozeTomorrow:
		return morning(1), nil
	case SnoozeNextWeek:
		days := (8 - int(now.Weekday())) % 7
		if days == 0 {
			days = 7
		}
		return morning(days), nil
	case SnoozeOff:
		return time.Time{}, nil
	}
	return time.Time{}, ErrBadSnooze
}

// Snooze hides userID's note until until and makes it unread again; a zero until shows it now.
func (s *Store) Snooze(ctx context.Context, userID, id int64, until time.Time) error {
	var at sql.NullInt64
	if !until.IsZero() {
		at = sql.NullInt64{Int64: until.Unix(), Valid: true}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE notifications SET snoozed_until = ?1, read_at = CASE WHEN ?1 IS NULL THEN read_at END
		WHERE id = ?2 AND user_id = ?3`, at, id, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrNoNote
	}
	return err
}

// ListSnoozed returns userID's notes still snoozed, soonest wake first.
func (s *Store) ListSnoozed(ctx context.Context, userID int64) ([]Note, error) {
	return s.query(ctx, `SELECT `+noteCols+` FROM notifications WHERE user_id = ? AND snoozed_until > ? ORDER BY snoozed_until, id`,
		userID, s.now().Unix())
}

// Wake ends every snooze that is due, dating each note to its wake time so it sorts as new under the id apps already
// hold, and returns the woken notes that are still unread, each exactly once.
func (s *Store) Wake(ctx context.Context) ([]Note, error) {
	woke, err := s.query(ctx, `UPDATE notifications SET created_at = snoozed_until, snoozed_until = NULL WHERE snoozed_until <= ? RETURNING `+noteCols, s.now().Unix())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(woke, func(n Note) bool { return n.Read }), nil
}

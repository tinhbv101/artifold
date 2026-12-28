package paths

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
)

const remindAtOnce = 100

// SendReminders tells people the day before that a path has steps left, in one notice for all their paths. Running it twice, or after a pause, tells each of
// them once and never after the day.
func (s *Service) SendReminders(ctx context.Context) error {
	if _, err := s.d.DB.ExecContext(ctx, `DELETE FROM path_sent WHERE at <= ?`, s.d.Now().Add(-24*time.Hour).Unix()); err != nil {
		return err
	}
	after := int64(0)
	var failed []error
	for {
		due, err := rowsOf(ctx, s.d.DB, func(rows *sql.Rows) (id int64, err error) { return id, rows.Scan(&id) },
			`SELECT DISTINCT user_id FROM path_people WHERE remind_at <= ? AND user_id > ? ORDER BY user_id LIMIT ?`, s.d.Now().Unix(), after, remindAtOnce)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, user := range due {
			if err := s.remind(ctx, user); err != nil {
				failed = append(failed, fmt.Errorf("reading paths of user %d: %w", user, err))
			}
			after = user
		}
		if len(due) < remindAtOnce {
			return errors.Join(failed...)
		}
	}
}

func (s *Service) remind(ctx context.Context, user int64) error {
	var notes []notify.Note
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		claimed, err := rowsOf(ctx, tx, func(rows *sql.Rows) (id string, err error) { return id, rows.Scan(&id) },
			`UPDATE path_people SET remind_at = NULL WHERE user_id = ? AND remind_at <= ? RETURNING path_id`, user, s.d.Now().Unix())
		if err != nil {
			return err
		}
		u := auth.User{ID: user}
		found, err := s.load(ctx, tx, u, `AND mine.due >= ?4 AND p.id IN (SELECT value FROM json_each(?5)) `+byDue, -1, s.Today(), list(claimed))
		if err != nil {
			return err
		}
		if err := s.fill(ctx, tx, u, found); err != nil {
			return err
		}
		found = slices.DeleteFunc(found, func(p Path) bool { return p.Done >= p.Total })
		if len(found) == 0 {
			return nil
		}
		others := make([]string, len(found)-1)
		for i, p := range found[1:] {
			others[i] = p.ID
		}
		notes, err = notify.EventNotes(notify.PathsSoon(found[0].ID, found[0].WorkspaceID, found[0].Title, found[0].Due, others), user, []int64{user})
		if err == nil {
			notes, err = s.d.Notify.InsertTx(ctx, tx, notes)
		}
		return err
	})
	if err == nil {
		s.push(notes)
	}
	return err
}

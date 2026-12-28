package teamevents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
)

const remindAtOnce = 200

// SendReminders tells people about events that start soon. Running it twice, or after a pause, tells each of them once
// and never about an event that is over.
func (s *Service) SendReminders(ctx context.Context) error {
	now := s.d.Now()
	for {
		due, err := s.due(ctx, now)
		if err != nil {
			return err
		}
		var failed []error
		for id, at := range due {
			if _, err := s.inTx(ctx, func(tx *sql.Tx) (outcome, error) { return s.remind(ctx, tx, id, at, now) }); err != nil {
				failed = append(failed, fmt.Errorf("event %s: %w", id, err))
			}
		}
		if len(failed) > 0 || len(due) < remindAtOnce {
			return errors.Join(failed...)
		}
	}
}

func (s *Service) due(ctx context.Context, now time.Time) (map[string]int64, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT id, remind_at FROM team_events WHERE remind_at <= ? ORDER BY remind_at LIMIT ?`, now.Unix(), remindAtOnce)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

func (s *Service) remind(ctx context.Context, tx *sql.Tx, id string, at int64, now time.Time) (outcome, error) {
	list, err := s.read(ctx, tx, auth.User{}, `WHERE e.id = ?2 AND e.remind_at = ?3`, []any{0, id, at})
	if err != nil {
		return outcome{}, err
	}
	if len(list) == 0 {
		_, err := tx.ExecContext(ctx, `UPDATE team_events SET remind_at = NULL WHERE id = ? AND remind_at = ?`, id, at)
		return outcome{}, err
	}
	e := list[0]
	if _, err := tx.ExecContext(ctx, `UPDATE team_events SET remind_at = ? WHERE id = ?`, e.dueAfter(now, now), id); err != nil {
		return outcome{}, err
	}
	people, answers, err := answersOf(ctx, tx, id)
	if err != nil {
		return outcome{}, err
	}
	people = without(people, declined(answers)...)
	if people, err = s.Eligible(ctx, tx, e.WorkspaceID, people); err != nil {
		return outcome{}, err
	}
	lead := time.Duration(e.Remind) * time.Minute
	var notes []notify.Note
	for _, slot := range e.rule.between(civilDay(now), civilDay(now.Add(lead)), func(x slot) bool {
		start, end := x.instants(e.rule.loc)
		sent := start.Add(-lead)
		return sent.Unix() >= at && !sent.After(now) && end.After(now)
	}) {
		for _, p := range people {
			one, err := notify.EventNotes(e.ref(notify.EventSoon, slot, false), p, []int64{p})
			if err != nil {
				return outcome{}, err
			}
			notes = append(notes, one...)
		}
	}
	notes, err = s.d.Notify.InsertTx(ctx, tx, notes)
	return outcome{notes: notes}, err
}

func declined(answers map[int64]string) []int64 {
	var out []int64
	for id, a := range answers {
		if a == No {
			out = append(out, id)
		}
	}
	return out
}

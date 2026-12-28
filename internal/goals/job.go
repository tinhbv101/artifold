package goals

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const (
	batch       = 200
	mostRead    = 2000
	tryAgain    = 30 * time.Minute
	lastReading = 23
	remindDay   = 4
	remindHour  = 9
)

var (
	screenLimit = 3 * time.Second
	runLimit    = 5 * time.Minute
)

// Run settles the quarters that are over, stores the numbers of the day and sends the weekly reminders. Running it twice, or
// after a pause, does nothing twice; a day without a run has no numbers, and a quarter that is over is never read again.
func (s *Service) Run(ctx context.Context) error {
	return errors.Join(s.settle(ctx), s.keepTyped(ctx), s.readSources(ctx), s.remindOwners(ctx))
}

func (s *Service) settle(ctx context.Context) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE goal_results AS r SET kept = CASE WHEN `+binderOpens+` THEN ?4 ELSE ?5 END
			FROM goals g WHERE ?1 = ?1 AND g.id = r.goal_id AND r.bound = 1 AND r.kept = 0 AND g.quarter < ?3`, 0, s.d.AdminEmail, s.Quarter(), kept, stopped); err != nil {
			return err
		}
		const over = `bound = 1 AND (kept = ?1 OR kept = 0 AND (page_id IS NULL OR bound_by IS NULL))`
		if _, err := tx.ExecContext(ctx, `DELETE FROM goal_points WHERE result_id IN (SELECT id FROM goal_results WHERE `+over+`)`, stopped); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE goal_results SET value = NULL WHERE value IS NOT NULL AND `+over, stopped)
		return err
	})
}

func (s *Service) keepTyped(ctx context.Context) error {
	now := s.d.Now()
	_, err := s.d.DB.ExecContext(ctx, `INSERT INTO goal_points(result_id, day, value)
		SELECT r.id, ?, r.value FROM goals g JOIN goal_results r ON r.goal_id = g.id WHERE g.quarter = ? AND r.bound = 0 AND r.value IS NOT NULL ON CONFLICT DO NOTHING`, now.Format(time.DateOnly), quarterOf(now))
	return err
}

func (s *Service) due() int64 {
	now := s.d.Now()
	at := time.Date(now.Year(), now.Month(), now.Day(), lastReading, 0, 0, 0, now.Location())
	if now.Before(at) {
		at = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	return at.Unix()
}

func (s *Service) readSources(ctx context.Context) error {
	limited, cancel := context.WithTimeout(ctx, runLimit)
	defer cancel()
	before, tried := s.due(), s.d.Now().Add(-tryAgain).Unix()
	var page, id string
	src := &source{}
	var failed []error
	for done := 0; done < mostRead; done += batch {
		list, err := s.readResults(ctx, s.d.DB, `r.bound = 1 AND r.kept = 0 AND g.quarter = ?3 AND r.read_at < ?4 AND (r.job_at < ?4 OR r.job_at <= ?8) AND (r.page_id, r.id) > (?5, ?6) AND `+binderOpens+` ORDER BY r.page_id, r.id LIMIT ?7`,
			s.Quarter(), before, page, id, batch, tried)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, r := range list {
			if limited.Err() != nil {
				return errors.Join(failed...)
			}
			if _, err := s.d.DB.ExecContext(ctx, `UPDATE goal_results SET job_at = ? WHERE id = ?`, s.d.Now().Unix(), r.ID); err != nil {
				return errors.Join(append(failed, err)...)
			}
			if err := s.renew(ctx, limited, r, src); err != nil {
				failed = append(failed, fmt.Errorf("goal result %s: %w", r.ID, err))
			}
			page, id = r.PageID, r.ID
		}
		if len(list) < batch {
			break
		}
	}
	return errors.Join(failed...)
}

func (s *Service) renew(ctx, limited context.Context, r Result, src *source) error {
	at := s.d.Now()
	value, place, err := s.read(limited, r, src)
	state := stateOf(value)
	var none placeError
	var other *live.NotLiveError
	switch {
	case errors.As(err, &none):
		state = string(none)
	case errors.As(err, &other):
		state = Unreadable
	case errors.Is(err, sheet.ErrHeavy), err != nil && limited.Err() != nil:
		return s.tried(ctx, r, at, Slow)
	case gone(err):
		return s.tried(ctx, r, at, r.State)
	case err != nil:
		return errors.Join(err, s.tried(ctx, r, at, r.State))
	}
	spot, err := json.Marshal(place)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		quarter := ""
		err := tx.QueryRowContext(ctx, `UPDATE goal_results SET value = ?4, state = ?5, place = ?7, read_at = ?6, tried_at = ?6 WHERE `+stillBound+`
			RETURNING (SELECT quarter FROM goals WHERE id = goal_id)`, r.ID, r.bind, s.Quarter(), value, state, at.Unix(), string(spot)).Scan(&quarter)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.point(ctx, tx, quarter, r.ID, value)
	})
}

const stillBound = `id = ?1 AND bound = 1 AND bind = ?2 AND kept = 0 AND goal_id IN (SELECT id FROM goals WHERE quarter >= ?3)`

func (s *Service) tried(ctx context.Context, r Result, at time.Time, state string) error {
	_, err := s.d.DB.ExecContext(ctx, `UPDATE goal_results SET tried_at = ?4, state = ?5 WHERE `+stillBound, r.ID, r.bind, s.Quarter(), at.Unix(), state)
	return err
}

func (s *Service) read(ctx context.Context, r Result, src *source) (value *float64, place Place, err error) {
	var none placeError
	defer func() {
		if broken := recover(); broken != nil {
			err = fmt.Errorf("%v", broken)
		}
		if err != nil && !gone(err) && !errors.As(err, &none) {
			*src = source{page: r.PageID, kind: r.Place.Kind, err: err}
		}
	}()
	if err = s.open(ctx, r, src); err != nil {
		return nil, r.Place, err
	}
	return src.number(ctx, r.Place)
}

func (s *Service) open(ctx context.Context, r Result, src *source) error {
	if src.page == r.PageID && src.kind == r.Place.Kind {
		_, err := s.d.Pages.Access(ctx, r.binder, r.PageID)
		return cmp.Or(err, src.err)
	}
	*src = source{}
	v, err := s.d.Live.View(ctx, r.binder, r.PageID, r.Place.Kind)
	if err != nil {
		return err
	}
	*src = *newSource(r.PageID, r.Place.Kind, v.Records, s.d.Now())
	return nil
}

func (s *Service) refresh(ctx context.Context, g Goal) (read bool) {
	if g.Past {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	due, err := s.claim(ctx, g)
	if err != nil {
		log.Printf("read the numbers of goal %s: %v", g.ID, err)
	}
	if len(due) == 0 {
		return false
	}
	limited, cancel := context.WithTimeout(ctx, screenLimit)
	defer cancel()
	src := &source{}
	for _, r := range due {
		if err := s.renew(ctx, limited, r, src); err != nil {
			log.Printf("read the number of goal result %s: %v", r.ID, err)
		}
	}
	return true
}

func (s *Service) claim(ctx context.Context, g Goal) ([]Result, error) {
	now := s.d.Now()
	old := now.Add(-readAgain).Unix()
	due := slices.DeleteFunc(slices.Clone(g.Results), func(r Result) bool { return !r.Bound || !r.opens || r.kept != undecided || r.triedAt > old })
	if len(due) == 0 {
		return nil, nil
	}
	rows, err := s.d.DB.QueryContext(ctx, `UPDATE goal_results SET tried_at = ? WHERE goal_id = ? AND bound = 1 AND kept = 0 AND tried_at <= ? RETURNING id`, now.Unix(), g.ID, old)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	mine := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		mine[id] = true
	}
	due = slices.DeleteFunc(due, func(r Result) bool { return !mine[r.ID] })
	slices.SortStableFunc(due, func(a, b Result) int { return strings.Compare(a.PageID, b.PageID) })
	return due, rows.Err()
}

// Reminder reports whether u asked for the weekly reminder.
func (s *Service) Reminder(ctx context.Context, u auth.User) (on bool, err error) {
	if u.External {
		return false, pages.ErrNotFound
	}
	err = s.d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM goal_reminders WHERE user_id = ? AND wanted)`, u.ID).Scan(&on)
	return on, err
}

// SetReminder turns u's own weekly reminder on or off: one notice a week about all the goals u is in charge of.
func (s *Service) SetReminder(ctx context.Context, u auth.User, on bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if ok, err := s.eligible(ctx, tx, u.ID, 0); err != nil {
			return err
		} else if !ok || u.External {
			return pages.ErrNotFound
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO goal_reminders(user_id, wanted) VALUES (?, ?) ON CONFLICT DO UPDATE SET wanted = excluded.wanted`, u.ID, on)
		return err
	})
}

func (s *Service) remindOwners(ctx context.Context) error {
	now := s.d.Now()
	since := (int(now.Weekday()) + 6) % 7
	if since < remindDay || since == remindDay && now.Hour() < remindHour {
		return nil
	}
	monday := time.Date(now.Year(), now.Month(), now.Day()-since, 0, 0, 0, 0, now.Location())
	last := int64(0)
	var failed []error
	for {
		people, err := s.waiting(ctx, monday.Format(time.DateOnly), last)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, id := range people {
			if err := s.remind(ctx, id, monday); err != nil {
				failed = append(failed, fmt.Errorf("remind %d of goals: %w", id, err))
			}
			last = id
		}
		if len(people) < batch {
			return errors.Join(failed...)
		}
	}
}

func (s *Service) waiting(ctx context.Context, week string, after int64) ([]int64, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT user_id FROM goal_reminders WHERE wanted AND week < ? AND user_id > ? ORDER BY user_id LIMIT ?`, week, after, batch)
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

func (s *Service) remind(ctx context.Context, user int64, monday time.Time) error {
	var notes []notify.Note
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		week := monday.Format(time.DateOnly)
		res, err := tx.ExecContext(ctx, `UPDATE goal_reminders SET week = ?1 WHERE user_id = ?2 AND wanted AND week < ?1`, week, user)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		var open int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goals g WHERE `+visible+` AND g.owner_id = ?1 AND g.quarter = ?3
			AND NOT EXISTS (SELECT 1 FROM goal_checkins c WHERE c.goal_id = g.id AND c.at >= ?4)`, user, s.d.AdminEmail, s.Quarter(), monday.Unix()).Scan(&open); err != nil || open == 0 {
			return err
		}
		notes, err = s.d.Notify.InsertTx(ctx, tx, []notify.Note{notify.GoalNote(user, open)})
		return err
	})
	if err == nil && len(notes) > 0 {
		s.d.Push(notes)
	}
	return err
}

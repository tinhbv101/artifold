package dailyreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"teampages/internal/notify"
)

const (
	batch       = 100
	purgeDays   = 50
	purgeRounds = 100
	tryAgain    = time.Hour
)

type due struct {
	at int64
	id string
}

// Run asks the people of every report whose hour has come. Each report and day is asked once, however often Run is called;
// after a pause it asks late on the same day and leaves out days that are over.
func (s *Service) Run(ctx context.Context) error {
	var last due
	var failed []error
	for {
		list, err := s.due(ctx, last)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, x := range list {
			if err := s.ask(ctx, x.id); err != nil {
				failed = append(failed, fmt.Errorf("daily report %s: %w", x.id, err))
			}
			last = x
		}
		if len(list) < batch {
			return errors.Join(failed...)
		}
	}
}

func (s *Service) due(ctx context.Context, after due) ([]due, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT next_at, id FROM daily_reports WHERE next_at <= ? AND (next_at, id) > (?, ?) ORDER BY next_at, id LIMIT ?`, s.d.Now().Unix(), after.at, after.id, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []due
	for rows.Next() {
		var x due
		if err := rows.Scan(&x.at, &x.id); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Service) ask(ctx context.Context, id string) error {
	var notes []notify.Note
	unreadable := false
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		list, err := scanReports(ctx, tx, now, dueReport, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			res, err := tx.ExecContext(ctx, `UPDATE daily_reports SET next_at = ? WHERE id = ? AND next_at IS NOT NULL`, now.Add(tryAgain).Unix(), id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			unreadable = n > 0
			return err
		}
		r := list[0]
		if author, err := s.d.Events.Eligible(ctx, tx, r.WorkspaceID, []int64{r.author}); err != nil {
			return err
		} else if len(author) == 0 {
			_, err := tx.ExecContext(ctx, `UPDATE daily_reports SET author_left = 1 WHERE id = ?`, id)
			return err
		}
		today := r.today(now)
		come := !now.Before(r.askAt(today))
		if come && r.chosen(today) {
			if notes, err = s.askToday(ctx, tx, r, today); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE daily_reports SET next_at = ? WHERE id = ?`, r.nextAsk(now, come).Unix(), id)
		return err
	})
	if err != nil {
		return err
	}
	s.push(notes)
	if unreadable {
		return errors.New("cannot be read")
	}
	return nil
}

func (s *Service) askToday(ctx context.Context, tx *sql.Tx, r Report, today time.Time) ([]notify.Note, error) {
	people, err := s.belong(ctx, tx, r)
	if err != nil || len(people) == 0 {
		return nil, err
	}
	at, ends, day := r.askAt(today), r.endOf(today), today.Format(time.DateOnly)
	away, err := s.d.TimeOff.AwayAt(ctx, tx, people, at, at)
	if err != nil {
		return nil, err
	}
	questions, err := json.Marshal(r.Questions)
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO daily_report_days(report_id, day, questions, ends_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, r.ID, day, string(questions), ends.Unix())
	if err != nil {
		return nil, err
	}
	if fresh, err := res.RowsAffected(); err != nil || fresh == 0 {
		return nil, err
	}
	var notes []notify.Note
	for _, p := range people {
		gone := len(away[p]) > 0
		if _, err := tx.ExecContext(ctx, `INSERT INTO daily_report_answers(report_id, day, user_id, away) VALUES (?, ?, ?, ?)`, r.ID, day, p, gone); err != nil {
			return nil, err
		}
		if gone {
			continue
		}
		one, err := notify.EventNotes(notify.EventRef{What: notify.ReportAsked, ID: r.ID, Day: day, Title: r.Title, Start: ends.Unix(), Zone: r.Zone}, p, []int64{p})
		if err != nil {
			return nil, err
		}
		notes = append(notes, one...)
	}
	if err := s.d.Notify.DropReport(ctx, tx, r.ID, people); err != nil {
		return nil, err
	}
	return s.d.Notify.InsertTx(ctx, tx, notes)
}

func (s *Service) belong(ctx context.Context, tx *sql.Tx, r Report) ([]int64, error) {
	ids, err := idsOf(ctx, tx, r.ID)
	if err != nil {
		return nil, err
	}
	return s.d.Events.Eligible(ctx, tx, r.WorkspaceID, ids)
}

func idsOf(ctx context.Context, tx *sql.Tx, report string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT user_id FROM daily_report_people WHERE report_id = ?`, report)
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

// Purge deletes the days that are more than a year old with their answers, a bounded number at a time, and then the reports
// that were stopped a year ago and have no day left.
func (s *Service) Purge(ctx context.Context) error {
	now := s.d.Now().UTC()
	before := now.AddDate(-1, 0, -1)
	for range purgeRounds {
		res, err := s.d.DB.ExecContext(ctx, `DELETE FROM daily_report_days WHERE (report_id, day) IN (SELECT report_id, day FROM daily_report_days WHERE day < ? ORDER BY day LIMIT ?)`, before.Format(time.DateOnly), purgeDays)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n < purgeDays {
			break
		}
	}
	_, err := s.d.DB.ExecContext(ctx, `DELETE FROM daily_reports WHERE stopped_at < ? AND NOT EXISTS (SELECT 1 FROM daily_report_days d WHERE d.report_id = id)`, before.Unix())
	return err
}

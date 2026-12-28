package dailyreport

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

const (
	reportColumns = `SELECT r.id, r.title, COALESCE(r.workspace_id, 0), COALESCE(w.name, ''), r.zone, r.minute, r.weekdays, r.questions, r.later, r.later_from,
		COALESCE(NULLIF(m.name, ''), m.email, ''), COALESCE(r.author_id, 0), r.stopped_at IS NOT NULL, r.author_left, COALESCE(r.next_at, 0), r.version, `
	reportTables = ` FROM daily_reports r LEFT JOIN workspaces w ON w.id = r.workspace_id LEFT JOIN users m ON m.id = r.author_id `

	readerReports = reportColumns + `t.from_day, r.stopped_at IS NULL AND EXISTS (SELECT 1 FROM daily_report_answers a JOIN daily_report_days d ON d.report_id = a.report_id AND d.day = a.day
			WHERE a.report_id = r.id AND a.user_id = ?1 AND a.version = 0 AND a.away = 0 AND a.day >= t.from_day AND d.ends_at > ?2)` +
		reportTables + `JOIN daily_report_access t ON t.report_id = r.id AND t.user_id = ?1 `
	dueReport = reportColumns + `'', 0` + reportTables + `WHERE r.id = ? AND r.next_at IS NOT NULL`
)

func (s *Service) load(ctx context.Context, q teamevents.Querier, userID int64, now time.Time, where string, args ...any) ([]Report, error) {
	list, err := scanReports(ctx, q, now, readerReports+where, append([]any{userID, now.Unix()}, args...)...)
	for i := range list {
		list[i].Mine = list[i].author == userID && !list[i].AuthorLeft
	}
	return list, err
}

func scanReports(ctx context.Context, q teamevents.Querier, now time.Time, query string, args ...any) ([]Report, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		var r Report
		var questions, later string
		var next int64
		if err := rows.Scan(&r.ID, &r.Title, &r.WorkspaceID, &r.WorkspaceName, &r.Zone, &r.Minute, &r.mask, &questions, &later, &r.LaterFrom, &r.Author, &r.author, &r.Stopped, &r.AuthorLeft,
			&next, &r.Version, &r.from, &r.Waiting); err != nil {
			return nil, err
		}
		if _, ok := teamevents.Zone(r.Zone); !ok {
			log.Printf("daily report %s left out: unknown time zone", r.ID)
			continue
		}
		if later != "" && r.LaterFrom <= r.today(now).Format(time.DateOnly) {
			questions, later, r.LaterFrom = later, "", ""
		}
		err := json.Unmarshal([]byte(questions), &r.Questions)
		if err == nil && later != "" {
			err = json.Unmarshal([]byte(later), &r.Later)
		}
		if err != nil {
			log.Printf("daily report %s left out: damaged questions", r.ID)
			continue
		}
		r.Weekdays = daysOf(r.mask)
		if next != 0 {
			r.Next = time.Unix(next, 0).UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) member(ctx context.Context, q teamevents.Querier, u auth.User) error {
	found, err := s.d.Events.Eligible(ctx, q, 0, []int64{u.ID})
	if err == nil && (u.External || len(found) == 0) {
		err = pages.ErrNotFound
	}
	return err
}

func (s *Service) one(ctx context.Context, q teamevents.Querier, u auth.User, id string, now time.Time) (Report, error) {
	if err := s.member(ctx, q, u); err != nil {
		return Report{}, err
	}
	list, err := s.load(ctx, q, u.ID, now, `WHERE r.id = ?3`, id)
	if err == nil && len(list) == 0 {
		err = pages.ErrNotFound
	}
	if err != nil {
		return Report{}, err
	}
	return list[0], nil
}

// List returns the reports u made or belongs to, the running ones first. More tells that there are others after the last one.
func (s *Service) List(ctx context.Context, u auth.User) (out []Report, more bool, err error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return nil, false, err
	}
	out, err = s.load(ctx, s.d.DB, u.ID, s.d.Now(), `ORDER BY r.stopped_at IS NOT NULL, r.title, r.created_at, r.id LIMIT ?3`, MaxListed+1)
	if len(out) > MaxListed {
		return out[:MaxListed], true, err
	}
	return out, false, err
}

// Get returns a report with a day of answers, the last one when day is empty. Someone who was added later sees the days from
// then on; an earlier day is not found, as one on which nobody was asked.
func (s *Service) Get(ctx context.Context, u auth.User, id, day string) (Report, error) {
	now := s.d.Now()
	r, err := s.one(ctx, s.d.DB, u, id, now)
	if err != nil {
		return Report{}, err
	}
	if r.People, err = s.people(ctx, id); err != nil {
		return Report{}, err
	}
	d, err := s.day(ctx, s.d.DB, r, day, now)
	if errors.Is(err, pages.ErrNotFound) && day == "" {
		return r, nil
	}
	if err != nil {
		return Report{}, err
	}
	if d.Entries, err = s.entries(ctx, r.ID, d); err != nil {
		return Report{}, err
	}
	for i := range d.Entries {
		if d.Entries[i].ID == u.ID {
			d.Mine = &d.Entries[i]
		}
	}
	r.Day = &d
	return r, nil
}

func (s *Service) people(ctx context.Context, id string) ([]Person, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email FROM daily_report_people p JOIN users m ON m.id = p.user_id
		JOIN daily_report_access a ON a.report_id = p.report_id AND a.user_id = p.user_id WHERE p.report_id = ? ORDER BY 2, 3`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Name, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) day(ctx context.Context, q teamevents.Querier, r Report, day string, now time.Time) (Day, error) {
	rows, err := q.QueryContext(ctx, `SELECT d.day, d.questions, d.ends_at, COALESCE((SELECT max(x.day) FROM daily_report_days x WHERE x.report_id = d.report_id AND x.day < d.day AND x.day >= ?2), ''),
			COALESCE((SELECT min(x.day) FROM daily_report_days x WHERE x.report_id = d.report_id AND x.day > d.day), '')
		FROM daily_report_days d WHERE d.report_id = ?1 AND d.day >= ?2 AND (?3 = '' OR d.day = ?3) ORDER BY d.day DESC LIMIT 1`, r.ID, r.from, day)
	if err != nil {
		return Day{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Day{}, errors.Join(rows.Err(), pages.ErrNotFound)
	}
	var d Day
	var questions string
	var ends int64
	if err := rows.Scan(&d.Day, &questions, &ends, &d.Prev, &d.Next); err != nil {
		return Day{}, err
	}
	d.Ends, d.Open = time.Unix(ends, 0).UTC(), ends > now.Unix() && !r.Stopped
	return d, json.Unmarshal([]byte(questions), &d.Questions)
}

func (s *Service) entries(ctx context.Context, id string, d Day) ([]Entry, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email, a.away, a.answers, a.version FROM daily_report_answers a JOIN users m ON m.id = a.user_id
		WHERE a.report_id = ? AND a.day = ?
			AND (a.version > 0 OR EXISTS (SELECT 1 FROM daily_report_people p WHERE p.report_id = a.report_id AND p.user_id = a.user_id AND p.from_day <= a.day)) ORDER BY 2, 3`, id, d.Day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var x Entry
		var answers string
		if err := rows.Scan(&x.ID, &x.Name, &x.Email, &x.Away, &answers, &x.Version); err != nil {
			return nil, err
		}
		if x.Version > 0 {
			if err := json.Unmarshal([]byte(answers), &x.Answers); err != nil {
				return nil, err
			}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

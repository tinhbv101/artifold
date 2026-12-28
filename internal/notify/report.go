package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
)

// DropReport removes the notes of users about earlier days of a daily report.
func (s *Store) DropReport(ctx context.Context, tx *sql.Tx, id string, users []int64) error {
	b, err := json.Marshal(users)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notifications WHERE user_id IN (SELECT value FROM json_each(?1)) AND kind = ?2 AND CASE WHEN kind = ?2 THEN ref ->> '$.e' = ?3 AND ref ->> '$.w' = ?4 END`,
		string(b), KindEvent, id, ReportAsked)
	return err
}

func (r EventRef) reportPath() string {
	return ReportsPath + "/" + url.PathEscape(r.ID) + "?" + url.Values{"day": {r.Day}}.Encode()
}

// openReports adds the notes about a daily report that still waits for an answer of its person on that day.
func (s *Store) openReports(ctx context.Context, userID int64, refs map[string]EventRef, shown map[string]string) error {
	asked := map[[2]string][]string{}
	var ids []string
	for key, r := range refs {
		if r.What == ReportAsked {
			at := [2]string{r.ID, r.Day}
			asked[at], ids = append(asked[at], key), append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT a.report_id, a.day FROM daily_report_answers a JOIN daily_report_days d ON d.report_id = a.report_id AND d.day = a.day
			JOIN daily_reports r ON r.id = a.report_id JOIN daily_report_access t ON t.report_id = a.report_id AND t.user_id = a.user_id
		WHERE a.user_id = ?1 AND a.report_id IN (SELECT value FROM json_each(?2)) AND a.version = 0 AND a.away = 0 AND a.day >= t.from_day AND d.ends_at > ?3 AND r.stopped_at IS NULL`, userID, string(b), s.now().Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at [2]string
		if err := rows.Scan(&at[0], &at[1]); err != nil {
			return err
		}
		for _, key := range asked[at] {
			shown[key] = key
		}
	}
	return rows.Err()
}

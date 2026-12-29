package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"teampages/internal/live"
)

const sentKept = 30 * 24 * time.Hour

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// remember notes a stored response under the id its sender gave it; request is 0 for one without approval steps.
func (s *Service) remember(ctx context.Context, db execer, formID string, by live.Submitter, sum string, request int64) error {
	if by.SentID == "" {
		return nil
	}
	now := s.now()
	if _, err := db.ExecContext(ctx, `DELETE FROM form_sent WHERE sent_at < ?`, now.Add(-sentKept).Unix()); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO form_sent(form_id, user_id, sent_id, sent_sum, request_id, sent_at) VALUES (?, ?, ?, ?, NULLIF(?, 0), ?)`,
		formID, by.UserID, by.SentID, sum, request, now.Unix())
	return err
}

// sentBefore answers a response already stored under the same id of the same person as the first time, nil when there is none.
func (s *Service) sentBefore(ctx context.Context, formID string, by live.Submitter, answers map[string]json.RawMessage) (map[string]any, error) {
	if by.SentID == "" {
		return nil, nil
	}
	var result, request int64
	var first string
	err := s.db.QueryRowContext(ctx, `SELECT id, 0, sent_sum FROM form_quiz_results WHERE form_id = ?1 AND coalesce(user_id, 0) = ?2 AND sent_id = ?3 AND sent_id <> ''
		UNION ALL SELECT 0, coalesce(request_id, 0), sent_sum FROM form_sent WHERE form_id = ?1 AND user_id = ?2 AND sent_id = ?3`,
		formID, by.UserID, by.SentID).Scan(&result, &request, &first)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if (result != 0 || request != 0) && !by.Public && !by.Shell {
		return nil, nil
	}
	if sum, err := answersSum(answers); err != nil || sum != first {
		return nil, cmp.Or(err, errSentOther)
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return nil, err
	}
	f := Load(recs)
	reply := map[string]any{"ok": true, "confirm": cmp.Or(f.Settings.Confirm, defaultConfirm)}
	if text := leftOut(f.Fields, Shown(f.Fields, answers, f.takesFiles(by)), answers); text != "" {
		reply["note"] = text
	}
	if request != 0 {
		reply["approval"] = request
	}
	if result != 0 {
		q, err := loadQuiz(ctx, s.db, formID)
		if err != nil {
			return nil, err
		}
		if q.On {
			if reply["quiz"], err = s.ownResult(ctx, by.UserID, formID, q, result); err != nil {
				return nil, err
			}
		}
	}
	return reply, nil
}

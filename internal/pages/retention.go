package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"teampages/internal/auth"
)

const maxSettingDays = 3650

// TrashDays is the admin's trash auto-purge setting in days; 0 keeps the configured default.
func (s *Service) TrashDays(ctx context.Context) (int, error) {
	var d int
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = 'trash_days'`).Scan(&d)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return d, err
}

func (s *Service) SetTrashDays(ctx context.Context, u auth.User, days int) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	if days < 0 || days > maxSettingDays {
		return fmt.Errorf("%w: số ngày phải từ 0 đến %d", ErrInvalid, maxSettingDays)
	}
	var err error
	if days == 0 {
		_, err = s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key = 'trash_days'`)
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT INTO app_settings(key, value) VALUES ('trash_days', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, days)
	}
	if err != nil {
		return err
	}
	s.audit(ctx, u.ID, "trash_days", "", map[string]any{"days": days})
	return nil
}

// TrashRetention is how long trashed pages are kept: the admin setting, or def when it is unset or unreadable.
func (s *Service) TrashRetention(ctx context.Context, def time.Duration) time.Duration {
	d, err := s.TrashDays(ctx)
	if err != nil || d == 0 {
		return def
	}
	return time.Duration(d) * 24 * time.Hour
}

type Retention struct{ Days, GraceDays int }

// SetRetention turns a workspace's policy on (days > 0) or off (days == 0): pages untouched for days get a warning
// to their owner, then go to the trash grace days later unless edited meanwhile.
func (s *Service) SetRetention(ctx context.Context, u auth.User, workspaceID int64, days, grace int) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	if days != 0 && (days < 0 || days > maxSettingDays || grace < 1 || grace > maxSettingDays) {
		return fmt.Errorf("%w: số ngày và thời gian chờ phải từ 1 đến %d", ErrInvalid, maxSettingDays)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM retention_warnings WHERE page_id IN (SELECT id FROM pages WHERE workspace_id = ?)`,
		workspaceID); err != nil {
		return err
	}
	if days == 0 {
		_, err = tx.ExecContext(ctx, `DELETE FROM workspace_retention WHERE workspace_id = ?`, workspaceID)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO workspace_retention(workspace_id, days, grace_days) VALUES (?, ?, ?)
			ON CONFLICT(workspace_id) DO UPDATE SET days = excluded.days, grace_days = excluded.grace_days`, workspaceID, days, grace)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "workspace_retention", "", map[string]any{"workspace": workspaceID, "days": days, "grace_days": grace})
	return nil
}

func (s *Service) Retentions(ctx context.Context) (map[int64]Retention, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id, days, grace_days FROM workspace_retention`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]Retention{}
	for rows.Next() {
		var id int64
		var r Retention
		if err := rows.Scan(&id, &r.Days, &r.GraceDays); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// OnRetentionWarning registers fn to run when a page is first warned; trashAt is the earliest it may be trashed,
// or zero for a locked page, which is never trashed by a policy.
func (s *Service) OnRetentionWarning(fn func(pageID string, ownerID int64, trashAt time.Time)) {
	s.onRetention = fn
}

const lastTouch = `max(p.updated_at, coalesce((SELECT max(r.updated_at) FROM live_records r WHERE r.page_id = p.id), 0))`

type retentionPage struct {
	id       string
	owner    int64
	touched  int64
	warnedAt sql.NullInt64
	locked   bool
	policy   Retention
}

// ApplyRetention runs every workspace policy once: it warns owners of newly stale pages, forgets warnings of pages
// edited since, and moves pages whose grace period has passed to the trash, except locked ones. It never deletes a page.
func (s *Service) ApplyRetention(ctx context.Context) (warned, trashed int, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.owner_id, `+lastTouch+`, w.warned_at, p.locked_at IS NOT NULL, r.days, r.grace_days
		FROM pages p JOIN workspace_retention r ON r.workspace_id = p.workspace_id
		LEFT JOIN retention_warnings w ON w.page_id = p.id
		WHERE p.deleted_at IS NULL ORDER BY p.id`)
	if err != nil {
		return 0, 0, err
	}
	var list []retentionPage
	for rows.Next() {
		var p retentionPage
		if err := rows.Scan(&p.id, &p.owner, &p.touched, &p.warnedAt, &p.locked, &p.policy.Days, &p.policy.GraceDays); err != nil {
			rows.Close()
			return 0, 0, err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	now := s.now()
	day := int64(24 * time.Hour / time.Second)
	var errs []error
	for _, p := range list {
		stale := p.touched <= now.Unix()-int64(p.policy.Days)*day
		switch {
		case p.warnedAt.Valid && (!stale || p.touched > p.warnedAt.Int64):
			_, err := s.db.ExecContext(ctx, `DELETE FROM retention_warnings WHERE page_id = ?`, p.id)
			errs = append(errs, err)
		case p.warnedAt.Valid && p.locked:
		case p.warnedAt.Valid && p.warnedAt.Int64 <= now.Unix()-int64(p.policy.GraceDays)*day:
			if err := s.trashUnlocked(ctx, p.id, p.owner); err != nil {
				errs = append(errs, err)
				continue
			}
			trashed++
			s.audit(ctx, p.owner, "retention_trash", p.id, map[string]any{"days": p.policy.Days})
		case stale && !p.warnedAt.Valid:
			res, err := s.db.ExecContext(ctx, `INSERT INTO retention_warnings(page_id, warned_at) SELECT id, ? FROM pages WHERE id = ? AND owner_id = ?`, now.Unix(), p.id, p.owner)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				errs = append(errs, err)
				continue
			}
			warned++
			if s.onRetention != nil {
				trashAt := now.Add(time.Duration(p.policy.GraceDays) * 24 * time.Hour)
				if p.locked {
					trashAt = time.Time{}
				}
				s.onRetention(p.id, p.owner, trashAt)
			}
		}
	}
	return warned, trashed, errors.Join(errs...)
}

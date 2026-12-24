package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"teampages/internal/auth"
)

var ErrQuota = errors.New("vượt hạn mức dung lượng")

// QuotaError is a write refused by the page owner's storage quota; it matches ErrQuota and ErrInvalid.
type QuotaError struct{ Used, Limit int64 }

func (e *QuotaError) Error() string {
	return fmt.Sprintf("chủ trang đã dùng hết dung lượng được cấp (%s trên %s); hãy xoá bớt trang hoặc nhờ quản trị viên tăng hạn mức",
		HumanBytes(e.Used), HumanBytes(e.Limit))
}

func (e *QuotaError) Is(target error) bool { return target == ErrQuota || target == ErrInvalid }

const usageSQL = `coalesce((SELECT sum(v.size_bytes) FROM page_versions v JOIN pages p ON p.id = v.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(ls.bytes) FROM live_stores ls JOIN pages p ON p.id = ls.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(length(CAST(d.base AS BLOB)) + length(CAST(d.records AS BLOB))) FROM live_drafts d JOIN pages p ON p.id = d.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(a.size) FROM attachments a JOIN pages p ON p.id = a.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(f.size) FROM form_files f JOIN pages p ON p.id = f.form_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0)`

type UserUsage struct {
	ID          int64
	Email, Name string
	Used, Quota int64
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Usage is the bytes of the user's untrashed pages: every stored version, live data, private drafts, attachments and files sent to forms.
func (s *Service) Usage(ctx context.Context, userID int64) (int64, error) {
	return usageIn(ctx, s.db, userID)
}

func usageIn(ctx context.Context, q rowQuerier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT `+usageSQL+` FROM users u WHERE u.id = ?`, userID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// Quota is the user's storage limit in bytes; 0 means unlimited.
func (s *Service) Quota(ctx context.Context, userID int64) (int64, error) {
	return quotaIn(ctx, s.db, userID)
}

func quotaIn(ctx context.Context, q rowQuerier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT max_bytes FROM user_quotas WHERE user_id = ?`, userID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// SetQuota is the admin's per-user limit; 0 removes it.
func (s *Service) SetQuota(ctx context.Context, u auth.User, userID, maxBytes int64) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	if maxBytes < 0 {
		return fmt.Errorf("%w: hạn mức không được âm", ErrInvalid)
	}
	var err error
	if maxBytes == 0 {
		_, err = s.db.ExecContext(ctx, `DELETE FROM user_quotas WHERE user_id = ?`, userID)
	} else {
		_, err = s.db.ExecContext(ctx, `INSERT INTO user_quotas(user_id, max_bytes) VALUES (?, ?)
			ON CONFLICT(user_id) DO UPDATE SET max_bytes = excluded.max_bytes`, userID, maxBytes)
	}
	if err != nil {
		return err
	}
	s.audit(ctx, u.ID, "quota_set", "", map[string]any{"user": userID, "bytes": maxBytes})
	return nil
}

// Usages lists every user's usage and quota for the admin, biggest first.
func (s *Service) Usages(ctx context.Context, u auth.User) ([]UserUsage, error) {
	if !u.IsAdmin {
		return nil, ErrForbidden
	}
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.email, u.name, `+usageSQL+` AS used, coalesce(q.max_bytes, 0)
		FROM users u LEFT JOIN user_quotas q ON q.user_id = u.id ORDER BY used DESC, u.email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserUsage
	for rows.Next() {
		var x UserUsage
		if err := rows.Scan(&x.ID, &x.Email, &x.Name, &x.Used, &x.Quota); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Service) checkQuota(ctx context.Context, ownerID, extra int64) error {
	return checkQuotaIn(ctx, s.db, ownerID, extra)
}

func checkQuotaIn(ctx context.Context, q rowQuerier, ownerID, extra int64) error {
	limit, err := quotaIn(ctx, q, ownerID)
	if err != nil || limit == 0 {
		return err
	}
	used, err := usageIn(ctx, q, ownerID)
	if err != nil {
		return err
	}
	if used+extra > limit {
		return &QuotaError{Used: used, Limit: limit}
	}
	return nil
}

// CheckLiveQuota refuses live writes while the page owner is at or over quota.
func (s *Service) CheckLiveQuota(ctx context.Context, pageID string) error {
	var owner int64
	if err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM pages WHERE id = ?`, pageID).Scan(&owner); err != nil {
		return err
	}
	return s.checkQuota(ctx, owner, 1)
}

// HumanBytes formats a size for messages.
func HumanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func filesBytes(files []File) int64 {
	var n int64
	for _, f := range files {
		n += int64(len(f.Data))
	}
	return n
}

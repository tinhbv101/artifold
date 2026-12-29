package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"teampages/internal/auth"
)

var ErrQuota = errors.New("vượt hạn mức dung lượng")

// QuotaError is a write refused by the page owner's storage quota; it matches ErrQuota and ErrInvalid. With Restoring, Used counts
// the page that would come back from the trash.
type QuotaError struct {
	Used, Limit int64
	Restoring   bool
}

func (e *QuotaError) Error() string {
	if e.Restoring {
		return fmt.Sprintf("khôi phục trang này sẽ vượt dung lượng được cấp (%s trên %s); hãy xoá bớt trang khác hoặc phiên bản cũ, hoặc nhờ quản trị viên tăng hạn mức",
			HumanBytes(e.Used), HumanBytes(e.Limit))
	}
	return fmt.Sprintf("chủ trang đã dùng hết dung lượng được cấp (%s trên %s); hãy xoá bớt trang hoặc phiên bản cũ, hoặc nhờ quản trị viên tăng hạn mức",
		HumanBytes(e.Used), HumanBytes(e.Limit))
}

func (e *QuotaError) Is(target error) bool { return target == ErrQuota || target == ErrInvalid }

const (
	usageSQL = `coalesce((SELECT sum(v.size_bytes) FROM page_versions v JOIN pages p ON p.id = v.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(ls.bytes) FROM live_stores ls JOIN pages p ON p.id = ls.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(octet_length(d.base) + octet_length(d.records)) FROM live_drafts d JOIN pages p ON p.id = d.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(a.size) FROM attachments a JOIN pages p ON p.id = a.page_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0) +
	coalesce((SELECT sum(f.size) FROM form_files f JOIN pages p ON p.id = f.form_id
		WHERE p.owner_id = u.id AND p.deleted_at IS NULL), 0)`
	limitSQL = `coalesce(q.max_bytes, (SELECT value FROM app_settings WHERE key = 'default_quota'), 0)`
)

// noQuota is the stored limit of a user the default does not hold for.
const noQuota = math.MaxInt64

var trashSQL = strings.ReplaceAll(usageSQL, "p.deleted_at IS NULL", "p.deleted_at IS NOT NULL")

// Storage is what a user has used of their quota, in bytes; a Quota of 0 means unlimited.
type Storage struct{ Used, Quota int64 }

const nearlyFull = 80

func (s Storage) Percent() int {
	if s.Quota == 0 {
		return 0
	}
	return int(s.Used * 100 / s.Quota)
}

func (s Storage) High() bool { return s.Percent() >= nearlyFull }

func (s Storage) Full() bool { return s.Quota > 0 && s.Used >= s.Quota }

// UserUsage is one row of the admin's list. Own says that the quota was set for this user; Trash is what their trashed pages take.
type UserUsage struct {
	ID          int64
	Email, Name string
	Storage
	Own   bool
	Trash int64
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

// Storage is the user's usage and quota.
func (s *Service) Storage(ctx context.Context, userID int64) (st Storage, err error) {
	if st.Used, err = s.Usage(ctx, userID); err == nil {
		st.Quota, err = s.Quota(ctx, userID)
	}
	return st, err
}

// Quota is the user's storage limit in bytes, their own or else the default; 0 means unlimited.
func (s *Service) Quota(ctx context.Context, userID int64) (int64, error) {
	return quotaIn(ctx, s.db, userID)
}

func quotaIn(ctx context.Context, q rowQuerier, userID int64) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT `+limitSQL+` FROM (SELECT 1) LEFT JOIN user_quotas q ON q.user_id = ?`, userID).Scan(&n)
	return shownQuota(n), err
}

func shownQuota(stored int64) int64 {
	if stored == noQuota {
		return 0
	}
	return stored
}

// DefaultQuota is the limit of every user without their own; 0 means unlimited.
func (s *Service) DefaultQuota(ctx context.Context) (n int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT coalesce((SELECT value FROM app_settings WHERE key = 'default_quota'), 0)`).Scan(&n)
	return n, err
}

// SetDefaultQuota is the admin's limit for every user without their own; 0 removes it.
func (s *Service) SetDefaultQuota(ctx context.Context, u auth.User, maxBytes int64) error {
	if err := maySetQuota(u, maxBytes); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(key, value) VALUES ('default_quota', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, maxBytes); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "quota_default", "", map[string]any{"bytes": maxBytes})
	return nil
}

// UseDefaultQuota drops the user's own limit.
func (s *Service) UseDefaultQuota(ctx context.Context, u auth.User, userID int64) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_quotas WHERE user_id = ?`, userID); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "quota_reset", "", map[string]any{"user": userID})
	return nil
}

func maySetQuota(u auth.User, maxBytes int64) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	if maxBytes < 0 {
		return fmt.Errorf("%w: hạn mức không được âm", ErrInvalid)
	}
	return nil
}

// SetQuota is the admin's own limit for one user; 0 frees them of any, the default included.
func (s *Service) SetQuota(ctx context.Context, u auth.User, userID, maxBytes int64) error {
	if err := maySetQuota(u, maxBytes); err != nil {
		return err
	}
	stored := maxBytes
	if stored == 0 {
		stored = noQuota
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO user_quotas(user_id, max_bytes) VALUES (?, ?)
		ON CONFLICT(user_id) DO UPDATE SET max_bytes = excluded.max_bytes`, userID, stored); err != nil {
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
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.email, u.name, `+usageSQL+` AS used, `+trashSQL+`, `+limitSQL+`, q.user_id IS NOT NULL
		FROM users u LEFT JOIN user_quotas q ON q.user_id = u.id ORDER BY used DESC, u.email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserUsage
	for rows.Next() {
		var x UserUsage
		if err := rows.Scan(&x.ID, &x.Email, &x.Name, &x.Used, &x.Trash, &x.Quota, &x.Own); err != nil {
			return nil, err
		}
		x.Quota = shownQuota(x.Quota)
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

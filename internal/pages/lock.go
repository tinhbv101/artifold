package pages

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"teampages/internal/auth"
)

// ErrLocked refuses a change of the content of a locked page. It wraps neither ErrForbidden nor ErrNotFound: the writer's
// right is unchanged and the same write works after unlocking.
var ErrLocked = errors.New("trang đã chốt; hãy mở chốt trước khi sửa")

// ErrTooFast refuses to lock, unlock or copy a page again so soon.
var ErrTooFast = errors.New("thao tác quá nhanh, hãy thử lại")

const lockTurnsPerMinute = 10

// CheckUnlocked refuses with ErrLocked while the page is locked; q is the transaction that makes the write.
func CheckUnlocked(ctx context.Context, q rowQuerier, id string) error {
	var locked bool
	err := q.QueryRowContext(ctx, `SELECT locked_at IS NOT NULL FROM pages WHERE id = ?`, id).Scan(&locked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err == nil && locked:
		return ErrLocked
	}
	return err
}

// FormLocks tells whether a form and its answer sheet are locked; either one stops new answers.
func FormLocks(ctx context.Context, q rowQuerier, formID string) (form, sheet bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT p.locked_at IS NOT NULL, s.locked_at IS NOT NULL FROM pages p
		LEFT JOIN form_sheets l ON l.form_id = p.id LEFT JOIN pages s ON s.id = l.sheet_id WHERE p.id = ?`, formID).Scan(&form, &sheet)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, ErrNotFound
	}
	return form, sheet, err
}

// OnLock registers fn to run after p was locked or unlocked, once its open tabs are told.
func (s *Service) OnLock(fn func(p Page, locked bool)) { s.onLock = fn }

func (p Page) mayLock(u auth.User) bool {
	return p.DeletedAt == nil && (p.MyRole == RoleOwner || p.EditorsLock && p.MyRole == RoleEdit && !u.External)
}

func (p Page) mayUnlock(u auth.User) bool {
	return p.DeletedAt == nil && (p.MyRole == RoleOwner || p.MyRole == RoleEdit && p.LockedByID == u.ID && !u.External)
}

// Lock stops every change of a page's content. The owner may, and an editor when the owner allows it. Locking a locked
// page changes nothing, except that the owner takes over the lock of someone else.
func (s *Service) Lock(ctx context.Context, u auth.User, id string) error {
	return s.setLock(ctx, u, id, true)
}

// Unlock lets the content change again. The owner may, and an editor for a lock of their own.
func (s *Service) Unlock(ctx context.Context, u auth.User, id string) error {
	return s.setLock(ctx, u, id, false)
}

func (s *Service) setLock(ctx context.Context, u auth.User, id string, on bool) error {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return err
	}
	may, action := p.mayUnlock, "unlock"
	query, args := `UPDATE pages SET locked_at = NULL, locked_by = NULL WHERE id = ? AND deleted_at IS NULL AND locked_at IS NOT NULL
		AND (owner_id = ? OR locked_by = ?)`, []any{id, u.ID, u.ID}
	if on {
		may, action = p.mayLock, "lock"
		query, args = `UPDATE pages SET locked_at = ?, locked_by = ? WHERE id = ? AND deleted_at IS NULL
			AND (owner_id = ? OR editors_lock AND locked_at IS NULL)`, []any{s.now().Unix(), u.ID, id, u.ID}
	}
	switch {
	case p.DeletedAt != nil:
		return ErrNotFound
	case !on && p.LockedAt == nil && p.MyRole >= RoleEdit:
		return nil
	case !may(u):
		return ErrForbidden
	case on && p.LockedAt != nil && (p.MyRole != RoleOwner || p.LockedByID == u.ID):
		return nil
	case !s.lockTurns.Allow(fmt.Sprint(u.ID, id)):
		return ErrTooFast
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrForbidden)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM retention_warnings WHERE page_id = ?`, id); err != nil {
		return err
	}
	if !on {
		if _, err := tx.ExecContext(ctx, `UPDATE live_drafts SET used_at = max(used_at, ?) WHERE page_id = ?`, s.now().Unix(), id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, u.ID, action, id, nil)
	if s.onAccess != nil {
		s.onAccess(id)
	}
	if s.onLock != nil {
		s.onLock(p, on)
	}
	return nil
}

// SetEditorsLock lets the page's editors lock it too, or only the owner.
func (s *Service) SetEditorsLock(ctx context.Context, u auth.User, id string, on bool) error {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return ErrNotFound
	}
	if err := s.asOwner(ctx, u, id, `UPDATE pages SET editors_lock = ? WHERE id = ?`, on, id); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "lock_editors", id, map[string]any{"on": on})
	return nil
}

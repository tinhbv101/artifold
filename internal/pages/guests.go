package pages

import (
	"context"
	"fmt"
	"net/mail"
	"slices"
	"time"

	"teampages/internal/auth"
)

// GuestRoles are what an invite can grant: view, comment (view plus comments) or edit.
var GuestRoles = []string{"view", "comment", "edit"}

const maxGuestInvite = 365 * 24 * time.Hour

type GuestInvite struct {
	PageID, PageTitle string
	Email, Role       string
	InvitedBy         string
	CreatedAt         time.Time
	ExpiresAt         time.Time
	Expired           bool
}

func validGuestEmail(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Address == email && a.Name == ""
}

// InviteGuest lets an owner or editor give an email outside the whitelist access to one page until expires.
func (s *Service) InviteGuest(ctx context.Context, u auth.User, id, email, role string, expires time.Time) error {
	if u.External {
		return ErrForbidden
	}
	if _, err := s.authorize(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	email = auth.NormalizeEmail(email)
	if !validGuestEmail(email) {
		return fmt.Errorf("%w: email không hợp lệ", ErrInvalid)
	}
	if !slices.Contains(GuestRoles, role) {
		return fmt.Errorf("%w: quyền %q", ErrInvalid, role)
	}
	now := s.now()
	if !expires.After(now) || expires.Sub(now) > maxGuestInvite {
		return fmt.Errorf("%w: hạn mời phải trong vòng một năm tới", ErrInvalid)
	}
	member, err := s.users.IsAllowed(ctx, email)
	if err != nil {
		return err
	}
	if member {
		return fmt.Errorf("%w: %s đã là thành viên, hãy chia sẻ trực tiếp", ErrInvalid, email)
	}
	var owns bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pages p JOIN users u ON u.id = p.owner_id WHERE u.email = ?)`,
		email).Scan(&owns); err != nil {
		return err
	}
	if owns {
		return fmt.Errorf("%w: %s còn sở hữu trang, hãy thêm lại vào danh sách thành viên", ErrInvalid, email)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(page_id, email) DO NOTHING`, id, email, role, u.ID, now.Unix(), expires.Unix())
	if err != nil {
		return err
	}
	added, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if added == 0 {
		if _, err := s.db.ExecContext(ctx, `UPDATE page_guests SET role = ?, expires_at = ?, invited_by = ? WHERE page_id = ? AND email = ?`,
			role, expires.Unix(), u.ID, id, email); err != nil {
			return err
		}
	}
	s.accessChanged(id)
	s.audit(ctx, u.ID, "guest_invite", id, map[string]any{"email": email, "role": role, "expires_at": expires.Unix()})
	if added > 0 && s.onShare != nil {
		s.onShare(id, u, email)
	}
	return nil
}

// RevokeGuest removes a page's invite; owners and editors may revoke.
func (s *Service) RevokeGuest(ctx context.Context, u auth.User, id, email string) error {
	if u.External {
		return ErrForbidden
	}
	if _, err := s.authorize(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	email = auth.NormalizeEmail(email)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM page_guests WHERE page_id = ? AND email = ?`, id, email); err != nil {
		return err
	}
	s.accessChanged(id)
	s.audit(ctx, u.ID, "guest_revoke", id, map[string]any{"email": email})
	return nil
}

const guestSelect = `SELECT g.page_id, p.title, g.email, g.role, i.email, g.created_at, g.expires_at, g.expires_at <= unixepoch()
	FROM page_guests g JOIN pages p ON p.id = g.page_id JOIN users i ON i.id = g.invited_by `

func (s *Service) guests(ctx context.Context, where string, args ...any) ([]GuestInvite, error) {
	rows, err := s.db.QueryContext(ctx, guestSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GuestInvite
	for rows.Next() {
		var g GuestInvite
		var created, expires int64
		if err := rows.Scan(&g.PageID, &g.PageTitle, &g.Email, &g.Role, &g.InvitedBy, &created, &expires, &g.Expired); err != nil {
			return nil, err
		}
		g.CreatedAt, g.ExpiresAt = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
		out = append(out, g)
	}
	return out, rows.Err()
}

// PageGuests lists a page's invites for its owner and editors.
func (s *Service) PageGuests(ctx context.Context, u auth.User, id string) ([]GuestInvite, error) {
	if u.External {
		return nil, ErrForbidden
	}
	if _, err := s.authorize(ctx, u, id, RoleEdit); err != nil {
		return nil, err
	}
	return s.guests(ctx, `WHERE g.page_id = ? ORDER BY g.email`, id)
}

// AllGuests lists every invite for the admin.
func (s *Service) AllGuests(ctx context.Context, u auth.User) ([]GuestInvite, error) {
	if !u.IsAdmin {
		return nil, ErrForbidden
	}
	return s.guests(ctx, `ORDER BY g.email, p.title, g.page_id`)
}

// RevokeGuestEverywhere is the admin's removal of all of an email's invites and sessions.
func (s *Service) RevokeGuestEverywhere(ctx context.Context, u auth.User, email string) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	email = auth.NormalizeEmail(email)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `DELETE FROM page_guests WHERE email = ? RETURNING page_id`, email)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE email = ?)
		AND NOT EXISTS (SELECT 1 FROM allowed_emails WHERE email = ?)`, email, email); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM poll_votes WHERE anon = 0 AND user_id IN (SELECT id FROM users WHERE email = ?1)
		AND NOT EXISTS (SELECT 1 FROM allowed_emails WHERE email = ?1)`, email); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range ids {
		s.accessChanged(id)
	}
	s.audit(ctx, u.ID, "guest_revoke_all", "", map[string]any{"email": email})
	return nil
}

// IsExternal reports whether the user is a guest.
func (s *Service) IsExternal(ctx context.Context, uid int64) (bool, error) {
	u, err := s.users.UserByID(ctx, uid)
	return u.External, err
}

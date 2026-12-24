package pages

import (
	"context"
	"database/sql"
	"fmt"

	"teampages/internal/auth"
)

type Share struct {
	Email string
	Role  Role
}

func (s *Service) ListShares(ctx context.Context, u auth.User, id string) ([]Share, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT email, role FROM page_shares WHERE page_id = ? ORDER BY email`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		var sh Share
		var role sql.NullString
		if err := rows.Scan(&sh.Email, &role); err != nil {
			return nil, err
		}
		sh.Role = roleOrNone(role)
		out = append(out, sh)
	}
	return out, rows.Err()
}

// SetShare grants or changes a role; the email must be whitelisted to catch typos.
func (s *Service) SetShare(ctx context.Context, u auth.User, id, email string, r Role) error {
	return s.share(ctx, u, id, email, r, func(*sql.Tx) error { return nil })
}

// share is SetShare with first, which runs in the same transaction before the change; its error stops the change.
func (s *Service) share(ctx context.Context, u auth.User, id, email string, r Role, first func(*sql.Tx) error) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	if r != RoleView && r != RoleEdit {
		return fmt.Errorf("%w: cannot share as %v", ErrInvalid, r)
	}
	email = auth.NormalizeEmail(email)
	ok, err := s.users.IsAllowed(ctx, email)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %q is not on the whitelist", ErrInvalid, email)
	}
	// Insert first so only a row that did not exist counts as new access.
	var added int64
	if _, err := s.changeAudience(ctx, u, id, nil, nil, func(tx *sql.Tx) error {
		if err := first(tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO page_shares(page_id, email, role) VALUES (?, ?, ?)
			ON CONFLICT(page_id, email) DO NOTHING`, id, email, r.String())
		if err != nil {
			return err
		}
		if added, err = res.RowsAffected(); err != nil || added > 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE page_shares SET role = ? WHERE page_id = ? AND email = ?`, r.String(), id, email)
		return err
	}); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "share", id, map[string]any{"email": email, "role": r.String()})
	if added > 0 && s.onShare != nil {
		s.onShare(id, u, email)
	}
	return nil
}

func (s *Service) RemoveShare(ctx context.Context, u auth.User, id, email string) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	if err := s.asOwner(ctx, u, id, `DELETE FROM page_shares WHERE page_id = ? AND email = ?`, id, auth.NormalizeEmail(email)); err != nil {
		return err
	}
	s.accessChanged(id)
	s.audit(ctx, u.ID, "unshare", id, map[string]any{"email": auth.NormalizeEmail(email)})
	return nil
}

// SetTeamAccess sets what every whitelisted user gets; RoleNone turns it off.
func (s *Service) SetTeamAccess(ctx context.Context, u auth.User, id string, r Role) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	var team sql.NullString
	switch r {
	case RoleNone:
	case RoleView, RoleEdit:
		team = sql.NullString{String: r.String(), Valid: true}
	default:
		return fmt.Errorf("%w: team access %v", ErrInvalid, r)
	}
	if _, err := s.changeAudience(ctx, u, id, nil, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET team_access = ? WHERE id = ?`, team, id)
		return err
	}); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "team_access", id, map[string]any{"role": r.String()})
	return nil
}

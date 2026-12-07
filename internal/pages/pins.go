package pages

import (
	"context"

	"teampages/internal/auth"
)

// Pin adds or removes the page from the user's pins; anyone who can view a page may pin it.
func (s *Service) Pin(ctx context.Context, u auth.User, id string, on bool) error {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return err
	}
	if !on {
		_, err = s.db.ExecContext(ctx, `DELETE FROM page_pins WHERE user_id = ? AND page_id = ?`, u.ID, id)
		return err
	}
	if p.DeletedAt != nil {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO page_pins(user_id, page_id, created_at) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`, u.ID, id, s.now().Unix())
	return err
}

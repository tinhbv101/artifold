package pages

import (
	"context"
	"slices"

	"teampages/internal/auth"
)

// StillEditor refuses with ErrForbidden unless userID, who is no guest, may edit the page; q is the transaction that makes the write.
func StillEditor(ctx context.Context, q rowQuerier, id string, userID int64) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_access a JOIN pages p ON p.id = a.page_id
		WHERE a.page_id = ?1 AND a.user_id = ?2 AND a.rank >= ?3 AND a.via NOT IN ('guest', 'guest_view') AND p.deleted_at IS NULL)`, id, userID, RoleEdit).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

// Editors lists the members, guests aside, who may edit an untrashed page.
func (s *Service) Editors(ctx context.Context, pageID string) ([]auth.User, error) {
	viewers, err := s.Viewers(ctx, pageID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT user_id FROM page_access WHERE page_id = ? AND rank >= ?`, pageID, RoleEdit)
	if err != nil {
		return nil, err
	}
	ids, err := scanIDs(rows)
	return slices.DeleteFunc(viewers, func(u auth.User) bool { return u.External || !slices.Contains(ids, u.ID) }), err
}

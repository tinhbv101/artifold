package pages

import (
	"context"

	"teampages/internal/auth"
)

const maxVisits = 20

func (s *Service) Visit(ctx context.Context, u auth.User, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO page_visits(user_id, page_id, at) VALUES (?, ?, ?)
		ON CONFLICT (user_id, page_id) DO UPDATE SET at = excluded.at`, u.ID, id, s.now().UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_visits WHERE user_id = ? AND page_id NOT IN
		(SELECT page_id FROM page_visits WHERE user_id = ? ORDER BY at DESC, page_id LIMIT ?)`, u.ID, u.ID, maxVisits); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Recent(ctx context.Context, u auth.User, limit int) ([]Page, error) {
	rows, err := s.db.QueryContext(ctx, pageSelect+`JOIN page_visits v ON v.page_id = p.id AND v.user_id = ?
		WHERE `+tabWhere[TabAll]+` ORDER BY v.at DESC, p.id LIMIT ?`,
		auth.NormalizeEmail(u.Email), u.ID, u.ID, u.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Page
	for rows.Next() {
		p, err := scanPage(rows, u)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, s.attachOrganize(ctx, out)
}

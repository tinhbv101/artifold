package pages

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"teampages/internal/auth"
)

const (
	maxViews         = 30
	maxViewNameRunes = 60
)

type View struct {
	ID          int64
	Name, Query string
}

func (s *Service) Views(ctx context.Context, u auth.User) ([]View, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, filter FROM saved_views WHERE user_id = ? ORDER BY name, id`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []View{}
	for rows.Next() {
		var v View
		if err := rows.Scan(&v.ID, &v.Name, &v.Query); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) SaveView(ctx context.Context, u auth.User, name, query string) (View, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxViewNameRunes {
		return View{}, fmt.Errorf("%w: view name must be 1-%d characters", ErrInvalid, maxViewNameRunes)
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return View{}, fmt.Errorf("%w: filter is not a query string", ErrInvalid)
	}
	f, err := ParseFilter(q)
	if err != nil {
		return View{}, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM saved_views WHERE user_id = ? AND name <> ?`, u.ID, name).Scan(&n); err != nil {
		return View{}, err
	}
	if n >= maxViews {
		return View{}, fmt.Errorf("%w: at most %d views", ErrInvalid, maxViews)
	}
	v := View{Name: name, Query: f.Values().Encode()}
	err = s.db.QueryRowContext(ctx, `INSERT INTO saved_views(user_id, name, filter, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, name) DO UPDATE SET filter = excluded.filter RETURNING id`, u.ID, name, v.Query, s.now().Unix()).Scan(&v.ID)
	return v, err
}

func (s *Service) DeleteView(ctx context.Context, u auth.User, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM saved_views WHERE id = ? AND user_id = ?`, id, u.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

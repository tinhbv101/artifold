package pages

import (
	"context"
	"fmt"
	"time"

	"teampages/internal/auth"
)

type Version struct {
	Number      int
	AuthorEmail string
	CreatedAt   time.Time
	SizeBytes   int64
}

// ListVersions returns the page's versions, newest first.
func (s *Service) ListVersions(ctx context.Context, u auth.User, id string) ([]Version, error) {
	if _, err := s.authorize(ctx, u, id, RoleView); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT v.version, u.email, v.created_at, v.size_bytes
		FROM page_versions v JOIN users u ON u.id = v.created_by WHERE v.page_id = ? ORDER BY v.version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		var created int64
		if err := rows.Scan(&v.Number, &v.AuthorEmail, &created, &v.SizeBytes); err != nil {
			return nil, err
		}
		v.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

// RestoreVersion publishes a copy of an older version as the new current one.
func (s *Service) RestoreVersion(ctx context.Context, u auth.User, id string, version int) (Page, error) {
	p, err := s.authorize(ctx, u, id, RoleEdit)
	if err != nil {
		return Page{}, err
	}
	if version < 1 || p.DeletedAt != nil {
		return Page{}, ErrNotFound
	}
	if version == p.CurrentVersion {
		return Page{}, fmt.Errorf("%w: v%d is already the current version", ErrInvalid, version)
	}
	files, err := s.ReadFiles(ctx, u, id, version)
	if err != nil {
		return Page{}, err
	}
	return s.NewVersion(ctx, u, id, p.CurrentVersion, files, nil)
}

package pages

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"

	"teampages/internal/auth"
)

// PublicPage is what an anonymous visitor of a public link may know about a page.
type PublicPage struct {
	ID, Title      string
	CurrentVersion int
}

// PublicLink returns the page's public link token, or "" when the link is off.
func (s *Service) PublicLink(ctx context.Context, u auth.User, id string) (string, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return "", err
	}
	var tok string
	err := s.db.QueryRowContext(ctx, `SELECT token FROM page_links WHERE page_id = ?`, id).Scan(&tok)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return tok, err
}

// EnablePublicLink keeps a live token; after a revoke it issues a fresh one, so a revoked link never works again.
func (s *Service) EnablePublicLink(ctx context.Context, u auth.User, id string) (string, error) {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return "", err
	}
	if p.DeletedAt != nil {
		return "", ErrNotFound
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO page_links(page_id, token, created_at) VALUES (?, ?, ?)
		ON CONFLICT(page_id) DO NOTHING`, id, tok, s.now().Unix()); err != nil {
		return "", err
	}
	err = s.db.QueryRowContext(ctx, `SELECT token FROM page_links WHERE page_id = ?`, id).Scan(&tok)
	return tok, err
}

func (s *Service) DisablePublicLink(ctx context.Context, u auth.User, id string) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM page_links WHERE page_id = ?`, id)
	return err
}

// PublicPage resolves a public link token without a user; trashed pages are not served.
func (s *Service) PublicPage(ctx context.Context, token string) (PublicPage, error) {
	var p PublicPage
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.title, p.current_version FROM page_links l
		JOIN pages p ON p.id = l.page_id WHERE l.token = ? AND p.deleted_at IS NULL`, token).
		Scan(&p.ID, &p.Title, &p.CurrentVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicPage{}, ErrNotFound
	}
	return p, err
}


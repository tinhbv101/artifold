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
	LiveKind       string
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
	if err != nil {
		return err
	}
	s.accessChanged(id)
	return nil
}

// PublicPage resolves a public link token without a user; trashed pages are not served.
func (s *Service) PublicPage(ctx context.Context, token string) (PublicPage, error) {
	var p PublicPage
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.title, p.current_version, p.live_kind FROM page_links l
		JOIN pages p ON p.id = l.page_id WHERE l.token = ? AND p.deleted_at IS NULL`, token).
		Scan(&p.ID, &p.Title, &p.CurrentVersion, &p.LiveKind)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicPage{}, ErrNotFound
	}
	return p, err
}

// PublicLiveKind returns a page's live kind for a public-link viewer: ErrNotFound unless the page is
// untrashed and its public link is still on, so disabling the link also stops stream reconnects.
func (s *Service) PublicLiveKind(ctx context.Context, id string) (string, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, `SELECT p.live_kind FROM pages p
		WHERE p.id = ? AND p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_links l WHERE l.page_id = p.id)`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return kind, err
}

// OwnerVersion returns a page's owner and current version without any access check; callers have already authorized.
func (s *Service) OwnerVersion(ctx context.Context, id string) (owner int64, version int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT owner_id, current_version FROM pages WHERE id = ?`, id).Scan(&owner, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	return owner, version, err
}

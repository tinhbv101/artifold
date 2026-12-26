package pages

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	"teampages/internal/auth"
)

// PublicPage is what an anonymous visitor of a public link may know about a page.
type PublicPage struct {
	ID, Title      string
	CurrentVersion int
	LiveKind       string
	ExpiresAt      time.Time
	PasswordSalt   []byte
	GuestComments  bool
	Gen            int64
	Locked         bool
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
// A re-enabled link gets back the options it had when it was turned off, under a new generation.
func (s *Service) EnablePublicLink(ctx context.Context, u auth.User, id string) (string, error) {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return "", err
	}
	if p.DeletedAt != nil {
		return "", ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err := StillOwner(ctx, tx, id, u.ID); err != nil {
		return "", err
	}
	tok, added, err := s.turnLinkOn(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if added {
		s.audit(ctx, u.ID, "public_link_on", id, nil)
	}
	return tok, nil
}

func (s *Service) turnLinkOn(ctx context.Context, tx *sql.Tx, id string) (string, bool, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", false, err
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	gen, err := newLinkGen()
	if err != nil {
		return "", false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO page_links(page_id, token, created_at, gen, expires_at, opens_at, password_hash, password_salt, password_iter, guest_comments)
		SELECT ?1, ?2, ?3, ?4, CASE WHEN sv.expires_at > ?3 THEN sv.expires_at END, CASE WHEN sv.opens_at > ?3 THEN sv.opens_at END, sv.password_hash, sv.password_salt, COALESCE(sv.password_iter, 0), COALESCE(sv.guest_comments, 0)
		FROM (SELECT 1) LEFT JOIN page_link_saved sv ON sv.page_id = ?1 WHERE true
		ON CONFLICT(page_id) DO NOTHING`, id, tok, s.now().Unix(), gen)
	if err != nil {
		return "", false, err
	}
	added, _ := res.RowsAffected()
	if added > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM page_link_saved WHERE page_id = ?`, id); err != nil {
			return "", false, err
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT token FROM page_links WHERE page_id = ?`, id).Scan(&tok); err != nil {
		return "", false, err
	}
	return tok, added > 0, nil
}

// DisablePublicLink revokes the token and keeps the link's options for a later EnablePublicLink; the page's files stop
// being public, on its sites too, until the owner allows them again.
func (s *Service) DisablePublicLink(ctx context.Context, u auth.User, id string) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := StillOwner(ctx, tx, id, u.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO page_link_saved(page_id, expires_at, opens_at, password_hash, password_salt, password_iter, guest_comments)
		SELECT page_id, expires_at, opens_at, password_hash, password_salt, password_iter, guest_comments FROM page_links WHERE page_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_links WHERE page_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET attachments_public = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.accessChanged(id)
	s.audit(ctx, u.ID, "public_link_off", id, nil)
	return nil
}

func newLinkGen() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b[:])>>1) | 1, nil
}

// PublicPage resolves a public link token without a user; trashed pages are not served.
func (s *Service) PublicPage(ctx context.Context, token string) (PublicPage, error) {
	var p PublicPage
	var exp, opens sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.title, p.current_version, p.live_kind, l.expires_at, l.opens_at, l.password_salt, l.guest_comments, l.gen, p.locked_at IS NOT NULL
		FROM page_links l JOIN pages p ON p.id = l.page_id WHERE l.token = ? AND p.deleted_at IS NULL`, token).
		Scan(&p.ID, &p.Title, &p.CurrentVersion, &p.LiveKind, &exp, &opens, &p.PasswordSalt, &p.GuestComments, &p.Gen, &p.Locked)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicPage{}, ErrNotFound
	}
	if err != nil {
		return PublicPage{}, err
	}
	if exp.Valid {
		p.ExpiresAt = time.Unix(exp.Int64, 0)
		if !s.now().Before(p.ExpiresAt) {
			return PublicPage{}, ErrLinkExpired
		}
	}
	if opens.Valid && s.now().Unix() < opens.Int64 {
		return PublicPage{}, &LinkPendingError{OpensAt: time.Unix(opens.Int64, 0)}
	}
	return p, nil
}

// PublicLiveKind returns a page's live kind for a public viewer holding a token of generation gen:
// ErrNotFound unless the page is untrashed and its link is still on, open now and of that generation,
// or a published site of its owner with that generation lists it; so disabling, expiry, a password or
// expiry change, unpublishing or removing the page from the site also stops streams.
func (s *Service) PublicLiveKind(ctx context.Context, id string, gen int64) (string, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, `SELECT p.live_kind FROM pages p
		WHERE p.id = ?1 AND p.deleted_at IS NULL AND `+publicGrant, id, s.now().Unix(), gen).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return kind, err
}

// PublicLinkGen returns the generation of a page's public link, or ErrNotFound when the page is trashed or its link is
// off. A link that has expired or not opened yet has one, so it does not tell that visitors can open the page.
func (s *Service) PublicLinkGen(ctx context.Context, id string) (int64, error) {
	var gen int64
	err := s.db.QueryRowContext(ctx, `SELECT l.gen FROM page_links l JOIN pages p ON p.id = l.page_id
		WHERE l.page_id = ? AND p.deleted_at IS NULL`, id).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return gen, err
}

// VersionAuthor returns who published a version, without any access check.
func (s *Service) VersionAuthor(ctx context.Context, id string, version int) (int64, error) {
	var by int64
	err := s.db.QueryRowContext(ctx, `SELECT created_by FROM page_versions WHERE page_id = ? AND version = ?`, id, version).Scan(&by)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return by, err
}

// OwnerVersion returns a page's owner and current version without any access check; callers have already authorized.
func (s *Service) OwnerVersion(ctx context.Context, id string) (owner int64, version int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT owner_id, current_version FROM pages WHERE id = ?`, id).Scan(&owner, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	return owner, version, err
}

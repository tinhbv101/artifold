// Package auth holds the email whitelist, users and login sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrNoSession = errors.New("no session")

type User struct {
	ID        int64
	Email     string
	Name      string
	AvatarURL string
	IsAdmin   bool
	External  bool
}

type AllowedEmail struct {
	Email   string
	AddedAt time.Time
}

type Store struct {
	db         *sql.DB
	adminEmail string
	sessionTTL time.Duration
	now        func() time.Time
	onAudit    func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
}

// NormalizeEmail is the only form in which emails are stored or compared.
func NormalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func NewStore(db *sql.DB, adminEmail string, sessionTTL time.Duration, now func() time.Time) *Store {
	return &Store{db: db, adminEmail: NormalizeEmail(adminEmail), sessionTTL: sessionTTL, now: now}
}

func (s *Store) IsAllowed(ctx context.Context, email string) (bool, error) {
	email = NormalizeEmail(email)
	if email == s.adminEmail {
		return true, nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM allowed_emails WHERE email = ?`, email).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// Admit reports whether email may sign in: as a whitelisted member, or as a guest holding a live invite to an untrashed page.
func (s *Store) Admit(ctx context.Context, email string) (member, guest bool, err error) {
	if member, err = s.IsAllowed(ctx, email); member || err != nil {
		return member, false, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_guests g JOIN pages p ON p.id = g.page_id
		WHERE g.email = ? AND g.expires_at > unixepoch() AND p.deleted_at IS NULL)`, NormalizeEmail(email)).Scan(&guest)
	return false, guest, err
}

const isGuestSQL = `EXISTS (SELECT 1 FROM guest_users g WHERE g.user_id = u.id)`

func (s *Store) AddAllowed(ctx context.Context, email string) error {
	email = NormalizeEmail(email)
	if email == "" {
		return errors.New("empty email")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO allowed_emails(email, added_at) VALUES (?, ?)`, email, s.now().Unix()); err != nil {
		return err
	}
	s.auditWhitelist(ctx, "whitelist_add", email)
	return nil
}

// RemoveAllowed drops the email and revokes its sessions and API keys; re-adding does not restore keys.
func (s *Store) RemoveAllowed(ctx context.Context, email string) error {
	email = NormalizeEmail(email)
	if email == s.adminEmail {
		return errors.New("cannot remove the admin email")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM allowed_emails WHERE email = ?`, email); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE email = ?)`, email); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE api_keys SET revoked_at = ? WHERE revoked_at IS NULL AND user_id IN (SELECT id FROM users WHERE email = ?)`,
		s.now().Unix(), email); err != nil {
		return err
	}
	// So a departed owner's pages stop serving Notion data.
	if _, err := tx.ExecContext(ctx, `DELETE FROM notion_connections WHERE user_id IN (SELECT id FROM users WHERE email = ?)`, email); err != nil {
		return err
	}
	// Nobody could turn these off once the owner is gone.
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_links WHERE page_id IN
		(SELECT p.id FROM pages p JOIN users u ON u.id = p.owner_id WHERE u.email = ?)`, email); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.auditWhitelist(ctx, "whitelist_remove", email)
	return nil
}

func (s *Store) ListAllowed(ctx context.Context) ([]AllowedEmail, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT email, added_at FROM allowed_emails ORDER BY email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AllowedEmail
	for rows.Next() {
		var a AllowedEmail
		var added int64
		if err := rows.Scan(&a.Email, &added); err != nil {
			return nil, err
		}
		a.AddedAt = time.Unix(added, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpsertUser creates the user or refreshes its profile and last login.
func (s *Store) UpsertUser(ctx context.Context, email, name, avatarURL string) (User, error) {
	email = NormalizeEmail(email)
	now := s.now().Unix()
	u := User{Email: email, Name: name, AvatarURL: avatarURL, IsAdmin: email == s.adminEmail}
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO users(email, name, avatar_url, created_at, last_login_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(email) DO UPDATE SET name = excluded.name, avatar_url = excluded.avatar_url, last_login_at = excluded.last_login_at
		RETURNING id`, email, name, avatarURL, now, now).Scan(&u.ID)
	if err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	u := User{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT email, name, avatar_url, `+isGuestSQL+` FROM users u WHERE id = ?`, id).
		Scan(&u.Email, &u.Name, &u.AvatarURL, &u.External)
	if err != nil {
		return User{}, fmt.Errorf("user %d: %w", id, err)
	}
	u.IsAdmin = u.Email == s.adminEmail
	return u, nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	u := User{Email: NormalizeEmail(email)}
	err := s.db.QueryRowContext(ctx, `SELECT id, name, avatar_url, `+isGuestSQL+` FROM users u WHERE email = ?`, u.Email).
		Scan(&u.ID, &u.Name, &u.AvatarURL, &u.External)
	if err != nil {
		return User{}, fmt.Errorf("user %s: %w", u.Email, err)
	}
	u.IsAdmin = u.Email == s.adminEmail
	return u, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateSession(ctx context.Context, userID int64) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	now := s.now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		hashToken(token), userID, now.Add(s.sessionTTL).Unix(), now.Unix())
	if err != nil {
		return "", err
	}
	return token, nil
}

// SessionUser also re-checks the whitelist or a guest's invites, so a removed email or a guest whose invites all
// expired or were revoked fails even if a session row survived.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.name, u.avatar_url FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, hashToken(token), s.now().Unix()).
		Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNoSession
	}
	if err != nil {
		return User{}, err
	}
	member, guest, err := s.Admit(ctx, u.Email)
	if err != nil {
		return User{}, err
	}
	if !member && !guest {
		return User{}, ErrNoSession
	}
	u.IsAdmin, u.External = u.Email == s.adminEmail, guest
	return u, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// PurgeExpiredSessions deletes expired session rows and mobile codes; lookups already ignore them.
func (s *Store) PurgeExpiredSessions(ctx context.Context) (int, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mobile_codes WHERE expires_at <= ?`, s.now().Unix()); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Unix())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

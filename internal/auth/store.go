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
	"slices"
	"strings"
	"time"

	"teampages/internal/i18n"
)

var ErrNoSession = errors.New("no session")

var ErrBadLang = errors.New("unsupported language")

// ErrBadTheme marks a colour theme outside Themes.
var ErrBadTheme = errors.New("unsupported theme")

// Themes are the colour themes a user can pick; "system" follows the device.
var Themes = []string{"system", "light", "dark"}

type User struct {
	ID        int64
	Email     string
	Name      string
	AvatarURL string
	IsAdmin   bool
	External  bool
	Lang      string
	Theme     string
	// Session is the id of the signed-in session the request came with; 0 for an API key.
	Session int64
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

	onNewDevice  func(ctx context.Context, userID int64, device string)
	onSessionEnd func()
}

// NormalizeEmail is the only form in which emails are stored or compared.
func NormalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func NewStore(db *sql.DB, adminEmail string, sessionTTL time.Duration, now func() time.Time) *Store {
	return &Store{db: db, adminEmail: NormalizeEmail(adminEmail), sessionTTL: sessionTTL, now: now}
}

// AdminEmail is the address that is a member without being on the whitelist, for queries over many users.
func (s *Store) AdminEmail() string { return s.adminEmail }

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

// RemoveAllowed drops the email and revokes its sessions, devices, passkeys and API keys; re-adding does not restore them.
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM poll_votes WHERE anon = 0 AND user_id IN (SELECT id FROM users WHERE email = ?)`, email); err != nil {
		return err
	}
	for _, table := range []string{"sessions", "known_devices", "push_devices", "mobile_codes"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id IN (SELECT id FROM users WHERE email = ?)`, email); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE api_keys SET revoked_at = ? WHERE revoked_at IS NULL AND user_id IN (SELECT id FROM users WHERE email = ?)`,
		s.now().Unix(), email); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM passkeys WHERE user_id IN (SELECT id FROM users WHERE email = ?)`, email)
	if err != nil {
		return err
	}
	passkeys, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET passkey_handle = NULL, signed_in = 0 WHERE email = ?`, email); err != nil {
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
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET attachments_public = 0 WHERE owner_id IN (SELECT id FROM users WHERE email = ?)`, email); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sessionsEnded()
	s.auditWhitelist(ctx, "whitelist_remove", email)
	if passkeys > 0 {
		s.auditWhitelist(ctx, "passkey_remove", email)
	}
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
	err := s.db.QueryRowContext(ctx, `SELECT email, name, avatar_url, lang, theme, `+isGuestSQL+` FROM users u WHERE id = ?`, id).
		Scan(&u.Email, &u.Name, &u.AvatarURL, &u.Lang, &u.Theme, &u.External)
	if err != nil {
		return User{}, fmt.Errorf("user %d: %w", id, err)
	}
	u.IsAdmin = u.Email == s.adminEmail
	return u, nil
}

// SetLang saves the user's interface language.
func (s *Store) SetLang(ctx context.Context, id int64, lang string) error {
	if !slices.Contains(i18n.Langs, lang) {
		return fmt.Errorf("%w: %q", ErrBadLang, lang)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE users SET lang = ? WHERE id = ?`, lang, id)
	return err
}

// SetTheme saves the user's colour theme.
func (s *Store) SetTheme(ctx context.Context, id int64, theme string) error {
	if !slices.Contains(Themes, theme) {
		return fmt.Errorf("%w: %q", ErrBadTheme, theme)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE users SET theme = ? WHERE id = ?`, theme, id)
	return err
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	u := User{Email: NormalizeEmail(email)}
	err := s.db.QueryRowContext(ctx, `SELECT id, name, avatar_url, lang, theme, `+isGuestSQL+` FROM users u WHERE email = ?`, u.Email).
		Scan(&u.ID, &u.Name, &u.AvatarURL, &u.Lang, &u.Theme, &u.External)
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
	return s.createSession(ctx, userID, 0, signIn{})
}

// createSession ties the session to the passkey that opened it, if any, so removing the passkey ends it, and tells the
// user when o is a device they have not used before.
func (s *Store) createSession(ctx context.Context, userID, passkeyID int64, o signIn) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	return s.commitSession(ctx, tx, userID, passkeyID, o)
}

// commitSession adds the session to tx, commits it and tells the user about a new device.
func (s *Store) commitSession(ctx context.Context, tx *sql.Tx, userID, passkeyID int64, o signIn) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	device, tell, err := s.knowDevice(ctx, tx, userID, o.device)
	if err != nil {
		return "", err
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash, user_id, expires_at, created_at, last_used_at, passkey_id, device_id, method, client, system, network)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, 0), ?, ?, ?, ?, ?)`,
		hashToken(token), userID, now.Add(s.sessionTTL).Unix(), now.Unix(), now.Unix(), passkeyID, device, o.method, o.client, o.system, o.network); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if tell && s.onNewDevice != nil {
		s.onNewDevice(context.WithoutCancel(ctx), userID, o.label())
	}
	return token, nil
}

// SessionUser also re-checks the whitelist or a guest's invites, so a removed email or a guest whose invites all
// expired or were revoked fails even if a session row survived.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	var u User
	var used sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.last_used_at, u.id, u.email, u.name, u.avatar_url, u.lang, u.theme FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`, hashToken(token), s.now().Unix()).
		Scan(&u.Session, &used, &u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.Lang, &u.Theme)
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
	s.touchSession(ctx, u.Session, used)
	return u, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token)); err != nil {
		return err
	}
	s.sessionsEnded()
	return nil
}

// PurgeExpiredSessions deletes expired session rows, mobile codes and used passkey challenges, and devices not used to
// sign in for a year; lookups already ignore them.
func (s *Store) PurgeExpiredSessions(ctx context.Context) (int, error) {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM mobile_codes WHERE expires_at <= ?`, s.now().Unix()); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM passkey_spent WHERE expires_at <= ?`, s.now().Unix()); err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM known_devices WHERE last_seen_at <= ?`, s.now().Add(-deviceTTL).Unix()); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Unix())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if n > 0 {
		s.sessionsEnded()
	}
	return int(n), err
}

// Package apikey issues and verifies the Bearer keys Claude Code uses on the MCP endpoint.
package apikey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

var (
	ErrInvalidKey = errors.New("invalid api key")
	ErrNotFound   = errors.New("api key not found")
	ErrBadName    = errors.New("invalid key name")
)

const (
	keyPrefix     = "tp_"
	prefixHexLen  = 8
	secretLen     = 43 // base64url (no padding) of 32 bytes
	plaintextLen  = len(keyPrefix) + prefixHexLen + 1 + secretLen
	maxNameLen    = 100
	lastUsedEvery = 60 // seconds
)

// Key scopes: full access, read-only (GET routes and read tools), or the browser extension's clip endpoints.
const (
	ScopeFull  = "full"
	ScopeRead  = "read"
	ScopeClips = "clips"
)

// Scopes lists every scope a key can have.
var Scopes = []string{ScopeFull, ScopeRead, ScopeClips}

type Key struct {
	ID                    int64
	Name, Prefix, Scope   string
	CreatedAt             time.Time
	LastUsedAt, RevokedAt *time.Time
}

type Service struct {
	db    *sql.DB
	users *auth.Store
	now   func() time.Time
}

func NewService(db *sql.DB, users *auth.Store, now func() time.Time) *Service {
	return &Service{db: db, users: users, now: now}
}

func hashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// Create returns the plaintext key once; only its hash is stored.
func (s *Service) Create(ctx context.Context, userID int64, name string) (string, Key, error) {
	return s.CreateScoped(ctx, userID, name, ScopeFull)
}

// CreateScoped is Create for a key with one of Scopes.
func (s *Service) CreateScoped(ctx context.Context, userID int64, name, scope string) (string, Key, error) {
	if !slices.Contains(Scopes, scope) {
		return "", Key{}, fmt.Errorf("%w: unknown scope", ErrBadName)
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxNameLen {
		return "", Key{}, fmt.Errorf("%w: must be 1-%d characters", ErrBadName, maxNameLen)
	}
	b := make([]byte, prefixHexLen/2+32)
	if _, err := rand.Read(b); err != nil {
		return "", Key{}, err
	}
	prefix := hex.EncodeToString(b[:prefixHexLen/2])
	plaintext := keyPrefix + prefix + "_" + base64.RawURLEncoding.EncodeToString(b[prefixHexLen/2:])
	now := s.now().UTC().Truncate(time.Second)
	k := Key{Name: name, Prefix: prefix, Scope: scope, CreatedAt: now}
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at, scope) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		userID, name, prefix, hashKey(plaintext), now.Unix(), scope).Scan(&k.ID)
	if err != nil {
		return "", Key{}, err
	}
	return plaintext, k, nil
}

// Verify returns the owner of a full-access key, or ErrInvalidKey for any malformed, wrong, revoked, scoped or
// de-whitelisted key.
func (s *Service) Verify(ctx context.Context, plaintext string) (auth.User, error) {
	u, scope, err := s.Lookup(ctx, plaintext)
	if err == nil && scope != ScopeFull {
		return auth.User{}, ErrInvalidKey
	}
	return u, err
}

// Lookup returns the owner and scope of a valid key, or ErrInvalidKey for any malformed, wrong, revoked or
// de-whitelisted key; callers enforce the scope.
func (s *Service) Lookup(ctx context.Context, plaintext string) (auth.User, string, error) {
	if len(plaintext) != plaintextLen || !strings.HasPrefix(plaintext, keyPrefix) || plaintext[len(keyPrefix)+prefixHexLen] != '_' {
		return auth.User{}, "", ErrInvalidKey
	}
	prefix := plaintext[len(keyPrefix) : len(keyPrefix)+prefixHexLen]
	var (
		id, userID int64
		hash, kind string
		lastUsed   sql.NullInt64
		revoked    sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, key_hash, last_used_at, revoked_at, scope FROM api_keys WHERE prefix = ?`, prefix).
		Scan(&id, &userID, &hash, &lastUsed, &revoked, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.User{}, "", ErrInvalidKey
	}
	if err != nil {
		return auth.User{}, "", err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(hashKey(plaintext))) != 1 || revoked.Valid {
		return auth.User{}, "", ErrInvalidKey
	}
	u, err := s.users.UserByID(ctx, userID)
	if err != nil {
		return auth.User{}, "", err
	}
	ok, err := s.users.IsAllowed(ctx, u.Email)
	if err != nil {
		return auth.User{}, "", err
	}
	if !ok {
		return auth.User{}, "", ErrInvalidKey
	}
	if now := s.now().Unix(); !lastUsed.Valid || now-lastUsed.Int64 >= lastUsedEvery {
		if _, err := s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, now, id); err != nil {
			return auth.User{}, "", err
		}
	}
	return u, kind, nil
}

func (s *Service) List(ctx context.Context, userID int64) ([]Key, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, prefix, scope, created_at, last_used_at, revoked_at FROM api_keys WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Key
	for rows.Next() {
		var k Key
		var created int64
		var lastUsed, revoked sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.Scope, &created, &lastUsed, &revoked); err != nil {
			return nil, err
		}
		k.CreatedAt = time.Unix(created, 0).UTC()
		k.LastUsedAt = optTime(lastUsed)
		k.RevokedAt = optTime(revoked)
		out = append(out, k)
	}
	return out, rows.Err()
}

func optTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

// Revoke is idempotent for the owner; another user's or a missing key is ErrNotFound.
func (s *Service) Revoke(ctx context.Context, userID, keyID int64) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_keys SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND user_id = ?`, s.now().Unix(), keyID, userID)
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

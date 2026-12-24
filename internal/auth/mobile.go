package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// Mobile sign-in (RFC 8252 + PKCE): the callback issues a one-time code bound to the app's
// S256 challenge, and the app trades it with its verifier for a normal session token.

const mobileCodeTTL = 60 * time.Second

// ErrInvalidCode covers an unknown, expired, used or de-whitelisted code and a wrong verifier.
var ErrInvalidCode = errors.New("invalid or expired code")

func isB64URL(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_'
}

// ValidChallenge accepts only an S256 challenge: base64url (no padding) of 32 bytes.
func ValidChallenge(s string) bool {
	return len(s) == 43 && !strings.ContainsFunc(s, func(r rune) bool { return !isB64URL(r) })
}

// validVerifier follows RFC 7636 §4.1: 43-128 unreserved characters.
func validVerifier(s string) bool {
	return len(s) >= 43 && len(s) <= 128 &&
		!strings.ContainsFunc(s, func(r rune) bool { return !isB64URL(r) && r != '.' && r != '~' })
}

func (s *Store) CreateMobileCode(ctx context.Context, userID int64, challenge string) (string, error) {
	return s.createMobileCode(ctx, userID, 0, challenge, signIn{})
}

func (s *Store) createMobileCode(ctx context.Context, userID, passkeyID int64, challenge string, from signIn) (string, error) {
	code, err := randomString()
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO mobile_codes(code_hash, user_id, challenge, expires_at, passkey_id, method, client, system, network, device_hash)
		VALUES (?, ?, ?, ?, NULLIF(?, 0), ?, ?, ?, ?, ?)`,
		hashToken(code), userID, challenge, s.now().Add(mobileCodeTTL).Unix(), passkeyID, from.method, from.client, from.system, from.network, from.device)
	if err != nil {
		return "", err
	}
	return code, nil
}

// ExchangeMobileCode consumes the code before checking the verifier, so a wrong guess burns it.
func (s *Store) ExchangeMobileCode(ctx context.Context, code, verifier string) (string, User, error) {
	var userID, passkeyID int64
	var challenge string
	var from signIn
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", User{}, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `DELETE FROM mobile_codes WHERE code_hash = ? AND expires_at > ? 
		RETURNING user_id, challenge, COALESCE(passkey_id, 0), method, client, system, network, device_hash`,
		hashToken(code), s.now().Unix()).Scan(&userID, &challenge, &passkeyID, &from.method, &from.client, &from.system, &from.network, &from.device)
	if errors.Is(err, sql.ErrNoRows) {
		return "", User{}, ErrInvalidCode
	}
	if err != nil {
		return "", User{}, err
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT email = ? OR EXISTS (SELECT 1 FROM allowed_emails a WHERE a.email = u.email) FROM users u WHERE id = ?`,
		s.adminEmail, userID).Scan(&allowed); err != nil {
		return "", User{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	if !allowed || !validVerifier(verifier) ||
		subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) != 1 {
		if err := tx.Commit(); err != nil {
			return "", User{}, err
		}
		return "", User{}, ErrInvalidCode
	}
	tok, err := s.commitSession(ctx, tx, userID, passkeyID, from)
	if err != nil {
		return "", User{}, err
	}
	u, err := s.UserByID(ctx, userID)
	if err != nil {
		return "", User{}, err
	}
	return tok, u, nil
}

// SuggestEmails returns up to limit whitelisted emails containing q, the admin first.
func (s *Store) SuggestEmails(ctx context.Context, q string, limit int) ([]string, error) {
	allowed, err := s.ListAllowed(ctx)
	if err != nil {
		return nil, err
	}
	q = NormalizeEmail(q)
	// The admin is always allowed but may not be in the table.
	all := []string{s.adminEmail}
	for _, a := range allowed {
		if a.Email != s.adminEmail {
			all = append(all, a.Email)
		}
	}
	out := []string{}
	for _, e := range all {
		if len(out) == limit {
			break
		}
		if strings.Contains(e, q) {
			out = append(out, e)
		}
	}
	return out, nil
}

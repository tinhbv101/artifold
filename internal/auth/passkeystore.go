package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const passkeyHandleBytes = 64

// Passkey is what people see of one of their passkeys; LastUsedAt is nil until it first signs in. AddedWith names the
// passkey whose sign-in added this one, "" for another kind of sign-in; Suspect means that passkey was removed since.
type Passkey struct {
	ID          int64
	Name, Email string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	AddedWith   string
	Suspect     bool
}

type passkeyOwner struct {
	User
	handle      []byte
	credentials []webauthn.Credential
}

func (o passkeyOwner) WebAuthnID() []byte                         { return o.handle }
func (o passkeyOwner) WebAuthnName() string                       { return o.Email }
func (o passkeyOwner) WebAuthnDisplayName() string                { return cmp.Or(o.Name, o.Email) }
func (o passkeyOwner) WebAuthnCredentials() []webauthn.Credential { return o.credentials }

type storedPasskey struct {
	ID         int64
	Name       string
	credential string
	owner      passkeyOwner
}

// SignedInWithin reports whether the session was created at most window ago.
func (s *Store) SignedInWithin(ctx context.Context, token string, window time.Duration) (bool, error) {
	var recent bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash = ? AND created_at >= ?)`,
		hashToken(token), s.now().Add(-window).Unix()).Scan(&recent)
	return recent, err
}

// passkeyOwner gives u the random user handle on first use and loads the credentials.
func (s *Store) passkeyOwner(ctx context.Context, u User) (passkeyOwner, error) {
	o := passkeyOwner{User: u}
	fresh := make([]byte, passkeyHandleBytes)
	if _, err := rand.Read(fresh); err != nil {
		return o, err
	}
	if err := s.db.QueryRowContext(ctx, `UPDATE users SET passkey_handle = coalesce(passkey_handle, ?) WHERE id = ? RETURNING passkey_handle`,
		fresh, u.ID).Scan(&o.handle); err != nil {
		return o, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT credential FROM passkeys WHERE user_id = ?`, u.ID)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var c webauthn.Credential
		if err := rows.Scan(&raw); err != nil {
			return o, err
		}
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return o, err
		}
		o.credentials = append(o.credentials, c)
	}
	return o, rows.Err()
}

func (s *Store) passkeyByID(ctx context.Context, credentialID, handle []byte) (storedPasskey, error) {
	var k storedPasskey
	err := s.db.QueryRowContext(ctx, `SELECT p.id, p.name, p.credential, u.id, u.passkey_handle FROM passkeys p JOIN users u ON u.id = p.user_id
		WHERE p.credential_id = ? AND u.passkey_handle = ?`, credentialID, handle).Scan(&k.ID, &k.Name, &k.credential, &k.owner.ID, &k.owner.handle)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNoPasskey
	}
	if err != nil {
		return k, err
	}
	var c webauthn.Credential
	if err := json.Unmarshal([]byte(k.credential), &c); err != nil {
		return k, err
	}
	k.owner.credentials = []webauthn.Credential{c}
	return k, nil
}

func (s *Store) spendChallenge(ctx context.Context, tx *sql.Tx, data webauthn.SessionData) error {
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO passkey_spent(challenge, expires_at) VALUES (?, ?)`,
		data.Challenge, data.Expires.Add(time.Minute).Unix())
	if err != nil {
		return err
	}
	return changedOne(res, errors.New("challenge already used"))
}

func changedOne(res sql.Result, otherwise error) error {
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return otherwise
	}
	return err
}

// usePasskey records a verified sign-in: the challenge is spent whatever the outcome, and the owner must be a
// whitelisted member and the passkey unchanged since it was read.
func (s *Store) usePasskey(ctx context.Context, k storedPasskey, checked *webauthn.Credential, data webauthn.SessionData) error {
	updated, err := json.Marshal(checked)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.spendChallenge(ctx, tx, data); err != nil {
		return err
	}
	if checked.Authenticator.CloneWarning {
		return errors.Join(errPasskeyCloned, tx.Commit())
	}
	res, err := tx.ExecContext(ctx, `UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ? AND credential = ?
		AND user_id IN (SELECT id FROM users WHERE email = ? OR email IN (SELECT email FROM allowed_emails))`,
		string(updated), s.now().Unix(), k.ID, k.credential, s.adminEmail)
	if err != nil {
		return err
	}
	if err := changedOne(res, ErrNotAllowed); err != nil {
		return errors.Join(err, tx.Commit())
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, s.now().Unix(), k.owner.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// addPasskey stores a verified credential if the session is still there and recent, its user still a member, the
// credential new and the cap not reached.
func (s *Store) addPasskey(ctx context.Context, userID int64, token, name string, c *webauthn.Credential, data webauthn.SessionData) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.spendChallenge(ctx, tx, data); err != nil {
		return err
	}
	now := s.now()
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO passkeys(user_id, credential_id, credential, name, created_at, added_with, added_with_name)
		SELECT u.id, ?, ?, ?, ?, s.passkey_id, COALESCE(opener.name, '')
		FROM users u JOIN sessions s ON s.user_id = u.id LEFT JOIN passkeys opener ON opener.id = s.passkey_id
		WHERE u.id = ? AND u.passkey_handle = ? AND s.token_hash = ? AND s.created_at >= ?
			AND (u.email = ? OR u.email IN (SELECT email FROM allowed_emails))
			AND (SELECT count(*) FROM passkeys WHERE user_id = u.id) < ?`,
		c.ID, string(raw), name, now.Unix(), userID, data.UserID, hashToken(token), now.Add(-RecentSignIn).Unix(), s.adminEmail, MaxPasskeys)
	if err != nil {
		return err
	}
	if err := changedOne(res, errors.New("not stored: known credential, cap reached or no longer a member")); err != nil {
		return errors.Join(err, tx.Commit())
	}
	return tx.Commit()
}

// Passkeys lists the user's passkeys, newest first.
func (s *Store) Passkeys(ctx context.Context, userID int64) ([]Passkey, error) {
	return s.listPasskeys(ctx, ` WHERE p.user_id = ?`, userID)
}

// PasskeysByEmail lists everyone's passkeys under their owner's email, for administrators.
func (s *Store) PasskeysByEmail(ctx context.Context) (map[string][]Passkey, error) {
	list, err := s.listPasskeys(ctx, ``)
	out := map[string][]Passkey{}
	for _, k := range list {
		out[k.Email] = append(out[k.Email], k)
	}
	return out, err
}

func (s *Store) listPasskeys(ctx context.Context, where string, args ...any) ([]Passkey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, u.email, p.created_at, p.last_used_at, p.added_with_name,
		p.added_with IS NOT NULL AND NOT EXISTS (SELECT 1 FROM passkeys o WHERE o.id = p.added_with) FROM passkeys p JOIN users u ON u.id = p.user_id`+
		where+` ORDER BY p.created_at DESC, p.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		var k Passkey
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Name, &k.Email, &created, &used, &k.AddedWith, &k.Suspect); err != nil {
			return nil, err
		}
		k.CreatedAt = time.Unix(created, 0).UTC()
		if used.Valid {
			at := time.Unix(used.Int64, 0).UTC()
			k.LastUsedAt = &at
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AnyPasskey reports whether anyone on this server has a passkey.
func (s *Store) AnyPasskey(ctx context.Context) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM passkeys)`).Scan(&found)
	return found, err
}

func (s *Store) removePasskey(ctx context.Context, actor User, id int64, asAdmin bool) (owner int64, name string, err error) {
	err = s.db.QueryRowContext(ctx, `DELETE FROM passkeys WHERE id = ? AND (user_id = ? OR ?) RETURNING name, user_id`,
		id, actor.ID, asAdmin && actor.IsAdmin).Scan(&name, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoPasskey
	}
	if err == nil {
		s.sessionsEnded()
	}
	return owner, name, err
}

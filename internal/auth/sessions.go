package auth

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"teampages/internal/ratelimit"
)

const (
	deviceCookie = "__Host-tp_device"
	deviceTTL    = 365 * 24 * time.Hour
	// lastUseEvery is how far the stored last use may lag behind.
	lastUseEvery = 10 * time.Minute

	// ClientApp is the Client of a session opened by the phone app.
	ClientApp = "app"
)

// ErrNoDevice means the caller has no such session, or the server no such member.
var ErrNoDevice = errors.New("no such session")

// Session is what people see of one of their sessions; empty texts and a nil LastUsedAt are not known.
type Session struct {
	ID                              int64
	Method, Client, System, Network string
	CreatedAt                       time.Time
	LastUsedAt                      *time.Time
	Current                         bool
	// SameBrowser marks an earlier session of the browser that is asking.
	SameBrowser bool
}

// signIn is how and from where a session was opened; device is the hash that recognises the browser or app.
type signIn struct {
	method, client, system, network, device string
}

func (o signIn) label() string {
	client := o.client
	if client == ClientApp {
		client = "Artifold"
	}
	switch {
	case client == "" && o.system == "":
		return "?"
	case client == "" || o.system == "":
		return client + o.system
	}
	return client + ", " + o.system
}

func firstMatch(agent string, names [][2]string) string {
	for _, n := range names {
		if strings.Contains(agent, n[0]) {
			return n[1]
		}
	}
	return ""
}

// readAgent names the browser and system from a fixed list, so nothing a client sends is stored or shown.
func readAgent(agent string) (client, system string) {
	return firstMatch(agent, [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"coc_coc_browser/", "Cốc Cốc"},
			{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"}}),
		firstMatch(agent, [][2]string{{"iPhone", "iOS"}, {"iPad", "iPadOS"}, {"Android", "Android"}, {"Windows", "Windows"}, {"Macintosh", "macOS"},
			{"CrOS", "ChromeOS"}, {"Linux", "Linux"}})
}

// shortNetwork cuts an address from ratelimit.ClientIP to its /24, or /48 for IPv6.
func shortNetwork(ip string) string {
	ip, _, _ = strings.Cut(ip, "/")
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	bits := 48
	if addr = addr.Unmap(); addr.Is4() {
		bits = 24
	}
	p, err := addr.WithZone("").Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// recogniseDevice reads the browser's device cookie, or makes one, and renews it for a year. The app signs in through
// the phone's browser, so it is known by the same cookie under another hash: a known browser does not vouch for the app.
func recogniseDevice(w http.ResponseWriter, r *http.Request, method string, app bool) (signIn, error) {
	var value string
	if c, err := r.Cookie(deviceCookie); err == nil && len(c.Value) == 32 && !strings.ContainsFunc(c.Value, func(r rune) bool { return !isB64URL(r) }) {
		value = c.Value
	} else if value, err = randomString(); err != nil {
		return signIn{}, err
	}
	http.SetCookie(w, &http.Cookie{Name: deviceCookie, Value: value, Path: "/", MaxAge: int(deviceTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	o := signIn{method: method, network: shortNetwork(ratelimit.ClientIP(r)), device: hashToken("browser:" + value)}
	o.client, o.system = readAgent(r.UserAgent())
	if app {
		o.client, o.device = ClientApp, hashToken("app:"+value)
	}
	return o, nil
}

// OnNewDevice registers fn to run after a member signs in from a browser or app not seen before, except the first time
// they ever sign in; set once before serving.
func (s *Store) OnNewDevice(fn func(ctx context.Context, userID int64, device string)) {
	s.onNewDevice = fn
}

// OnSessionEnd registers fn to run after sessions were deleted, in whatever way; set once before serving.
func (s *Store) OnSessionEnd(fn func()) { s.onSessionEnd = fn }

func (s *Store) sessionsEnded() {
	if s.onSessionEnd != nil {
		s.onSessionEnd()
	}
}

// knowDevice remembers the device for the user and reports whether they should hear about it.
func (s *Store) knowDevice(ctx context.Context, tx *sql.Tx, userID int64, hash string) (id sql.NullInt64, tell bool, err error) {
	if hash == "" {
		return id, false, nil
	}
	now := s.now()
	if err := tx.QueryRowContext(ctx, `SELECT u.signed_in AND NOT `+isGuestSQL+` AND NOT EXISTS
		(SELECT 1 FROM known_devices k WHERE k.user_id = u.id AND k.token_hash = ? AND k.last_seen_at > ?) FROM users u WHERE u.id = ?`,
		hash, now.Add(-deviceTTL).Unix(), userID).Scan(&tell); err != nil {
		return id, false, err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO known_devices(user_id, token_hash, last_seen_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id, token_hash) DO UPDATE SET last_seen_at = excluded.last_seen_at RETURNING id`, userID, hash, now.Unix()).Scan(&id); err != nil {
		return id, false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE users SET signed_in = 1 WHERE id = ?`, userID)
	return id, tell, err
}

func (s *Store) touchSession(ctx context.Context, id int64, last sql.NullInt64) {
	now := s.now()
	stale := now.Add(-lastUseEvery).Unix()
	if last.Valid && last.Int64 > stale {
		return
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		now.Unix(), id, stale); err != nil && ctx.Err() == nil {
		log.Printf("session last use: %v", err)
	}
}

// SessionAlive reports whether the session has neither ended nor expired.
func (s *Store) SessionAlive(ctx context.Context, id int64) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id = ? AND expires_at > ?)`, id, s.now().Unix()).Scan(&found)
	return found, err
}

// Sessions lists u's sessions, newest first; like the calls that end sessions it needs a signed-in session.
func (s *Store) Sessions(ctx context.Context, u User) ([]Session, error) {
	if u.Session == 0 {
		return nil, ErrNotAllowed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.method, s.client, s.system, s.network, s.created_at, s.last_used_at, s.id = me.id,
		s.id <> me.id AND s.device_id IS NOT NULL AND s.device_id IS me.device_id
		FROM sessions s JOIN sessions me ON me.id = ? AND me.user_id = s.user_id
		WHERE s.user_id = ? AND s.expires_at > ? ORDER BY s.created_at DESC, s.id DESC`, u.Session, u.ID, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var x Session
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&x.ID, &x.Method, &x.Client, &x.System, &x.Network, &created, &used, &x.Current, &x.SameBrowser); err != nil {
			return nil, err
		}
		x.CreatedAt = time.Unix(created, 0).UTC()
		if used.Valid {
			at := time.Unix(used.Int64, 0).UTC()
			x.LastUsedAt = &at
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// EndSession ends one of u's own sessions. Unless it is the one asking, its browser or app counts as new next time.
func (s *Store) EndSession(ctx context.Context, u User, id int64) error {
	if u.Session == 0 {
		return ErrNotAllowed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var device sql.NullInt64
	err = tx.QueryRowContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ? RETURNING device_id`, id, u.ID).Scan(&device)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoDevice
	}
	if err != nil {
		return err
	}
	if id != u.Session {
		if _, err := tx.ExecContext(ctx, `DELETE FROM known_devices WHERE id = ? AND NOT EXISTS
			(SELECT 1 FROM sessions WHERE id = ? AND device_id = known_devices.id)`, device, u.Session); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sessionsEnded()
	s.audit(context.WithoutCancel(ctx), u.ID, "session_end", nil)
	return nil
}

// EndOtherSessions ends every session of u but the one asking, and app sign-ins still under way.
func (s *Store) EndOtherSessions(ctx context.Context, u User) error {
	if u.Session == 0 {
		return ErrNotAllowed
	}
	if err := s.endAll(ctx, u.ID, u.Session); err != nil {
		return err
	}
	s.audit(context.WithoutCancel(ctx), u.ID, "session_end_others", nil)
	return nil
}

// EndAllSessions lets an administrator end every session of the member with that email.
func (s *Store) EndAllSessions(ctx context.Context, admin User, email string) error {
	if admin.Session == 0 || !admin.IsAdmin {
		return ErrNotAllowed
	}
	email = NormalizeEmail(email)
	allowed, err := s.IsAllowed(ctx, email)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrNoDevice
	}
	var id int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT id FROM users WHERE email = ?), 0)`, email).Scan(&id); err != nil {
		return err
	}
	if err := s.endAll(ctx, id, 0); err != nil {
		return err
	}
	s.audit(context.WithoutCancel(ctx), admin.ID, "session_end_all", map[string]any{"email": email})
	return nil
}

// endAll also deletes push tokens linked to no session: the apps register again when they are next opened. Pending app
// sign-ins go before the codes, so one being confirmed leaves its code in time to be deleted.
func (s *Store) endAll(ctx context.Context, userID, keep int64) error {
	pendingMobile.drop(userID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM sessions WHERE user_id = ?1 AND id <> ?2`,
		`DELETE FROM known_devices WHERE user_id = ?1 AND NOT EXISTS (SELECT 1 FROM sessions WHERE id = ?2 AND device_id = known_devices.id)`,
		`DELETE FROM push_devices WHERE user_id = ?1 AND session_id IS NOT ?2`,
		`DELETE FROM mobile_codes WHERE user_id = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, q, userID, keep); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.sessionsEnded()
	return nil
}

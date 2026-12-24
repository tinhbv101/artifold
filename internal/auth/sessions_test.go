package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/config"
)

const (
	macChrome     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	iphoneSafari  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	windowsEdge   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0"
	androidChrome = "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36"
)

func TestReadAgent(t *testing.T) {
	for _, c := range []struct{ agent, client, system string }{
		{macChrome, "Chrome", "macOS"},
		{iphoneSafari, "Safari", "iOS"},
		{windowsEdge, "Edge", "Windows"},
		{androidChrome, "Chrome", "Android"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox", "Linux"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0 Mobile/15E148 Safari/604.1", "Chrome", "iOS"},
		{"<script>alert(1)</script>", "", ""},
		{"", "", ""},
	} {
		if client, system := readAgent(c.agent); client != c.client || system != c.system {
			t.Errorf("readAgent(%q) = %q, %q", c.agent, client, system)
		}
	}
}

func TestShortNetwork(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.77":         "203.0.113.0/24",
		"2001:db8:1:2::/64":    "2001:db8:1::/48",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1::/48",
		"::ffff:203.0.113.77":  "203.0.113.0/24",
		"garbage":              "",
		"":                     "",
	} {
		if got := shortNetwork(in); got != want {
			t.Errorf("shortNetwork(%q) = %q, want %q", in, got, want)
		}
	}
}

type visitor struct {
	t         *testing.T
	s         *Store
	flow      *Flow
	agent, ip string
	cookies   map[string]*http.Cookie
	passkey   int64
}

func newVisitor(t *testing.T, s *Store, method, agent string) *visitor {
	return &visitor{t: t, s: s, flow: &Flow{Name: method, store: s, sessionTTL: time.Hour}, agent: agent, ip: "203.0.113.77", cookies: map[string]*http.Cookie{}}
}

func (v *visitor) request(method, target, form string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(form))
	r.RemoteAddr = v.ip + ":1234"
	r.Header.Set("User-Agent", v.agent)
	if form != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range v.cookies {
		r.AddCookie(c)
	}
	return r
}

func (v *visitor) keep(w *httptest.ResponseRecorder) {
	for _, c := range w.Result().Cookies() {
		v.cookies[c.Name] = c
	}
}

func (v *visitor) web(u User) (string, User) {
	v.t.Helper()
	w := httptest.NewRecorder()
	v.flow.finishWith(w, v.request(http.MethodGet, "/auth/callback", ""), u, v.passkey, "/")
	v.keep(w)
	return v.as(v.cookies[SessionCookie].Value)
}

func (v *visitor) app(u User) (string, User) {
	v.t.Helper()
	w := httptest.NewRecorder()
	v.flow.finishWith(w, v.request(http.MethodGet, "/auth/callback", ""), u, v.passkey, mobileNext+challengeOf(testVerifier))
	v.keep(w)
	_, tok, _ := strings.Cut(w.Body.String(), `name="t" value="`)
	tok, _, _ = strings.Cut(tok, `"`)
	w = httptest.NewRecorder()
	MobileConfirm(v.s)(w, v.request(http.MethodPost, "/auth/mobile/confirm", "t="+tok))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != http.StatusFound {
		v.t.Fatalf("confirm = %d %v", w.Code, err)
	}
	session, _, err := v.s.ExchangeMobileCode(context.Background(), loc.Query().Get("code"), testVerifier)
	if err != nil {
		v.t.Fatal(err)
	}
	return v.as(session)
}

func (v *visitor) as(token string) (string, User) {
	v.t.Helper()
	u, err := v.s.SessionUser(context.Background(), token)
	if err != nil || u.Session == 0 {
		v.t.Fatalf("SessionUser = %+v, %v", u, err)
	}
	return token, u
}

func newMember(t *testing.T, s *Store, email string) User {
	t.Helper()
	ctx := context.Background()
	if err := s.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func watchDevices(s *Store) *[]string {
	var told []string
	s.OnNewDevice(func(_ context.Context, _ int64, device string) { told = append(told, device) })
	return &told
}

func alive(t *testing.T, s *Store, token string, want bool) {
	t.Helper()
	_, err := s.SessionUser(context.Background(), token)
	if want && err != nil || !want && !errors.Is(err, ErrNoSession) {
		t.Errorf("session alive = %v (%v), want %v", err == nil, err, want)
	}
}

func count(t *testing.T, d *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEverySignInRecordsItsMethodAndDevice(t *testing.T) {
	s, d, c := newTestStore(t)
	ctx := context.Background()
	u := newMember(t, s, "a@x.com")
	if _, err := d.Exec(`INSERT INTO passkeys(id, user_id, credential_id, credential, name, created_at) VALUES (1, ?, x'01', '{}', 'k', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"google", "microsoft", "github", "oidc"} {
		c.t = c.t.Add(time.Second)
		newVisitor(t, s, method, macChrome).web(u)
	}
	c.t = c.t.Add(time.Second)
	pk := newVisitor(t, s, "passkey", windowsEdge)
	pk.passkey = 1
	pk.web(u)
	c.t = c.t.Add(time.Second)
	phone := newVisitor(t, s, "google", iphoneSafari)
	_, me := phone.app(u)
	list, err := s.Sessions(ctx, me)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range list {
		got = append(got, x.Method+"|"+x.Client+"|"+x.System+"|"+x.Network)
		if x.Current != (x.ID == me.Session) || x.LastUsedAt == nil || x.CreatedAt.IsZero() {
			t.Errorf("session = %+v", x)
		}
	}
	want := "google|app|iOS|203.0.113.0/24\npasskey|Edge|Windows|203.0.113.0/24\noidc|Chrome|macOS|203.0.113.0/24\ngithub|Chrome|macOS|203.0.113.0/24\n" +
		"microsoft|Chrome|macOS|203.0.113.0/24\ngoogle|Chrome|macOS|203.0.113.0/24"
	if strings.Join(got, "\n") != want {
		t.Errorf("sessions =\n%s", strings.Join(got, "\n"))
	}
	if n := count(t, d, `SELECT count(*) FROM sessions WHERE passkey_id = 1`); n != 1 {
		t.Errorf("sessions tied to the passkey = %d", n)
	}
}

func TestDeviceCookie(t *testing.T) {
	s, d, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	v := newVisitor(t, s, "google", macChrome)
	v.web(u)
	c := v.cookies[deviceCookie]
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 365*24*3600 {
		t.Fatalf("cookie = %+v", c)
	}
	if n := count(t, d, `SELECT count(*) FROM known_devices WHERE token_hash = ?`, c.Value); n != 0 {
		t.Error("the cookie is stored in the clear")
	}
	if _, err := s.SessionUser(context.Background(), c.Value); !errors.Is(err, ErrNoSession) {
		t.Errorf("the device cookie as a session = %v", err)
	}
	v.web(u)
	if again := v.cookies[deviceCookie]; again.Value != c.Value || again.MaxAge != 365*24*3600 {
		t.Errorf("second sign-in = %+v", again)
	}
	v.cookies[deviceCookie].Value = "chosen-by-someone"
	if v.web(u); v.cookies[deviceCookie].Value == "chosen-by-someone" {
		t.Error("a value that is not ours was kept")
	}
}

func TestOnlyANewDeviceIsReported(t *testing.T) {
	s, _, c := newTestStore(t)
	a, b := newMember(t, s, "a@x.com"), newMember(t, s, "b@x.com")
	told := watchDevices(s)
	expect := func(what string, want ...string) {
		t.Helper()
		if strings.Join(*told, "|") != strings.Join(want, "|") {
			t.Errorf("%s: told %q, want %q", what, *told, want)
		}
		*told = nil
	}
	laptop, phone := newVisitor(t, s, "google", macChrome), newVisitor(t, s, "google", iphoneSafari)
	laptop.web(a)
	expect("the first sign-in ever")
	laptop.web(a)
	expect("the same browser")
	laptop.ip = "198.51.100.1"
	laptop.web(a)
	expect("the same browser on another network")
	laptop.web(b)
	expect("the first sign-in of someone else in that browser")
	phone.web(a)
	expect("another browser", "Safari, iOS")
	phone.app(a)
	expect("the app on a phone whose browser is known", "Artifold, iOS")
	phone.app(a)
	expect("the app again")
	laptop.web(b)
	expect("the same two")
	newVisitor(t, s, "google", "curl/8").web(b)
	expect("an unknown browser", "?")
	c.t = c.t.Add(366 * 24 * time.Hour)
	laptop.web(a)
	expect("after a year", "Chrome, macOS")
}

func TestGuestsAreNotToldAboutNewDevices(t *testing.T) {
	s, d, _ := newTestStore(t)
	u, err := s.UpsertUser(context.Background(), "g@x.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	owner := newMember(t, s, "o@x.com")
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p', ?, 't', 1, 1, 1);
		INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES ('p', 'g@x.com', 'view', ?, 1, 9999999999)`, owner.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	told := watchDevices(s)
	for range 2 {
		if _, err := s.createSession(context.Background(), u.ID, 0, signIn{method: "google", device: time.Now().String()}); err != nil {
			t.Fatal(err)
		}
	}
	if len(*told) != 0 {
		t.Errorf("told %q", *told)
	}
}

func TestLastUseIsWrittenEveryTenMinutes(t *testing.T) {
	s, d, c := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	token, _ := newVisitor(t, s, "google", macChrome).web(u)
	if _, err := d.Exec(`CREATE TABLE writes(n); CREATE TRIGGER count_writes AFTER UPDATE ON sessions BEGIN INSERT INTO writes VALUES (1); END`); err != nil {
		t.Fatal(err)
	}
	start := c.t
	for range 59 {
		c.t = c.t.Add(10 * time.Second)
		alive(t, s, token, true)
	}
	if n := count(t, d, `SELECT count(*) FROM writes`); n != 0 {
		t.Fatalf("writes within ten minutes = %d", n)
	}
	c.t = start.Add(10 * time.Minute)
	alive(t, s, token, true)
	alive(t, s, token, true)
	if n, at := count(t, d, `SELECT count(*) FROM writes`), count(t, d, `SELECT last_used_at FROM sessions`); n != 1 || int64(at) != c.t.Unix() {
		t.Fatalf("writes = %d, last use = %d", n, at)
	}
	if _, err := d.Exec(`UPDATE sessions SET last_used_at = NULL`); err != nil {
		t.Fatal(err)
	}
	alive(t, s, token, true)
	if at := count(t, d, `SELECT COALESCE(last_used_at, 0) FROM sessions`); int64(at) != c.t.Unix() {
		t.Errorf("a session from before = %d", at)
	}
}

func TestEndingSessions(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	a, b := newMember(t, s, "a@x.com"), newMember(t, s, "b@x.com")
	var audits []string
	s.OnAudit(func(_ context.Context, _ int64, action, _ string, details map[string]any) {
		audits = append(audits, action)
		if len(details) > 0 && action != "session_end_all" {
			t.Errorf("%s says %v", action, details)
		}
	})
	hooks := 0
	s.OnSessionEnd(func() { hooks++ })
	told := watchDevices(s)

	laptop, phone, other := newVisitor(t, s, "google", macChrome), newVisitor(t, s, "google", iphoneSafari), newVisitor(t, s, "google", windowsEdge)
	here, me := laptop.web(a)
	there, phoneUser := phone.app(a)
	third, _ := other.web(a)
	theirs, bob := other.web(b)
	for tok, sess := range map[string]int64{"phone": phoneUser.Session, "bob": bob.Session} {
		if _, err := d.Exec(`INSERT INTO push_devices(user_id, platform, token, created_at, last_seen_at, session_id) SELECT user_id, 'fcm', ?, 1, 1, id FROM sessions WHERE id = ?`, tok, sess); err != nil {
			t.Fatal(err)
		}
	}
	*told = nil

	keyUser := me
	keyUser.Session = 0
	if err := s.EndSession(ctx, keyUser, phoneUser.Session); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("end with an API key = %v", err)
	}
	if err := s.EndOtherSessions(ctx, keyUser); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("end others with an API key = %v", err)
	}
	if _, err := s.Sessions(ctx, keyUser); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("list with an API key = %v", err)
	}
	if err := s.EndSession(ctx, me, bob.Session); !errors.Is(err, ErrNoDevice) {
		t.Errorf("end someone else's = %v", err)
	}
	alive(t, s, theirs, true)
	if err := s.EndSession(ctx, me, phoneUser.Session); err != nil {
		t.Fatal(err)
	}
	alive(t, s, there, false)
	alive(t, s, third, true)
	alive(t, s, here, true)
	if n := count(t, d, `SELECT count(*) FROM push_devices WHERE token = 'phone'`); n != 0 {
		t.Error("the push token outlived its session")
	}
	if ok, err := s.SessionAlive(ctx, phoneUser.Session); ok || err != nil {
		t.Errorf("ended session alive = %v %v", ok, err)
	}
	if ok, err := s.SessionAlive(ctx, me.Session); !ok || err != nil {
		t.Errorf("own session alive = %v %v", ok, err)
	}
	if phone.app(a); len(*told) != 1 {
		t.Errorf("sign-in from a device that was ended told %q", *told)
	}

	if _, err := d.Exec(`INSERT INTO push_devices(user_id, platform, token, created_at, last_seen_at) VALUES (?, 'fcm', 'unlinked', 1, 1)`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMobileCode(ctx, a.ID, challengeOf(testVerifier)); err != nil {
		t.Fatal(err)
	}
	if err := s.EndOtherSessions(ctx, me); err != nil {
		t.Fatal(err)
	}
	alive(t, s, here, true)
	alive(t, s, third, false)
	alive(t, s, theirs, true)
	if n := count(t, d, `SELECT (SELECT count(*) FROM mobile_codes) + (SELECT count(*) FROM push_devices WHERE user_id = ?)`, a.ID); n != 0 {
		t.Errorf("codes and push tokens left = %d", n)
	}
	*told = nil
	if laptop.web(a); len(*told) != 0 {
		t.Errorf("own browser is new after ending the others: %q", *told)
	}
	if err := s.EndSession(ctx, me, me.Session); err != nil {
		t.Fatal(err)
	}
	alive(t, s, here, false)
	if hooks != 3 || strings.Join(audits, " ") != "session_end session_end_others session_end" {
		t.Errorf("hooks = %d, audit = %q", hooks, audits)
	}
}

func TestAdministratorEndsAllSessionsOfAMember(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	a, b := newMember(t, s, "a@x.com"), newMember(t, s, "b@x.com")
	admin, err := s.UpsertUser(ctx, testAdmin, "", "")
	if err != nil {
		t.Fatal(err)
	}
	laptop := newVisitor(t, s, "google", macChrome)
	mine, _ := laptop.web(a)
	theirs, bob := newVisitor(t, s, "google", macChrome).web(b)
	_, boss := newVisitor(t, s, "google", macChrome).web(admin)
	var audits []string
	s.OnAudit(func(_ context.Context, actor int64, action, _ string, details map[string]any) {
		if actor != boss.ID || details["email"] != "a@x.com" || len(details) != 1 {
			t.Errorf("audit = %d %v", actor, details)
		}
		audits = append(audits, action)
	})
	key := boss
	key.Session = 0
	for _, u := range []User{bob, key} {
		if err := s.EndAllSessions(ctx, u, "a@x.com"); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("end all as %+v = %v", u, err)
		}
	}
	if err := s.EndAllSessions(ctx, boss, "nobody@x.com"); !errors.Is(err, ErrNoDevice) {
		t.Errorf("end all of a stranger = %v", err)
	}
	if err := s.EndAllSessions(ctx, boss, " A@x.com"); err != nil {
		t.Fatal(err)
	}
	alive(t, s, mine, false)
	alive(t, s, theirs, true)
	if len(audits) != 1 || audits[0] != "session_end_all" {
		t.Errorf("audit = %q", audits)
	}
	if n := count(t, d, `SELECT count(*) FROM known_devices WHERE user_id = ?`, a.ID); n != 0 {
		t.Errorf("known devices left = %d", n)
	}
	told := watchDevices(s)
	if laptop.web(a); len(*told) != 1 {
		t.Errorf("sign-in after an administrator ended all told %q", *told)
	}
}

func TestAPendingAppSignInEndsWithTheOthers(t *testing.T) {
	s, _, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	_, me := newVisitor(t, s, "google", macChrome).web(u)
	v := newVisitor(t, s, "google", iphoneSafari)
	w := httptest.NewRecorder()
	v.flow.finishWith(w, v.request(http.MethodGet, "/auth/callback", ""), u, 0, mobileNext+challengeOf(testVerifier))
	v.keep(w)
	_, tok, _ := strings.Cut(w.Body.String(), `name="t" value="`)
	tok, _, _ = strings.Cut(tok, `"`)
	if err := s.EndOtherSessions(context.Background(), me); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	if MobileConfirm(s)(w, v.request(http.MethodPost, "/auth/mobile/confirm", "t="+tok)); w.Code != http.StatusForbidden {
		t.Errorf("confirm after ending the others = %d", w.Code)
	}
}

func TestNothingIsLeftOfARemovedMember(t *testing.T) {
	s, d, c := newTestStore(t)
	ctx := context.Background()
	u := newMember(t, s, "a@x.com")
	hooks := 0
	s.OnSessionEnd(func() { hooks++ })
	v := newVisitor(t, s, "google", macChrome)
	v.web(u)
	if _, err := d.Exec(`INSERT INTO push_devices(user_id, platform, token, created_at, last_seen_at) VALUES (?, 'fcm', 'unlinked', 1, 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMobileCode(ctx, u.ID, challengeOf(testVerifier)); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAllowed(ctx, "a@x.com"); err != nil {
		t.Fatal(err)
	}
	left := `SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM known_devices) + (SELECT count(*) FROM push_devices) + (SELECT count(*) FROM mobile_codes) + (SELECT sum(signed_in) FROM users)`
	if n := count(t, d, left); n != 0 || hooks != 1 {
		t.Errorf("rows left = %d, hooks = %d", n, hooks)
	}
	newMember(t, s, "a@x.com")
	v.web(u)
	c.t = c.t.Add(366 * 24 * time.Hour)
	if _, err := s.PurgeExpiredSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM known_devices)`); n != 0 || hooks != 2 {
		t.Errorf("rows after the purge = %d, hooks = %d", n, hooks)
	}
}

func TestSignOutKeepsTheDeviceAndEndsItsStreams(t *testing.T) {
	s, _, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	hooks := 0
	s.OnSessionEnd(func() { hooks++ })
	told := watchDevices(s)
	v := newVisitor(t, s, "google", macChrome)
	token, _ := v.web(u)
	if err := s.DeleteSession(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if v.web(u); hooks != 1 || len(*told) != 0 {
		t.Errorf("hooks = %d, told %q", hooks, *told)
	}
}

func TestEarlierSessionOfThisBrowserIsMarked(t *testing.T) {
	s, _, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	v := newVisitor(t, s, "google", macChrome)
	_, first := v.web(u)
	_, me := v.web(u)
	newVisitor(t, s, "google", macChrome).web(u)
	list, err := s.Sessions(context.Background(), me)
	if err != nil || len(list) != 3 {
		t.Fatalf("sessions = %+v %v", list, err)
	}
	for _, x := range list {
		if x.SameBrowser != (x.ID == first.Session) {
			t.Errorf("session = %+v", x)
		}
	}
}

func TestPasskeyRemovalEndsItsStreams(t *testing.T) {
	s, d, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	if _, err := d.Exec(`INSERT INTO passkeys(id, user_id, credential_id, credential, name, created_at) VALUES (1, ?, x'01', '{}', 'k', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	pk, err := NewPasskeys(config.Config{AppOrigin: testOrigin, SessionTTL: time.Hour}, s)
	if err != nil {
		t.Fatal(err)
	}
	hooks := 0
	s.OnSessionEnd(func() { hooks++ })
	if err := pk.Remove(context.Background(), u, 1, false); err != nil || hooks != 1 {
		t.Errorf("remove = %v, hooks = %d", err, hooks)
	}
}

func TestAppCodeAndSessionAreOneTransaction(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	u := newMember(t, s, "a@x.com")
	code, err := s.CreateMobileCode(ctx, u.ID, challengeOf(testVerifier))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE TRIGGER no_session BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ExchangeMobileCode(ctx, code, testVerifier); err == nil {
		t.Fatal("exchanged without a session")
	}
	if n := count(t, d, `SELECT count(*) FROM mobile_codes`); n != 1 {
		t.Errorf("codes after a failed sign-in = %d, want 1: the code was taken in its own transaction", n)
	}
}

func TestEndingTheOthersCatchesAnAppConfirmationUnderWay(t *testing.T) {
	s, d, _ := newTestStore(t)
	u := newMember(t, s, "a@x.com")
	_, me := newVisitor(t, s, "google", macChrome).web(u)
	v := newVisitor(t, s, "google", iphoneSafari)
	w := httptest.NewRecorder()
	v.flow.finishWith(w, v.request(http.MethodGet, "/auth/callback", ""), u, 0, mobileNext+challengeOf(testVerifier))
	v.keep(w)
	_, tok, _ := strings.Cut(w.Body.String(), `name="t" value="`)
	tok, _, _ = strings.Cut(tok, `"`)

	busy, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Rollback()
	confirmed, ended := make(chan int, 1), make(chan error, 1)
	r := v.request(http.MethodPost, "/auth/mobile/confirm", "t="+tok)
	go func() {
		w := httptest.NewRecorder()
		MobileConfirm(s)(w, r)
		confirmed <- w.Code
	}()
	for deadline := time.Now().Add(5 * time.Second); pendingMobile.mu.TryLock(); time.Sleep(time.Millisecond) {
		pendingMobile.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the confirmation lets go of its entry before the code is stored")
		}
	}
	go func() { ended <- s.EndOtherSessions(context.Background(), me) }()
	if err := busy.Rollback(); err != nil {
		t.Fatal(err)
	}
	if code := <-confirmed; code != http.StatusFound {
		t.Fatalf("confirm = %d", code)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if n := count(t, d, `SELECT count(*) FROM mobile_codes`); n != 0 {
		t.Errorf("codes left = %d", n)
	}
}

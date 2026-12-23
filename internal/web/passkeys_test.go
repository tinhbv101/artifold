package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/auth/passkeytest"
	"teampages/internal/pages"
)

const passkeyAppOrigin = "http://localhost:8080"

type passkeyEnv struct {
	testEnv
	added, removed, cloned []string
}

func newPasskeyEnv(t *testing.T) *passkeyEnv {
	t.Helper()
	e := &passkeyEnv{testEnv: newTestEnv(t)}
	pk, err := auth.NewPasskeys(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	pk.OnAdd(func(_ context.Context, userID int64, name string) {
		e.added = append(e.added, strconv.FormatInt(userID, 10)+":"+name)
	})
	pk.OnRemove(func(_ context.Context, userID int64, name string) {
		e.removed = append(e.removed, strconv.FormatInt(userID, 10)+":"+name)
	})
	pk.OnClone(func(_ context.Context, userID int64, name string) {
		e.cloned = append(e.cloned, strconv.FormatInt(userID, 10)+":"+name)
	})
	e.deps.Passkeys = pk
	e.srv = NewServer(e.deps)
	return e
}

// browser is a cookie jar without a session, as on the login page.
type browser struct {
	t       *testing.T
	srv     http.Handler
	cookies map[string]string
	site    string
	ip      string
}

func (e *passkeyEnv) browser(t *testing.T) *browser {
	return &browser{t: t, srv: e.srv, cookies: map[string]string{}, site: "same-origin", ip: "198.51.100.7"}
}

func (b *browser) send(method, path string, v url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
	r.Host, r.RemoteAddr = "localhost:8080", b.ip+":1234"
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", b.site)
	}
	for k, val := range b.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: val})
	}
	w := httptest.NewRecorder()
	b.srv.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return w
}

func (b *browser) begin(more ...string) []byte {
	b.t.Helper()
	w := b.send(http.MethodPost, "/auth/passkey/begin", passkeytest.Form("", more...))
	if w.Code != http.StatusOK {
		b.t.Fatalf("begin = %d %s", w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func (b *browser) signIn(k *passkeytest.Key, more ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form(k.Get(b.begin(more...)), more...))
}

func (e *passkeyEnv) member(t *testing.T, email string) (client, *browser) {
	t.Helper()
	c := e.login(t, email)
	b := e.browser(t)
	b.cookies[auth.SessionCookie] = c.sess
	return c, b
}

func withCSRF(b *browser, v url.Values) url.Values {
	v.Set("csrf", auth.CSRFToken(testCfg.SigningKey, b.cookies[auth.SessionCookie]))
	return v
}

func addPasskey(b *browser, k *passkeytest.Key, name string) *httptest.ResponseRecorder {
	b.t.Helper()
	w := b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{}))
	if w.Code != http.StatusOK {
		b.t.Fatalf("add begin = %d %s", w.Code, w.Body)
	}
	return b.send(http.MethodPost, "/settings/passkeys", withCSRF(b, passkeytest.Form(k.Create(w.Body.Bytes()), "name", name)))
}

func (e *passkeyEnv) registered(t *testing.T, email string, tune ...func(*passkeytest.Key)) (client, *passkeytest.Key) {
	t.Helper()
	c, b := e.member(t, email)
	k := passkeytest.New(t, passkeyAppOrigin)
	for _, f := range tune {
		f(k)
	}
	if w := addPasskey(b, k, "Laptop"); w.Code != http.StatusSeeOther {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	return c, k
}

func synced(k *passkeytest.Key)   { k.Synced = true }
func counting(k *passkeytest.Key) { k.Counting = true }
func extended(k *passkeytest.Key) { k.Counting, k.Extended = true, true }

func (e *passkeyEnv) audited(t *testing.T, action string) []audit.Entry {
	t.Helper()
	list, err := e.deps.Audit.List(context.Background(), audit.Filter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (b *browser) user(e *passkeyEnv) (auth.User, error) {
	return e.store.SessionUser(context.Background(), b.cookies[auth.SessionCookie])
}

func refused(t *testing.T, what string, b *browser, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusForbidden || b.cookies[auth.SessionCookie] != "" {
		t.Errorf("%s: %d, session %q", what, w.Code, b.cookies[auth.SessionCookie])
	}
}

func TestPasskeySignsInOnAnotherBrowser(t *testing.T) {
	for name, tune := range map[string]func(*passkeytest.Key){"synced": synced, "counting": counting, "security key with extension outputs": extended, "plain": func(*passkeytest.Key) {}} {
		t.Run(name, func(t *testing.T) {
			e := newPasskeyEnv(t)
			if _, err := e.store.UpsertUser(context.Background(), "ann@x.com", "Ann", "pic"); err != nil {
				t.Fatal(err)
			}
			c, k := e.registered(t, "ann@x.com", tune)
			for range 3 {
				b := e.browser(t)
				w := b.signIn(k, "next", "/a/x?y=1&z=2")
				if w.Code != http.StatusFound || w.Header().Get("Location") != "/a/x?y=1&z=2" {
					t.Fatalf("sign in = %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
				}
				if u, err := b.user(e); err != nil || u.ID != c.user.ID {
					t.Fatalf("session user = %+v %v", u, err)
				}
			}
			list, err := e.store.Passkeys(context.Background(), c.user.ID)
			if err != nil || len(list) != 1 || list[0].Name != "Laptop" || list[0].LastUsedAt == nil || time.Since(list[0].CreatedAt) > time.Minute {
				t.Fatalf("passkeys = %+v %v", list, err)
			}
			if got := e.audited(t, "passkey_login"); len(got) != 3 || got[0].ActorEmail != "ann@x.com" {
				t.Errorf("sign-in audit = %+v", got)
			}
		})
	}
}

func TestPasskeySignInKeepsTheProfile(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com")
	if _, err := e.store.UpsertUser(context.Background(), "ann@x.com", "Ann", "https://pic.example.test/a"); err != nil {
		t.Fatal(err)
	}
	e.browser(t).signIn(k)
	if u, err := e.store.UserByID(context.Background(), c.user.ID); err != nil || u.Name != "Ann" || u.AvatarURL != "https://pic.example.test/a" {
		t.Fatalf("profile = %+v %v", u, err)
	}
}

func TestPasskeyOptions(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com")
	o := passkeytest.Parse(t, e.browser(t).begin()).PublicKey
	if o.RPID != "localhost" || o.UserVerification != "required" || len(o.Allow) != 0 || len(o.Challenge) < 40 {
		t.Errorf("sign-in options = %+v", o)
	}
	_, b := e.member(t, "ann@x.com")
	w := b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{}))
	o = passkeytest.Parse(t, w.Body.Bytes()).PublicKey
	if o.RP.ID != "localhost" || o.Attestation != "none" || o.Selection.ResidentKey != "required" || o.Selection.UserVerification != "required" {
		t.Errorf("add options = %+v", o)
	}
	if len(o.Exclude) != 1 || o.Exclude[0].ID != base64.RawURLEncoding.EncodeToString(k.ID) {
		t.Errorf("exclude = %+v", o.Exclude)
	}
	if len(k.UserHandle) != 64 || strings.Contains(string(k.UserHandle), "ann") || strings.Contains(string(k.UserHandle), strconv.FormatInt(c.user.ID, 10)+"\x00") {
		t.Errorf("user handle = %x", k.UserHandle)
	}
	if o.User.ID != base64.RawURLEncoding.EncodeToString(k.UserHandle) {
		t.Error("the handle changed between two passkeys of one person")
	}
}

func TestPasskeyChallengeBelongsToOneBrowserAndWorksOnce(t *testing.T) {
	e := newPasskeyEnv(t)
	_, k := e.registered(t, "ann@x.com", synced)
	finish := func(b *browser, cred string) *httptest.ResponseRecorder {
		return b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form(cred))
	}

	mine, other := e.browser(t), e.browser(t)
	cred := k.Get(mine.begin())
	refused(t, "no cookie", other, finish(other, cred))
	other.begin()
	refused(t, "cookie of another challenge", other, finish(other, cred))

	jar := mine.cookies["__Host-tp_passkey"]
	if w := finish(mine, cred); w.Code != http.StatusFound {
		t.Fatalf("first use = %d", w.Code)
	}
	if mine.cookies["__Host-tp_passkey"] != "" {
		t.Error("the challenge cookie outlives its use")
	}
	again := e.browser(t)
	again.cookies["__Host-tp_passkey"] = jar
	refused(t, "replay with the saved cookie", again, finish(again, cred))

	forged := e.browser(t)
	cred = k.Get(forged.begin())
	forged.cookies["__Host-tp_passkey"] = "x" + forged.cookies["__Host-tp_passkey"]
	refused(t, "changed cookie", forged, finish(forged, cred))
	redirected := e.browser(t)
	cred = k.Get(redirected.begin("next", "/a/mine"))
	parts := strings.Split(redirected.cookies["__Host-tp_passkey"], ".")
	redirected.cookies["__Host-tp_passkey"] = parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte("/a/theirs")) + "." + parts[2]
	refused(t, "changed destination", redirected, finish(redirected, cred))
	forged.cookies["__Host-tp_passkey"] = "garbage"
	refused(t, "garbage cookie", forged, finish(forged, cred))
}

func TestPasskeyBeginStoresNothing(t *testing.T) {
	e := newPasskeyEnv(t)
	for i := range 50 {
		b := e.browser(t)
		b.ip = "203.0.113." + strconv.Itoa(i)
		b.begin()
	}
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM passkey_spent`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after 50 starts = %d %v", n, err)
	}
}

func TestPasskeyRefusalsLookTheSame(t *testing.T) {
	e := newPasskeyEnv(t)
	ctx := context.Background()
	_, good := e.registered(t, "ann@x.com")
	_, gone := e.registered(t, "bob@x.com")
	if err := e.store.RemoveAllowed(ctx, "bob@x.com"); err != nil {
		t.Fatal(err)
	}
	unknown := passkeytest.New(t, passkeyAppOrigin)
	unknown.UserHandle = make([]byte, 64)
	stolen := passkeytest.New(t, passkeyAppOrigin)
	stolen.ID, stolen.UserHandle = good.ID, good.UserHandle
	wrongPerson := *good
	wrongPerson.UserHandle = gone.UserHandle
	unverified := *good
	unverified.Unverified = true
	elsewhere := *good
	elsewhere.Origin = testCfg.ContentOrigin
	evil := *good
	evil.Origin = "https://localhost.example.test"

	var first string
	for name, k := range map[string]*passkeytest.Key{"unknown": unknown, "removed member": gone, "wrong signature": stolen,
		"someone else's handle": &wrongPerson, "no user verification": &unverified, "content origin": &elsewhere, "other origin": &evil} {
		b := e.browser(t)
		w := b.signIn(k)
		refused(t, name, b, w)
		if first == "" {
			first = w.Body.String()
		}
		if w.Body.String() != first {
			t.Errorf("%s answers differently", name)
		}
	}
	b := e.browser(t)
	b.begin()
	w := b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form("{not json"))
	refused(t, "garbage", b, w)
	if w.Body.String() != first {
		t.Error("garbage answers differently")
	}
	if !strings.Contains(first, `role="alert"`) || !strings.Contains(first, "/auth/google") {
		t.Errorf("a refusal must keep the login page: %s", first)
	}
}

func TestPasskeySignInNeedsOurOwnPage(t *testing.T) {
	e := newPasskeyEnv(t)
	_, k := e.registered(t, "ann@x.com")
	b := e.browser(t)
	b.site = "cross-site"
	if w := b.send(http.MethodPost, "/auth/passkey/begin", nil); w.Code != http.StatusForbidden || len(b.cookies) != 0 {
		t.Errorf("cross-site begin = %d %v", w.Code, b.cookies)
	}
	b.site = "same-origin"
	cred := k.Get(b.begin())
	b.site = "cross-site"
	refused(t, "cross-site finish", b, b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form(cred)))
}

func TestPasskeySignInIsRateLimited(t *testing.T) {
	e := newPasskeyEnv(t)
	b := e.browser(t)
	limited := false
	for range 80 {
		if w := b.send(http.MethodPost, "/auth/passkey/begin", nil); w.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("80 starts in a row from one address")
	}
	if w := b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form("{}")); w.Code != http.StatusTooManyRequests {
		t.Errorf("finish after the limit = %d", w.Code)
	}
	other := e.browser(t)
	other.ip = "203.0.113.9"
	other.begin()
}

func TestPasskeyCloneIsRefusedAndAudited(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com", counting)
	clone := *k
	for range 2 {
		if w := e.browser(t).signIn(k); w.Code != http.StatusFound {
			t.Fatalf("sign in = %d", w.Code)
		}
	}
	b := e.browser(t)
	refused(t, "clone", b, b.signIn(&clone))
	if got := e.audited(t, "passkey_clone"); len(got) != 1 || got[0].ActorEmail != "ann@x.com" || !strings.Contains(got[0].Details, "Laptop") {
		t.Fatalf("clone audit = %+v", got)
	}
	if want := strconv.FormatInt(c.user.ID, 10) + ":Laptop"; len(e.cloned) != 1 || e.cloned[0] != want {
		t.Errorf("told about %v, want only %s", e.cloned, want)
	}
	if w := e.browser(t).signIn(k); w.Code != http.StatusFound {
		t.Fatalf("the original after a clone attempt = %d", w.Code)
	}
}

func TestPasskeyBackupFlagIsKept(t *testing.T) {
	e := newPasskeyEnv(t)
	_, k := e.registered(t, "ann@x.com", synced)
	k.Synced = false
	b := e.browser(t)
	refused(t, "backup eligibility changed", b, b.signIn(k))
}

func TestPasskeyEndsWithMembership(t *testing.T) {
	e := newPasskeyEnv(t)
	ctx := context.Background()
	c, k := e.registered(t, "ann@x.com")
	owner := e.login(t, "owner@x.com")
	b := e.browser(t)
	late := k.Get(b.begin())
	if err := e.store.RemoveAllowed(auth.WithUser(ctx, owner.user, ""), "ann@x.com"); err != nil {
		t.Fatal(err)
	}
	refused(t, "removed while signing in", b, b.send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form(late)))
	if _, err := e.store.SessionUser(ctx, c.sess); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("session after removal: %v", err)
	}
	var rows, handles int
	if err := e.db.QueryRow(`SELECT (SELECT count(*) FROM passkeys), (SELECT count(*) FROM users WHERE passkey_handle IS NOT NULL)`).Scan(&rows, &handles); err != nil || rows != 0 || handles != 0 {
		t.Errorf("left after removal: %d passkeys, %d handles, %v", rows, handles, err)
	}
	if got := e.audited(t, "passkey_remove"); len(got) != 1 || !strings.Contains(got[0].Details, "ann@x.com") {
		t.Errorf("removal audit = %+v", got)
	}
	if err := e.store.AddAllowed(ctx, "ann@x.com"); err != nil {
		t.Fatal(err)
	}
	b = e.browser(t)
	refused(t, "added again", b, b.signIn(k))
}

func TestPasskeyIsUselessForAGuest(t *testing.T) {
	e := newPasskeyEnv(t)
	owner := e.login(t, "owner@x.com")
	_, k := e.registered(t, "ann@x.com")
	if _, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = 'ann@x.com'`); err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(context.Background(), owner.user, "T", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(context.Background(), owner.user, p.ID, "ann@x.com", "view", time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	b := e.browser(t)
	refused(t, "guest", b, b.signIn(k))

	guest := e.browser(t)
	u, err := e.store.UserByEmail(context.Background(), "ann@x.com")
	if err != nil {
		t.Fatal(err)
	}
	if guest.cookies[auth.SessionCookie], err = e.store.CreateSession(context.Background(), u.ID); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][2]string{{http.MethodGet, "/settings/passkeys"}, {http.MethodPost, "/settings/passkeys/begin"}, {http.MethodPost, "/settings/passkeys"}} {
		if w := guest.send(r[0], r[1], withCSRF(guest, url.Values{})); w.Code != http.StatusNotFound {
			t.Errorf("guest %s %s = %d", r[0], r[1], w.Code)
		}
	}
}

func TestAddingAPasskeyNeedsARecentSignIn(t *testing.T) {
	e := newPasskeyEnv(t)
	_, b := e.member(t, "ann@x.com")
	age := func(by time.Duration) {
		t.Helper()
		if _, err := e.db.Exec(`UPDATE sessions SET created_at = ?`, time.Now().Add(-by).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	page := func() string { return b.send(http.MethodGet, "/settings/passkeys", nil).Body.String() }
	if body := page(); !strings.Contains(body, "data-passkey-add") {
		t.Fatalf("no add form right after signing in: %s", body)
	}
	begun := b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{}))
	age(time.Hour)
	k := passkeytest.New(t, passkeyAppOrigin)
	if w := b.send(http.MethodPost, "/settings/passkeys", withCSRF(b, passkeytest.Form(k.Create(begun.Body.Bytes()), "name", "x"))); w.Code != http.StatusForbidden {
		t.Errorf("finish with an old session = %d", w.Code)
	}
	if w := b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{})); w.Code != http.StatusForbidden {
		t.Errorf("begin with an old session = %d", w.Code)
	}
	if body := page(); strings.Contains(body, "data-passkey-add") || !strings.Contains(body, `href="/login?next=%2Fsettings%2Fpasskeys"`) {
		t.Errorf("an old session must be asked to sign in again: %s", body)
	}
	if len(e.added) != 0 {
		t.Errorf("added = %v", e.added)
	}
}

func TestAddingAPasskeyChecksTheCeremony(t *testing.T) {
	e := newPasskeyEnv(t)
	_, ann := e.member(t, "ann@x.com")
	_, bob := e.member(t, "bob@x.com")
	begin := func(b *browser) []byte {
		return b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{})).Body.Bytes()
	}
	add := func(b *browser, cred, name string) int {
		return b.send(http.MethodPost, "/settings/passkeys", withCSRF(b, passkeytest.Form(cred, "name", name))).Code
	}
	k := passkeytest.New(t, passkeyAppOrigin)

	k.Unverified = true
	if code := add(ann, k.Create(begin(ann)), "x"); code != http.StatusBadRequest {
		t.Errorf("without user verification = %d", code)
	}
	k.Unverified = false
	k.Origin = testCfg.ContentOrigin
	if code := add(ann, k.Create(begin(ann)), "x"); code != http.StatusBadRequest {
		t.Errorf("from the content origin = %d", code)
	}
	k.Origin = passkeyAppOrigin
	cred := k.Create(begin(ann))
	bob.cookies["__Host-tp_passkey"] = ann.cookies["__Host-tp_passkey"]
	if code := add(bob, cred, "x"); code != http.StatusBadRequest {
		t.Errorf("another person's ceremony = %d", code)
	}
	_, annElsewhere := e.member(t, "ann@x.com")
	cred = k.Create(begin(ann))
	annElsewhere.cookies["__Host-tp_passkey"] = ann.cookies["__Host-tp_passkey"]
	if code := add(annElsewhere, cred, "x"); code != http.StatusBadRequest {
		t.Errorf("the ceremony of another session = %d", code)
	}
	signIn := e.browser(t)
	challenge := passkeytest.Parse(t, signIn.begin()).PublicKey.Challenge
	mixed := passkeytest.Parse(t, begin(ann))
	mixed.PublicKey.Challenge = challenge
	options, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	ann.cookies["__Host-tp_passkey"] = signIn.cookies["__Host-tp_passkey"]
	if code := add(ann, k.Create(options), "x"); code != http.StatusBadRequest {
		t.Errorf("a sign-in challenge used to add = %d", code)
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 101)} {
		if code := add(ann, k.Create(begin(ann)), name); code != http.StatusBadRequest {
			t.Errorf("name %q = %d", name, code)
		}
	}
	jar := func() string { return ann.cookies["__Host-tp_passkey"] }
	cred = k.Create(begin(ann))
	saved := jar()
	if code := add(ann, cred, "Phone"); code != http.StatusSeeOther {
		t.Fatalf("add = %d", code)
	}
	ann.cookies["__Host-tp_passkey"] = saved
	if code := add(ann, cred, "Phone"); code != http.StatusBadRequest {
		t.Errorf("replayed add = %d", code)
	}
	if code := add(bob, k.Create(begin(bob)), "Phone"); code != http.StatusBadRequest {
		t.Errorf("a credential that belongs to someone else = %d", code)
	}
	if w := ann.send(http.MethodPost, "/settings/passkeys/begin", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("begin without a CSRF token = %d", w.Code)
	}
	if len(e.added) != 1 || !strings.HasSuffix(e.added[0], ":Phone") {
		t.Errorf("told about = %v", e.added)
	}
	if got := e.audited(t, "passkey_add"); len(got) != 1 || !strings.Contains(got[0].Details, "Phone") {
		t.Errorf("add audit = %+v", got)
	}
}

func TestPasskeysPerPersonAreCapped(t *testing.T) {
	e := newPasskeyEnv(t)
	c, b := e.member(t, "ann@x.com")
	for i := range 19 {
		if w := addPasskey(b, passkeytest.New(t, passkeyAppOrigin), "k"+strconv.Itoa(i)); w.Code != http.StatusSeeOther {
			t.Fatalf("passkey %d = %d", i, w.Code)
		}
	}
	tab := e.browser(t)
	tab.cookies[auth.SessionCookie] = c.sess
	key := passkeytest.New(t, passkeyAppOrigin)
	begun := tab.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(tab, url.Values{}))
	if w := addPasskey(b, passkeytest.New(t, passkeyAppOrigin), "last"); w.Code != http.StatusSeeOther {
		t.Fatalf("the last passkey = %d", w.Code)
	}
	if w := tab.send(http.MethodPost, "/settings/passkeys", withCSRF(tab, passkeytest.Form(key.Create(begun.Body.Bytes()), "name", "over"))); w.Code != http.StatusBadRequest {
		t.Errorf("finish over the cap = %d", w.Code)
	}
	if w := b.send(http.MethodPost, "/settings/passkeys/begin", withCSRF(b, url.Values{})); w.Code != http.StatusBadRequest {
		t.Errorf("begin over the cap = %d", w.Code)
	}
	if list, err := e.store.Passkeys(context.Background(), c.user.ID); err != nil || len(list) != 20 {
		t.Errorf("%d passkeys, %v", len(list), err)
	}
}

func TestPeopleSeeAndRemoveTheirOwnPasskeys(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com")
	bob := e.login(t, "bob@x.com")
	if _, err := e.db.Exec(`UPDATE sessions SET created_at = 0`); err != nil {
		t.Fatal(err)
	}
	list, err := e.store.Passkeys(context.Background(), c.user.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("passkeys = %v %v", list, err)
	}
	path := "/settings/passkeys/" + strconv.FormatInt(list[0].ID, 10) + "/delete"
	if body := c.get("/settings/passkeys").Body.String(); !strings.Contains(body, "Laptop") || !strings.Contains(body, path) {
		t.Fatalf("settings page = %s", body)
	}
	if !strings.Contains(c.get("/keys").Body.String(), `href="/settings/passkeys"`) {
		t.Error("settings do not link to passkeys")
	}
	if body := bob.get("/settings/passkeys").Body.String(); strings.Contains(body, "Laptop") {
		t.Error("another member sees the passkey")
	}
	if w := bob.form(path, url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("another member removes it = %d", w.Code)
	}
	if w := bob.form("/admin/passkeys/"+strconv.FormatInt(list[0].ID, 10)+"/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("a member on the admin route = %d", w.Code)
	}
	if w := c.form(path, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d", w.Code)
	}
	b := e.browser(t)
	refused(t, "removed passkey", b, b.signIn(k))
	if want := strconv.FormatInt(c.user.ID, 10) + ":Laptop"; len(e.removed) != 1 || e.removed[0] != want {
		t.Errorf("told about %v, want only %s", e.removed, want)
	}
	if got := e.audited(t, "passkey_remove"); len(got) != 1 || got[0].ActorEmail != "ann@x.com" {
		t.Errorf("audit = %+v", got)
	}
}

func TestAdminRemovesAMembersPasskey(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com")
	admin, _ := e.registered(t, testCfg.AdminEmail)
	list, err := e.store.Passkeys(context.Background(), c.user.ID)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	path := "/admin/passkeys/" + strconv.FormatInt(list[0].ID, 10) + "/delete"
	body := admin.get("/admin/whitelist").Body.String()
	if !strings.Contains(body, path) || strings.Count(body, "/admin/passkeys/") != 2 {
		t.Fatalf("members page must list both passkeys: %s", body)
	}
	if w := admin.form(path, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d", w.Code)
	}
	b := e.browser(t)
	refused(t, "removed by the administrator", b, b.signIn(k))
	if want := strconv.FormatInt(c.user.ID, 10) + ":Laptop"; len(e.removed) != 1 || e.removed[0] != want {
		t.Errorf("told about %v, want only %s", e.removed, want)
	}
	if got := e.audited(t, "passkey_remove"); len(got) != 1 || got[0].ActorEmail != testCfg.AdminEmail || !strings.Contains(got[0].Details, "ann@x.com") {
		t.Errorf("audit = %+v", got)
	}
	if w := admin.form(path, url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("remove again = %d", w.Code)
	}
}

func TestPasskeyRoutesRefuseKeysAndBearerTokens(t *testing.T) {
	e := newPasskeyEnv(t)
	c := e.login(t, "ann@x.com")
	key, _, err := e.keys.CreateScoped(context.Background(), c.user.ID, "k", "full")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{key, c.sess} {
		for _, path := range []string{"/settings/passkeys/begin", "/settings/passkeys", "/settings/passkeys/1/delete", "/admin/passkeys/1/delete"} {
			r := httptest.NewRequest(http.MethodPost, path, nil)
			r.Host = "localhost:8080"
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Authorization", "Bearer "+tok)
			w := httptest.NewRecorder()
			e.srv.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s = %d", path, w.Code)
			}
		}
	}
}

func TestMobileSignInWithAPasskey(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com", synced)
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	b := e.browser(t)
	w := b.send(http.MethodGet, "/auth/mobile/start?code_challenge="+challenge, nil)
	body := html.UnescapeString(w.Body.String())
	if w.Code != http.StatusOK || !strings.Contains(body, "data-passkey-login") || !strings.Contains(body, `name="code_challenge" value="`+challenge+`"`) ||
		!strings.Contains(body, "/auth/mobile/start?provider=google&code_challenge="+challenge) {
		t.Fatalf("mobile start = %d %s", w.Code, body)
	}
	if w := b.send(http.MethodGet, "/auth/mobile/start?provider=google&code_challenge=bad", nil); w.Code != http.StatusBadRequest {
		t.Errorf("a named provider still checks the challenge: %d", w.Code)
	}
	if w := b.send(http.MethodPost, "/auth/passkey/begin", url.Values{"code_challenge": {"bad"}}); w.Code != http.StatusForbidden {
		t.Errorf("begin with a bad app challenge = %d", w.Code)
	}
	if w := b.signIn(passkeytest.New(t, passkeyAppOrigin), "code_challenge", challenge); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), `value="`+challenge+`"`) {
		t.Errorf("a refused mobile sign-in must be able to try again: %d", w.Code)
	}
	w = b.signIn(k, "code_challenge", challenge)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ann@x.com") || b.cookies[auth.SessionCookie] != "" {
		t.Fatalf("mobile finish must ask first: %d %s", w.Code, w.Body)
	}
	token := regexp.MustCompile(`name="t" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	w = b.send(http.MethodPost, "/auth/mobile/confirm", url.Values{"t": {token[1]}})
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Scheme != "artifold" {
		t.Fatalf("confirm = %d %v", w.Code, loc)
	}
	if _, u, err := e.store.ExchangeMobileCode(context.Background(), loc.Query().Get("code"), verifier); err != nil || u.ID != c.user.ID {
		t.Fatalf("exchange = %+v %v", u, err)
	}
}

func TestPasskeysOffHidesEverything(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "ann@x.com")
	if strings.Contains(anonGet(e.srv, "/login").Body.String(), "passkey") || strings.Contains(c.get("/keys").Body.String(), "passkey") {
		t.Error("passkeys are offered while off")
	}
	if w := c.get("/settings/passkeys"); w.Code != http.StatusNotFound {
		t.Errorf("settings = %d", w.Code)
	}
}

func TestPasskeyCookieIsLockedDown(t *testing.T) {
	e := newPasskeyEnv(t)
	r := httptest.NewRequest(http.MethodPost, "/auth/passkey/begin", nil)
	r.Host = "localhost:8080"
	r.Header.Set("Origin", passkeyAppOrigin)
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	i := slices.IndexFunc(w.Result().Cookies(), func(c *http.Cookie) bool { return c.Name == "__Host-tp_passkey" })
	if w.Code != http.StatusOK || i < 0 {
		t.Fatalf("begin = %d %v", w.Code, w.Result().Cookies())
	}
	if c := w.Result().Cookies()[i]; !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge <= 0 || c.MaxAge > 600 {
		t.Errorf("cookie = %+v", c)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") != appCSP {
		t.Errorf("headers = %v", w.Header())
	}
	if !json.Valid(w.Body.Bytes()) {
		t.Error("options are not JSON")
	}
	long := e.browser(t)
	long.begin("next", "/"+strings.Repeat(`"`, 2047))
	if n := len(long.cookies["__Host-tp_passkey"]); n == 0 || n > 3900 {
		t.Errorf("cookie with the longest next is %d bytes", n)
	}
}

func TestUsedPasskeyChallengesArePurgedAfterTheyExpire(t *testing.T) {
	e := newPasskeyEnv(t)
	e.registered(t, "ann@x.com")
	left := func() (n int) {
		t.Helper()
		if _, err := e.store.PurgeExpiredSessions(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := e.db.QueryRow(`SELECT count(*) FROM passkey_spent`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := left(); n != 1 {
		t.Fatalf("a challenge that could still be replayed was forgotten: %d left", n)
	}
	if _, err := e.db.Exec(`UPDATE passkey_spent SET expires_at = ?`, time.Now().Unix()-1); err != nil {
		t.Fatal(err)
	}
	if n := left(); n != 0 {
		t.Errorf("%d expired challenges left", n)
	}
}

func TestMobileStartAsksOnlyWhenThereIsAChoice(t *testing.T) {
	sum := sha256.Sum256([]byte(strings.Repeat("v", 50)))
	path := "/auth/mobile/start?code_challenge=" + base64.RawURLEncoding.EncodeToString(sum[:])
	start := func(e *passkeyEnv, more string) int {
		return e.browser(t).send(http.MethodGet, path+more, nil).Code
	}
	e := newPasskeyEnv(t)
	if code := start(e, ""); code != http.StatusFound {
		t.Errorf("one provider and no passkeys = %d, want the provider at once", code)
	}
	if code := start(e, "&provider=passkey"); code != http.StatusOK {
		t.Errorf("passkey asked for by name = %d", code)
	}
	if w := e.browser(t).send(http.MethodGet, "/auth/mobile/start?code_challenge=bad", nil); w.Code != http.StatusBadRequest {
		t.Errorf("bad challenge = %d", w.Code)
	}
	e.registered(t, "ann@x.com")
	if code := start(e, ""); code != http.StatusOK {
		t.Errorf("one provider and a passkey = %d, want the page", code)
	}

	two := newPasskeyEnv(t)
	cfg := testCfg
	cfg.GitHubClientID, cfg.GitHubClientSecret = "gh", "secret"
	two.deps.Logins = auth.Providers(cfg, two.store)
	two.srv = NewServer(two.deps)
	if code := start(two, ""); code != http.StatusOK {
		t.Errorf("two providers = %d, want the page", code)
	}
}

func (b *browser) mobileCode(k *passkeytest.Key, verifier string) (confirm string) {
	b.t.Helper()
	sum := sha256.Sum256([]byte(verifier))
	w := b.signIn(k, "code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
	m := regexp.MustCompile(`name="t" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
	if len(m) != 2 {
		b.t.Fatalf("no confirm page: %d %s", w.Code, w.Body)
	}
	return m[1]
}

func (b *browser) confirmCode(confirm string) string {
	b.t.Helper()
	loc, err := url.Parse(b.send(http.MethodPost, "/auth/mobile/confirm", url.Values{"t": {confirm}}).Header().Get("Location"))
	if err != nil {
		b.t.Fatal(err)
	}
	return loc.Query().Get("code")
}

func TestRemovingAPasskeyEndsTheSessionsItOpened(t *testing.T) {
	for _, by := range []string{"owner", "administrator"} {
		t.Run(by, func(t *testing.T) {
			e := newPasskeyEnv(t)
			ctx := context.Background()
			ann, k := e.registered(t, "ann@x.com", synced)
			_, annTab := e.member(t, "ann@x.com")
			other := passkeytest.New(t, passkeyAppOrigin)
			if w := addPasskey(annTab, other, "Phone"); w.Code != http.StatusSeeOther {
				t.Fatalf("second passkey = %d", w.Code)
			}
			_, bobKey := e.registered(t, "bob@x.com")
			verifier := strings.Repeat("v", 50)

			web, phone, bob := e.browser(t), e.browser(t), e.browser(t)
			web.signIn(k)
			phone.signIn(other)
			bob.signIn(bobKey)
			app := e.browser(t)
			appToken, _, err := e.store.ExchangeMobileCode(ctx, app.confirmCode(app.mobileCode(k, verifier)), verifier)
			if err != nil {
				t.Fatal(err)
			}
			unused := e.browser(t)
			unusedCode := unused.confirmCode(unused.mobileCode(k, verifier))
			waiting := e.browser(t)
			waitingConfirm := waiting.mobileCode(k, verifier)

			list, err := e.store.Passkeys(ctx, ann.user.ID)
			if err != nil {
				t.Fatal(err)
			}
			id := strconv.FormatInt(list[slices.IndexFunc(list, func(p auth.Passkey) bool { return p.Name == "Laptop" })].ID, 10)
			w := (*httptest.ResponseRecorder)(nil)
			if by == "owner" {
				w = ann.form("/settings/passkeys/"+id+"/delete", url.Values{})
			} else {
				w = e.login(t, testCfg.AdminEmail).form("/admin/passkeys/"+id+"/delete", url.Values{})
			}
			if w.Code != http.StatusSeeOther {
				t.Fatalf("remove = %d", w.Code)
			}

			for name, token := range map[string]string{"browser": web.cookies[auth.SessionCookie], "app": appToken} {
				if _, err := e.store.SessionUser(ctx, token); token == "" || !errors.Is(err, auth.ErrNoSession) {
					t.Errorf("%s session of the removed passkey: %v", name, err)
				}
			}
			if _, _, err := e.store.ExchangeMobileCode(ctx, unusedCode, verifier); unusedCode == "" || !errors.Is(err, auth.ErrInvalidCode) {
				t.Errorf("unused app code of the removed passkey: %v", err)
			}
			if code := waiting.confirmCode(waitingConfirm); code != "" {
				t.Error("a sign-in waiting for confirmation still gets a code")
			}
			for name, token := range map[string]string{"provider": ann.sess, "other passkey": phone.cookies[auth.SessionCookie], "other person": bob.cookies[auth.SessionCookie]} {
				if _, err := e.store.SessionUser(ctx, token); err != nil {
					t.Errorf("%s session ended too: %v", name, err)
				}
			}
		})
	}
}

func TestPasskeysShowWhichSignInAddedThem(t *testing.T) {
	e := newPasskeyEnv(t)
	c, k := e.registered(t, "ann@x.com")
	thief := e.browser(t)
	thief.signIn(k)
	planted := passkeytest.New(t, passkeyAppOrigin)
	if w := addPasskey(thief, planted, "Planted"); w.Code != http.StatusSeeOther {
		t.Fatalf("add = %d", w.Code)
	}
	admin := e.login(t, testCfg.AdminEmail)
	page := func(u client, path string) string { return html.UnescapeString(u.get(path).Body.String()) }
	if body := page(c, "/settings/passkeys"); !strings.Contains(body, "từ lần đăng nhập bằng passkey “Laptop”") || !strings.Contains(body, "từ lần đăng nhập không dùng passkey") || strings.Contains(body, "data-passkey-suspect") {
		t.Fatalf("list before removal = %s", body)
	}
	list, err := e.store.Passkeys(context.Background(), c.user.ID)
	if err != nil || len(list) != 2 || list[1].Name != "Laptop" {
		t.Fatalf("passkeys = %+v %v", list, err)
	}
	if w := c.form("/settings/passkeys/"+strconv.FormatInt(list[1].ID, 10)+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d", w.Code)
	}
	for _, body := range []string{page(c, "/settings/passkeys"), page(admin, "/admin/whitelist")} {
		if !strings.Contains(body, "từ lần đăng nhập bằng passkey “Laptop”") || strings.Count(body, "data-passkey-suspect") != 1 {
			t.Errorf("the planted passkey does not stand out: %s", body)
		}
	}
	if w := addPasskey(func() *browser { _, b := e.member(t, "ann@x.com"); return b }(), k, "Laptop"); w.Code != http.StatusSeeOther {
		t.Fatalf("add again = %d", w.Code)
	}
	if body := page(c, "/settings/passkeys"); strings.Count(body, "data-passkey-suspect") != 1 {
		t.Errorf("a new passkey took over the removed one's id: %s", body)
	}
}

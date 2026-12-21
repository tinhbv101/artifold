package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/config"
)

type fakeIdP struct {
	t      *testing.T
	srv    *httptest.Server
	key    *rsa.PrivateKey
	prefix string
	issuer string

	mu        sync.Mutex
	challenge string
	nonce     string
	idClaims  map[string]any
	emails    []githubEmail
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newFakeIdP(t *testing.T, prefix string) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{t: t, key: key, prefix: prefix}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+prefix+"/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": f.issuer, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	})
	token := func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.PostForm.Get("code") != "good-code" || b64(sum[:]) != f.challenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		out := map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600}
		if f.idClaims != nil {
			out["id_token"] = f.sign(f.idClaims)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	}
	mux.HandleFunc("POST /token", token)
	mux.HandleFunc("POST /login/oauth/access_token", token)
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(f.emails)
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"login": "octo", "name": "", "avatar_url": "https://avatars.example.test/u/1"})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) sign(claims map[string]any) string {
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	in := b64(head) + "." + b64(body)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatal(err)
	}
	return in + "." + b64(sig)
}

func (f *fakeIdP) idToken(iss, aud string, extra map[string]any) map[string]any {
	c := map[string]any{"iss": iss, "aud": aud, "sub": "s1", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": f.nonce}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

type flowRun struct {
	start, callback *httptest.ResponseRecorder
}

func runFlow(t *testing.T, f *Flow, idp *fakeIdP, setup func(q url.Values), state string) flowRun {
	t.Helper()
	start := httptest.NewRecorder()
	f.Start(start, httptest.NewRequest(http.MethodGet, "/auth/"+f.Name+"?next=/a/x", nil))
	if start.Code != http.StatusFound {
		t.Fatalf("start = %d %s", start.Code, start.Body)
	}
	loc, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" {
		t.Fatalf("authorize URL lacks PKCE or state: %s", loc)
	}
	idp.mu.Lock()
	idp.challenge, idp.nonce = q.Get("code_challenge"), q.Get("nonce")
	idp.mu.Unlock()
	setup(q)
	if state == "" {
		state = q.Get("state")
	}
	r := httptest.NewRequest(http.MethodGet, "/auth/"+f.Name+"/callback?code=good-code&state="+url.QueryEscape(state), nil)
	for _, c := range start.Result().Cookies() {
		r.AddCookie(c)
	}
	cb := httptest.NewRecorder()
	f.Callback(cb, r)
	return flowRun{start, cb}
}

func signedIn(t *testing.T, s *Store, rec *httptest.ResponseRecorder) (User, bool) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/a/x" {
		return User{}, false
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			u, err := s.SessionUser(context.Background(), c.Value)
			return u, err == nil
		}
	}
	return User{}, false
}

func providerCfg(origin string) config.Config {
	return config.Config{AppOrigin: "https://app.example.test", SessionTTL: time.Hour,
		MSClientID: "ms-app", MSClientSecret: "s", MSTenant: "common",
		GitHubClientID: "gh-app", GitHubClientSecret: "s",
		OIDCIssuer: origin, OIDCClientID: "oidc-app", OIDCClientSecret: "s", OIDCName: "SSO"}
}

func TestOIDCProviderFlow(t *testing.T) {
	tests := []struct {
		name       string
		claims     map[string]any
		badNonce   bool
		badState   bool
		email      string
		wantSignIn bool
		wantCode   int
	}{
		{"verified member", map[string]any{"email": "Tinh@Example.com", "email_verified": true, "name": "Tình"}, false, false, "", true, http.StatusFound},
		{"unverified email", map[string]any{"email": "tinh@example.com", "email_verified": false}, false, false, "", false, http.StatusForbidden},
		{"missing email_verified", map[string]any{"email": "tinh@example.com"}, false, false, "", false, http.StatusForbidden},
		{"not whitelisted", map[string]any{"email": "stranger@example.com", "email_verified": true}, false, false, "", false, http.StatusForbidden},
		{"wrong nonce", map[string]any{"email": "tinh@example.com", "email_verified": true}, true, false, "", false, http.StatusBadRequest},
		{"wrong state", map[string]any{"email": "tinh@example.com", "email_verified": true}, false, true, "", false, http.StatusBadRequest},
		{"invited guest", map[string]any{"email": "guest@out.test", "email_verified": true}, false, false, "guest@out.test", true, http.StatusFound},
		{"domain not allowed", map[string]any{"email": "tinh@example.com", "email_verified": true}, false, false, "", false, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, d, _ := newTestStore(t)
			must := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			must(s.AddAllowed(context.Background(), "tinh@example.com"))
			if tt.email != "" {
				invitePage(t, s, d, "p1", tt.email, time.Now().Add(time.Hour), false)
			}
			idp := newFakeIdP(t, "")
			idp.issuer = idp.srv.URL
			cfg := providerCfg(idp.srv.URL)
			if tt.name == "domain not allowed" {
				cfg.OIDCAllowedDomains = []string{"corp.example.test"}
			}
			f := newOIDC(cfg, s)
			state := ""
			if tt.badState {
				state = "forged"
			}
			run := runFlow(t, f, idp, func(url.Values) {
				nonce := idp.nonce
				if tt.badNonce {
					nonce = "other"
				}
				c := idp.idToken(idp.srv.URL, "oidc-app", tt.claims)
				c["nonce"] = nonce
				idp.idClaims = c
			}, state)
			u, ok := signedIn(t, s, run.callback)
			if run.callback.Code != tt.wantCode || ok != tt.wantSignIn {
				t.Fatalf("callback = %d %s, signed in %v", run.callback.Code, run.callback.Body, ok)
			}
			if ok && (u.Email != NormalizeEmail(tt.claims["email"].(string)) || u.External != (tt.email != "")) {
				t.Fatalf("user = %+v", u)
			}
			var n int
			must(d.QueryRow(`SELECT count(*) FROM users WHERE email NOT IN ('owner@example.com')`).Scan(&n))
			if !tt.wantSignIn && n != 0 {
				t.Fatalf("refused sign-in wrote %d user rows", n)
			}
		})
	}
}

func TestOIDCProviderSendsVerifier(t *testing.T) {
	s, _, _ := newTestStore(t)
	idp := newFakeIdP(t, "")
	idp.issuer = idp.srv.URL
	f := newOIDC(providerCfg(idp.srv.URL), s)
	run := runFlow(t, f, idp, func(url.Values) {
		idp.idClaims = idp.idToken(idp.srv.URL, "oidc-app", map[string]any{"email": "tinh@example.com", "email_verified": true})
		idp.challenge = "tampered"
	}, "")
	if run.callback.Code != http.StatusBadRequest {
		t.Fatalf("callback with a verifier that does not match = %d", run.callback.Code)
	}
}

func TestMicrosoftCommonTenant(t *testing.T) {
	tests := []struct {
		name    string
		iss     string
		claims  map[string]any
		wantIn  bool
		wantErr int
	}{
		{"edov verified", "/tid-1/v2.0", map[string]any{"tid": "tid-1", "email": "tinh@example.com", "xms_edov": true}, true, 0},
		{"consumer account", "/" + msConsumerTenant + "/v2.0", map[string]any{"tid": msConsumerTenant, "email": "tinh@example.com"}, true, 0},
		{"unverified email claim", "/tid-1/v2.0", map[string]any{"tid": "tid-1", "email": "tinh@example.com"}, false, http.StatusForbidden},
		{"issuer of another tenant", "/tid-2/v2.0", map[string]any{"tid": "tid-1", "email": "tinh@example.com", "xms_edov": true}, false, http.StatusBadRequest},
		{"templated issuer", "/{tenantid}/v2.0", map[string]any{"tid": "{tenantid}", "email": "tinh@example.com", "xms_edov": true}, false, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _, _ := newTestStore(t)
			if err := s.AddAllowed(context.Background(), "tinh@example.com"); err != nil {
				t.Fatal(err)
			}
			idp := newFakeIdP(t, "/common/v2.0")
			idp.issuer = idp.srv.URL + "/{tenantid}/v2.0"
			f := newMicrosoft(providerCfg(""), s, idp.srv.URL)
			run := runFlow(t, f, idp, func(url.Values) {
				idp.idClaims = idp.idToken(idp.srv.URL+tt.iss, "ms-app", tt.claims)
			}, "")
			_, ok := signedIn(t, s, run.callback)
			if ok != tt.wantIn || (!tt.wantIn && run.callback.Code != tt.wantErr) {
				t.Fatalf("callback = %d %s, signed in %v", run.callback.Code, run.callback.Body, ok)
			}
		})
	}
}

func TestGitHubProvider(t *testing.T) {
	tests := []struct {
		name   string
		emails []githubEmail
		wantIn bool
	}{
		{"primary verified", []githubEmail{{"other@example.com", false, true}, {"Tinh@Example.com", true, true}}, true},
		{"primary unverified", []githubEmail{{"tinh@example.com", true, false}}, false},
		{"verified but not primary", []githubEmail{{"tinh@example.com", false, true}, {"x@example.com", true, true}}, false},
		{"no emails", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _, _ := newTestStore(t)
			if err := s.AddAllowed(context.Background(), "tinh@example.com"); err != nil {
				t.Fatal(err)
			}
			idp := newFakeIdP(t, "")
			f := newGitHub(providerCfg(""), s, idp.srv.URL, idp.srv.URL)
			run := runFlow(t, f, idp, func(q url.Values) {
				if q.Get("nonce") != "" || !strings.Contains(q.Get("scope"), "user:email") {
					t.Errorf("authorize query = %v", q)
				}
				idp.emails = tt.emails
			}, "")
			u, ok := signedIn(t, s, run.callback)
			if ok != tt.wantIn {
				t.Fatalf("callback = %d %s, signed in %v", run.callback.Code, run.callback.Body, ok)
			}
			if ok && (u.Email != "tinh@example.com" || u.Name != "octo") {
				t.Fatalf("user = %+v", u)
			}
		})
	}
}

func TestProviderCookiesAreSeparate(t *testing.T) {
	s, _, _ := newTestStore(t)
	idp := newFakeIdP(t, "")
	gh := newGitHub(providerCfg(""), s, idp.srv.URL, idp.srv.URL)
	o := newOIDC(providerCfg(idp.srv.URL), s)
	start := httptest.NewRecorder()
	gh.Start(start, httptest.NewRequest(http.MethodGet, "/auth/github", nil))
	loc, _ := url.Parse(start.Header().Get("Location"))
	r := httptest.NewRequest(http.MethodGet, "/auth/oidc/callback?code=good-code&state="+loc.Query().Get("state"), nil)
	for _, c := range start.Result().Cookies() {
		r.AddCookie(c)
	}
	cb := httptest.NewRecorder()
	o.Callback(cb, r)
	if cb.Code != http.StatusBadRequest || !strings.Contains(cb.Body.String(), "expired") {
		t.Fatalf("GitHub state replayed at the OIDC callback = %d %s", cb.Code, cb.Body)
	}
	if got := Providers(providerCfg("https://sso.example.test"), s); len(got) != 3 || got[0].Name != "microsoft" || got[1].Name != "github" || got[2].Label != "SSO" {
		t.Fatalf("Providers = %d", len(got))
	}
	if got := Providers(config.Config{}, s); len(got) != 0 {
		t.Fatalf("unconfigured Providers = %d", len(got))
	}
}

func TestProviderMobileCode(t *testing.T) {
	s, _, _ := newTestStore(t)
	if err := s.AddAllowed(context.Background(), "tinh@example.com"); err != nil {
		t.Fatal(err)
	}
	idp := newFakeIdP(t, "")
	f := newGitHub(providerCfg(""), s, idp.srv.URL, idp.srv.URL)
	verifier := "0123456789012345678901234567890123456789abc"
	start := httptest.NewRecorder()
	f.MobileStart(start, httptest.NewRequest(http.MethodGet, "/auth/mobile/start?provider=github&code_challenge="+challengeOf(verifier), nil))
	loc, _ := url.Parse(start.Header().Get("Location"))
	idp.challenge = loc.Query().Get("code_challenge")
	idp.emails = []githubEmail{{"tinh@example.com", true, true}}
	r := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=good-code&state="+loc.Query().Get("state"), nil)
	for _, c := range start.Result().Cookies() {
		r.AddCookie(c)
	}
	cb := httptest.NewRecorder()
	f.Callback(cb, r)
	if cb.Code != http.StatusOK || !strings.Contains(cb.Body.String(), "tinh@example.com") {
		t.Fatalf("mobile callback = %d %q", cb.Code, cb.Header().Get("Location"))
	}
	if loc.Query().Get("prompt") != "select_account" {
		t.Errorf("github mobile start prompt = %q", loc.Query().Get("prompt"))
	}
	body := cb.Body.String()
	tok := body[strings.Index(body, `name="t" value="`)+len(`name="t" value="`):]
	tok = tok[:strings.Index(tok, `"`)]
	cr := httptest.NewRequest(http.MethodPost, "/auth/mobile/confirm", strings.NewReader("t="+tok))
	cr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cb.Result().Cookies() {
		cr.AddCookie(c)
	}
	cw := httptest.NewRecorder()
	MobileConfirm(s)(cw, cr)
	to, _ := url.Parse(cw.Header().Get("Location"))
	if cw.Code != http.StatusFound || to.Scheme != "artifold" {
		t.Fatalf("mobile confirm = %d %q", cw.Code, cw.Header().Get("Location"))
	}
	if _, u, err := s.ExchangeMobileCode(context.Background(), to.Query().Get("code"), verifier); err != nil || u.Email != "tinh@example.com" {
		t.Fatalf("exchange = %+v, %v", u, err)
	}
}

func TestOIDCMobileStartAsksToLogIn(t *testing.T) {
	s, _, _ := newTestStore(t)
	idp := newFakeIdP(t, "")
	idp.issuer = idp.srv.URL
	f := newOIDC(providerCfg(idp.srv.URL), s)
	w := httptest.NewRecorder()
	f.MobileStart(w, httptest.NewRequest(http.MethodGet, "/auth/mobile/start?provider=oidc&code_challenge="+challengeOf("0123456789012345678901234567890123456789abc"), nil))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Query().Get("prompt") != "login" {
		t.Fatalf("mobile start = %d %q", w.Code, w.Header().Get("Location"))
	}
	w = httptest.NewRecorder()
	f.Start(w, httptest.NewRequest(http.MethodGet, "/auth/oidc", nil))
	if loc, _ := url.Parse(w.Header().Get("Location")); loc.Query().Get("prompt") != "" {
		t.Errorf("web start prompt = %q", loc.Query().Get("prompt"))
	}
}

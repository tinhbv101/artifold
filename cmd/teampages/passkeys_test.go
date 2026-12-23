package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/auth/passkeytest"
	"teampages/internal/db"
)

type noNetwork struct{ calls atomic.Int32 }

func (n *noNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.calls.Add(1)
	return nil, errors.New("no network: " + r.URL.Host)
}

func TestPasskeySignInWorksWhileEveryProviderIsDown(t *testing.T) {
	down := &noNetwork{}
	before := http.DefaultTransport
	http.DefaultTransport = down
	t.Cleanup(func() { http.DefaultTransport = before })

	_, cfg := newTestApp(t)
	cfg.MSClientID, cfg.MSClientSecret, cfg.MSTenant = "ms", "secret", "common"
	cfg.GitHubClientID, cfg.GitHubClientSecret = "gh", "secret"
	cfg.OIDCIssuer, cfg.OIDCClientID, cfg.OIDCClientSecret, cfg.OIDCName = "https://sso.example.test", "sso", "secret", "SSO"
	d, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a, err := newApp(cfg, d, nil)
	if err != nil {
		t.Fatal(err)
	}

	cookies := map[string]string{}
	send := func(method, path string, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Host = appHost
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		for k, val := range cookies {
			r.AddCookie(&http.Cookie{Name: k, Value: val})
		}
		w := httptest.NewRecorder()
		a.handler.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			cookies[c.Name] = c.Value
		}
		return w
	}
	member := signIn(t, a.handler, a.store, cfg.SigningKey, "ann@example.com")
	csrf := auth.CSRFToken(cfg.SigningKey, member.sess)
	cookies[auth.SessionCookie] = member.sess
	key := passkeytest.New(t, cfg.AppOrigin)
	key.Synced = true
	options := send(http.MethodPost, "/settings/passkeys/begin", url.Values{"csrf": {csrf}})
	if w := send(http.MethodPost, "/settings/passkeys", passkeytest.Form(key.Create(options.Body.Bytes()), "csrf", csrf, "name", "Laptop")); w.Code != http.StatusSeeOther {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	if body := member.do(http.MethodGet, "/activity", nil, "").Body.String(); !strings.Contains(body, "Passkey “Laptop”") || !strings.Contains(body, `href="/settings/passkeys"`) {
		t.Errorf("the owner was not told: %s", body)
	}

	list, err := a.store.PasskeysByEmail(t.Context())
	if err != nil || len(list["ann@example.com"]) != 1 {
		t.Fatalf("passkeys = %+v %v", list, err)
	}
	spare := passkeytest.New(t, cfg.AppOrigin)
	options = send(http.MethodPost, "/settings/passkeys/begin", url.Values{"csrf": {csrf}})
	send(http.MethodPost, "/settings/passkeys", passkeytest.Form(spare.Create(options.Body.Bytes()), "csrf", csrf, "name", "Spare"))
	if list, err = a.store.PasskeysByEmail(t.Context()); err != nil || len(list["ann@example.com"]) != 2 {
		t.Fatalf("passkeys = %+v %v", list, err)
	}
	send(http.MethodPost, fmt.Sprintf("/settings/passkeys/%d/delete", list["ann@example.com"][0].ID), url.Values{"csrf": {csrf}})
	if body := member.do(http.MethodGet, "/activity", nil, "").Body.String(); !strings.Contains(body, "Passkey “Spare” vừa bị gỡ") {
		t.Errorf("the owner was not told about the removal: %s", body)
	}

	clear(cookies)
	if w := send(http.MethodGet, "/login", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "data-passkey-login") || !strings.Contains(w.Body.String(), "/auth/oidc") {
		t.Fatalf("login page = %d %s", w.Code, w.Body)
	}
	options = send(http.MethodPost, "/auth/passkey/begin", nil)
	if w := send(http.MethodPost, "/auth/passkey/finish", passkeytest.Form(key.Get(options.Body.Bytes()))); w.Code != http.StatusFound || cookies[auth.SessionCookie] == "" {
		t.Fatalf("sign in = %d %s", w.Code, w.Body)
	}
	if n := down.calls.Load(); n != 0 {
		t.Errorf("%d outgoing requests", n)
	}
	if w := send(http.MethodGet, "/auth/oidc", nil); w.Code != http.StatusBadGateway || down.calls.Load() == 0 {
		t.Errorf("the outage is not real: %d, %d requests", w.Code, down.calls.Load())
	}
}

func TestAnIPOriginTurnsPasskeysOffButStarts(t *testing.T) {
	_, cfg := newTestApp(t)
	cfg.AppOrigin, cfg.ContentOrigin = "http://127.0.0.1:8080", "http://localhost:8080"
	d, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a, err := newApp(cfg, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/login", nil)
	r.Host = "127.0.0.1:8080"
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "passkey") {
		t.Errorf("login = %d %s", w.Code, w.Body)
	}
}

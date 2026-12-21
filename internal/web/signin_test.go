package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"teampages/internal/auth"
)

func TestLoginProviders(t *testing.T) {
	e := newTestEnv(t)
	get := func(srv http.Handler, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "localhost:8080"
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w
	}
	if body := get(e.srv, "/login").Body.String(); strings.Contains(body, "/auth/github") || strings.Contains(body, "/auth/microsoft") {
		t.Fatalf("unconfigured providers shown: %s", body)
	}
	cfg := testCfg
	cfg.GitHubClientID, cfg.GitHubClientSecret = "gh", "s"
	cfg.MSClientID, cfg.MSClientSecret, cfg.MSTenant = "ms", "s", "common"
	g, err := auth.NewGoogle(cfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Deps{Cfg: cfg, Auth: e.store, Google: g, Logins: auth.Providers(cfg, e.store), Pages: e.ps,
		Content: http.NotFoundHandler(), Data: nil, Hub: e.hub, LiveLabels: map[string]string{}, Export: nil, Notify: e.notes})
	body := get(srv, "/login?next=/a/x").Body.String()
	for _, want := range []string{`href="/auth/github?next=%2fa%2fx"`, "Đăng nhập bằng GitHub", `href="/auth/microsoft?next=%2fa%2fx"`, "Đăng nhập bằng Microsoft", `href="/auth/google?next=%2fa%2fx"`} {
		if !strings.Contains(body, want) {
			t.Errorf("login page misses %q", want)
		}
	}
	w := get(srv, "/auth/github?next=/a/x")
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "https://github.com/login/oauth/authorize?") {
		t.Fatalf("github start = %d %q", w.Code, w.Header().Get("Location"))
	}
	ch := strings.Repeat("a", 43)
	w = get(srv, "/auth/mobile/start?provider=github&code_challenge="+ch)
	if w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), "https://github.com/login/oauth/authorize?") {
		t.Fatalf("github mobile start = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w = get(srv, "/auth/mobile/start?provider=nope&code_challenge="+ch); w.Code != http.StatusNotFound {
		t.Fatalf("unknown mobile provider = %d", w.Code)
	}
	if w = get(srv, "/auth/github/callback?state=x&code=y"); w.Code != http.StatusBadRequest {
		t.Fatalf("github callback without cookie = %d", w.Code)
	}
}

func TestMobileConfirmRouteNeedsThePendingCookie(t *testing.T) {
	e := newTestEnv(t)
	r := httptest.NewRequest(http.MethodPost, "/auth/mobile/confirm", strings.NewReader("t=x"))
	r.Host = "localhost:8080"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("confirm without a pending sign-in = %d", w.Code)
	}
}

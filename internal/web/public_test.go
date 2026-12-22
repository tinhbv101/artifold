package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/pages"
)

// anon sends a request with no session cookie, as a visitor of a public link does.
func anon(srv http.Handler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = "localhost:8080"
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

var publicURL = regexp.MustCompile(`http://localhost:8080/p/([A-Za-z0-9_-]{43})`)

func TestPublicLink(t *testing.T) {
	e := newTestEnv(t)
	owner, editor, stranger := e.login(t, "owner@x.com"), e.login(t, "ed@x.com"), e.login(t, "s@x.com")
	p := owner.create("Public page")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	link := "/a/" + p.ID + "/public"

	if w := editor.form(link, url.Values{"on": {"1"}}); w.Code != http.StatusForbidden {
		t.Errorf("editor enable = %d", w.Code)
	}
	if w := stranger.form(link, url.Values{"on": {"1"}}); w.Code != http.StatusNotFound {
		t.Errorf("stranger enable = %d", w.Code)
	}
	if w := owner.do(http.MethodPost, link, strings.NewReader("on=1"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("enable without csrf = %d", w.Code)
	}
	w := owner.form(link, url.Values{"on": {"1"}})
	m := publicURL.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || m == nil {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	pub := "/p/" + m[1]
	// Editors must see that their uploads go public.
	if body := editor.get("/a/" + p.ID).Body.String(); !strings.Contains(body, "Đang mở liên kết công khai") || !strings.Contains(body, "ai có liên kết sẽ thấy phiên bản mới ngay") {
		t.Error("editor view lacks the public warning")
	}

	w = anon(e.srv, pub)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Public page") {
		t.Fatalf("public view: %d %s", w.Code, body)
	}
	src := iframeSrc.FindStringSubmatch(body)
	if src == nil || tokenVersion(t, src[1]) != 1 {
		t.Fatalf("public iframe = %v", src)
	}
	for _, leak := range []string{"csrf", "/a/" + p.ID, "owner@x.com"} {
		if strings.Contains(body, leak) {
			t.Errorf("public page leaks %q", leak)
		}
	}
	for k, want := range map[string]string{"Referrer-Policy": "no-referrer", "Cache-Control": "no-store", "X-Robots-Tag": "noindex", "X-Frame-Options": "DENY"} {
		if got := w.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if w.Header().Get("Content-Security-Policy") != appCSP {
		t.Error("public page lacks the app CSP")
	}

	w = anon(e.srv, pub+"/frame-url")
	var got struct{ URL string }
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil || tokenVersion(t, got.URL) != 1 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("public frame-url: %v %q", err, got.URL)
	}

	// The owner's dialog shows the link; turning it off kills it.
	if !strings.Contains(owner.get("/a/"+p.ID+"/share").Body.String(), pub) {
		t.Error("share dialog does not show the public link")
	}
	if w := owner.form(link, url.Values{"on": {"0"}}); w.Code != http.StatusOK || publicURL.MatchString(w.Body.String()) {
		t.Fatalf("disable: %d", w.Code)
	}
	for _, path := range []string{pub, pub + "/frame-url", "/p/nope", "/p/"} {
		if w := anon(e.srv, path); w.Code != http.StatusNotFound {
			t.Errorf("%s after revoke = %d", path, w.Code)
		}
	}

	// A trashed page is not served even with a live link.
	m = publicURL.FindStringSubmatch(owner.form(link, url.Values{"on": {"1"}}).Body.String())
	if m == nil {
		t.Fatal("re-enable: no link")
	}
	if "/p/"+m[1] == pub {
		t.Error("re-enable reused the revoked token")
	}
	if w := owner.form("/a/"+p.ID+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	if w := anon(e.srv, "/p/"+m[1]); w.Code != http.StatusNotFound {
		t.Errorf("trashed public view = %d", w.Code)
	}
}

func TestPublicViewSignsPublicToken(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Public page")
	m := publicURL.FindStringSubmatch(owner.form("/a/"+p.ID+"/public", url.Values{"on": {"1"}}).Body.String())
	if m == nil {
		t.Fatal("enable: no link")
	}
	pub := "/p/" + m[1]

	body := anon(e.srv, pub).Body.String()
	if !strings.Contains(body, `allow="fullscreen *"`) {
		t.Error("public view iframe allow=fullscreen missing")
	}
	src := iframeSrc.FindStringSubmatch(body)
	if src == nil || !checkToken(t, html.UnescapeString(src[1]), p.ID, 1).Public {
		t.Error("public view iframe token is not public")
	}
	var got struct{ URL string }
	if err := json.NewDecoder(anon(e.srv, pub+"/frame-url").Body).Decode(&got); err != nil || !checkToken(t, got.URL, p.ID, 1).Public {
		t.Errorf("public frame-url token is not public: %v", err)
	}
	got.URL = ""
	if err := json.NewDecoder(owner.get("/a/" + p.ID + "/frame-url").Body).Decode(&got); err != nil || checkToken(t, got.URL, p.ID, 1).Public {
		t.Errorf("member frame-url token is public: %v", err)
	}
}

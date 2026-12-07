package auth

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

const testOrigin = "https://app.test"

func TestRequireUser(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, testAdmin, "Admin", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	var seen User
	var seenTok string
	h := RequireUser(s)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = UserFrom(r.Context())
		seenTok, _ = SessionTokenFrom(r.Context())
	}))

	tests := []struct {
		name, method, cookie string
		wantCode             int
		wantLoc              string
	}{
		{"get no cookie", http.MethodGet, "", http.StatusFound, "/login"},
		{"post no cookie", http.MethodPost, "", http.StatusUnauthorized, ""},
		{"get bad cookie", http.MethodGet, "nope", http.StatusFound, "/login"},
		{"get valid", http.MethodGet, tok, http.StatusOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			seen, seenTok = User{}, ""
			r := httptest.NewRequest(tt.method, "/", nil)
			if tt.cookie != "" {
				r.AddCookie(&http.Cookie{Name: SessionCookie, Value: tt.cookie})
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.wantCode || w.Header().Get("Location") != tt.wantLoc {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Header().Get("Location"), tt.wantCode, tt.wantLoc)
			}
			if tt.wantCode == http.StatusOK && (seen.ID != u.ID || seenTok != tok) {
				t.Fatalf("next saw user %+v token %q", seen, seenTok)
			}
		})
	}
}

func TestCheckWrite(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	good := CSRFToken(key, "sess")
	h := CheckWrite(key, testOrigin)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	tests := []struct {
		name, method, site, origin, header, form string
		want                                     int
	}{
		{"cross-site", http.MethodPost, "cross-site", "", good, "", http.StatusForbidden},
		{"same-site from content host", http.MethodPost, "same-site", "", good, "", http.StatusForbidden},
		{"missing token", http.MethodPost, "same-origin", "", "", "", http.StatusForbidden},
		{"wrong token", http.MethodPost, "same-origin", "", "bad", "", http.StatusForbidden},
		{"same-origin header token", http.MethodPost, "same-origin", "", good, "", http.StatusOK},
		{"same-origin form token", http.MethodPost, "same-origin", "", "", good, http.StatusOK},
		{"no fetch metadata, app origin", http.MethodDelete, "", testOrigin, good, "", http.StatusOK},
		{"no fetch metadata, other origin", http.MethodPost, "", "https://evil.test", good, "", http.StatusForbidden},
		{"no fetch metadata, no origin", http.MethodPost, "", "", good, "", http.StatusForbidden},
		{"get always passes", http.MethodGet, "cross-site", "", "", "", http.StatusOK},
		{"head always passes", http.MethodHead, "cross-site", "", "", "", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body *strings.Reader
			if tt.form != "" {
				body = strings.NewReader(url.Values{"csrf": {tt.form}}.Encode())
			} else {
				body = strings.NewReader("")
			}
			r := httptest.NewRequest(tt.method, "/x", body)
			if tt.form != "" {
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			if tt.origin != "" {
				r.Header.Set("Origin", tt.origin)
			}
			if tt.header != "" {
				r.Header.Set("X-CSRF-Token", tt.header)
			}
			r = r.WithContext(context.WithValue(r.Context(), tokenKey{}, "sess"))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Fatalf("code = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestCheckWriteRejectsQueryToken(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	h := CheckWrite(key, testOrigin)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	r := httptest.NewRequest(http.MethodPost, "/x?csrf="+url.QueryEscape(CSRFToken(key, "sess")), nil)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r = r.WithContext(context.WithValue(r.Context(), tokenKey{}, "sess"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("code = %d, want 403", w.Code)
	}
}

func TestRequireUserStoreError(t *testing.T) {
	s, d, _ := newTestStore(t)
	d.Close()
	h := RequireUser(s)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: "secret-cookie-value"})
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d, want 500", w.Code)
	}
	if out := buf.String(); !strings.Contains(out, "session lookup") || strings.Contains(out, "secret-cookie-value") {
		t.Fatalf("log = %q", out)
	}
}

func TestRequireUser_NextAndBackground(t *testing.T) {
	s, _, _ := newTestStore(t)
	h := RequireUser(s)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	tests := []struct {
		name, method, target string
		headers              map[string]string
		wantCode             int
		wantLoc, wantHX      string
	}{
		{"share link keeps path", http.MethodGet, "/a/abc?x=1", nil, http.StatusFound, "/login?next=%2Fa%2Fabc%3Fx%3D1", ""},
		{"fetch gets 401", http.MethodGet, "/a/abc/frame-url", map[string]string{"X-Requested-With": "fetch"}, http.StatusUnauthorized, "", ""},
		{"htmx get gets 401 and current page", http.MethodGet, "/emails",
			map[string]string{"HX-Request": "true", "HX-Current-URL": "https://app.test/a/abc?tab=1"}, http.StatusUnauthorized, "", "/login?next=%2Fa%2Fabc%3Ftab%3D1"},
		{"htmx post from root", http.MethodPost, "/a/abc/rename",
			map[string]string{"HX-Request": "true", "HX-Current-URL": "https://app.test/"}, http.StatusUnauthorized, "", "/login"},
		{"htmx without current url", http.MethodGet, "/emails", map[string]string{"HX-Request": "true"}, http.StatusUnauthorized, "", "/login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, tt.target, nil)
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.wantCode || w.Header().Get("Location") != tt.wantLoc || w.Header().Get("HX-Redirect") != tt.wantHX {
				t.Fatalf("got %d Location %q HX-Redirect %q", w.Code, w.Header().Get("Location"), w.Header().Get("HX-Redirect"))
			}
		})
	}
}

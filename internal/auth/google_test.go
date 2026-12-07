package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"teampages/internal/config"
)

func TestHandleClaims(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		verified bool
		wantErr  bool
	}{
		{"whitelisted mixed case", " Tinh@Example.COM ", true, false},
		{"not whitelisted", "stranger@x.com", true, true},
		{"unverified", "tinh@example.com", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, d, _ := newTestStore(t)
			ctx := context.Background()
			if err := s.AddAllowed(ctx, "tinh@example.com"); err != nil {
				t.Fatal(err)
			}
			g, err := NewGoogle(config.Config{AppOrigin: "https://app.test", GoogleClientID: "id", GoogleClientSecret: "secret"}, s)
			if err != nil {
				t.Fatalf("NewGoogle: %v", err)
			}
			tok, err := g.handleClaims(ctx, tt.email, tt.verified, "Tinh", "https://pic")
			if tt.wantErr {
				if !errors.Is(err, ErrNotAllowed) {
					t.Fatalf("err = %v, want ErrNotAllowed", err)
				}
				var n int
				if err := d.QueryRow(`SELECT count(*) FROM users`).Scan(&n); err != nil || n != 0 {
					t.Fatalf("users = %d (%v), want 0", n, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("handleClaims: %v", err)
			}
			u, err := s.SessionUser(ctx, tok)
			if err != nil || u.Email != "tinh@example.com" {
				t.Fatalf("SessionUser = %+v, %v", u, err)
			}
		})
	}
}

func TestSafeNext(t *testing.T) {
	long := "/" + strings.Repeat("a", maxNextLen)
	tests := []struct{ in, want string }{
		{"/a/7f0c?x=1&y=a.b", "/a/7f0c?x=1&y=a.b"},
		{"/", "/"},
		{"", "/"},
		{"//evil.com", "/"},
		{"https://evil.com", "/"},
		{`/\evil.com`, "/"},
		{"evil.com", "/"},
		{"/a\nb", "/"},
		{"/a\x7fb", "/"},
		{long, "/"},
		{`/./\evil.com`, "/"},
		{`/a/../\evil.com`, "/"},
	}
	for _, tt := range tests {
		if got := SafeNext(tt.in); got != tt.want {
			t.Errorf("SafeNext(%q) = %q, want %q", tt.in, got, tt.want)
		}
		// http.Redirect cleans the path, so check the Location the browser would follow.
		rec := httptest.NewRecorder()
		http.Redirect(rec, httptest.NewRequest("GET", "/auth/callback", nil), SafeNext(tt.in), http.StatusFound)
		if loc := rec.Header().Get("Location"); strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, `/\`) {
			t.Errorf("SafeNext(%q) redirects off-host to %q", tt.in, loc)
		}
	}
}

func TestOAuthCookie(t *testing.T) {
	next := "/a/7f0c?tab=x.y&q=a;b c"
	v := packOAuth("st", "no", "ve", next)
	// Cookie values must survive net/http unchanged.
	c := &http.Cookie{Name: oauthCookie, Value: v}
	if c.String() != oauthCookie+"="+v {
		t.Fatalf("cookie value %q is not cookie-safe", v)
	}
	st, no, ve, got, ok := unpackOAuth(v)
	if !ok || st != "st" || no != "no" || ve != "ve" || got != next {
		t.Fatalf("unpack = %q %q %q %q %v", st, no, ve, got, ok)
	}
	for _, bad := range []string{"a.b.c", "a.b.c.d.e", "a.b.c.!!"} {
		if _, _, _, _, ok := unpackOAuth(bad); ok {
			t.Errorf("unpackOAuth(%q) ok", bad)
		}
	}
}

package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/config"
)

const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func challengeOf(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestValidChallengeAndVerifier(t *testing.T) {
	tests := []struct {
		name string
		s    string
		ch   bool
		ver  bool
	}{
		{"s256 challenge", challengeOf(testVerifier), true, true},
		{"rfc verifier", testVerifier, true, true},
		{"too short", strings.Repeat("a", 42), false, false},
		{"128 verifier", strings.Repeat("a", 128), false, true},
		{"129 verifier", strings.Repeat("a", 129), false, false},
		{"unreserved chars", strings.Repeat("a.~_-", 9), false, true},
		{"padding", strings.Repeat("a", 42) + "=", false, false},
		{"plus", strings.Repeat("a", 42) + "+", false, false},
		{"empty", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidChallenge(tt.s); got != tt.ch {
				t.Errorf("ValidChallenge = %v, want %v", got, tt.ch)
			}
			if got := validVerifier(tt.s); got != tt.ver {
				t.Errorf("validVerifier = %v, want %v", got, tt.ver)
			}
		})
	}
}

func TestExchangeMobileCode(t *testing.T) {
	const member = "m@example.com"
	tests := []struct {
		name    string
		setup   func(t *testing.T, s *Store, c *clock, code string)
		verify  string
		wantErr bool
	}{
		{"valid", nil, testVerifier, false},
		{"wrong verifier", nil, strings.Repeat("b", 43), true},
		{"malformed verifier", nil, "short", true},
		{"expired", func(t *testing.T, s *Store, c *clock, code string) { c.t = c.t.Add(61 * time.Second) }, testVerifier, true},
		{"just before expiry", func(t *testing.T, s *Store, c *clock, code string) { c.t = c.t.Add(59 * time.Second) }, testVerifier, false},
		{"removed from whitelist", func(t *testing.T, s *Store, c *clock, code string) {
			if err := s.RemoveAllowed(context.Background(), member); err != nil {
				t.Fatal(err)
			}
		}, testVerifier, true},
		{"already used", func(t *testing.T, s *Store, c *clock, code string) {
			if _, _, err := s.ExchangeMobileCode(context.Background(), code, testVerifier); err != nil {
				t.Fatal(err)
			}
		}, testVerifier, true},
		{"burned by a wrong verifier", func(t *testing.T, s *Store, c *clock, code string) {
			if _, _, err := s.ExchangeMobileCode(context.Background(), code, strings.Repeat("b", 43)); !errors.Is(err, ErrInvalidCode) {
				t.Fatalf("wrong verifier err = %v", err)
			}
		}, testVerifier, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, d, c := newTestStore(t)
			ctx := context.Background()
			if err := s.AddAllowed(ctx, member); err != nil {
				t.Fatal(err)
			}
			u, err := s.UpsertUser(ctx, member, "M", "")
			if err != nil {
				t.Fatal(err)
			}
			code, err := s.CreateMobileCode(ctx, u.ID, challengeOf(testVerifier))
			if err != nil {
				t.Fatal(err)
			}
			var stored int
			if err := d.QueryRow(`SELECT count(*) FROM mobile_codes WHERE code_hash = ?`, code).Scan(&stored); err != nil || stored != 0 {
				t.Fatalf("plaintext code stored: n=%d err=%v", stored, err)
			}
			if tt.setup != nil {
				tt.setup(t, s, c, code)
			}
			tok, got, err := s.ExchangeMobileCode(ctx, code, tt.verify)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidCode) || tok != "" {
					t.Fatalf("got %q, %v; want ErrInvalidCode", tok, err)
				}
				return
			}
			if err != nil || got.ID != u.ID || got.Email != member {
				t.Fatalf("Exchange = %+v, %v", got, err)
			}
			if su, err := s.SessionUser(ctx, tok); err != nil || su.ID != u.ID {
				t.Fatalf("SessionUser = %+v, %v", su, err)
			}
		})
	}
}

func TestPurgeExpiredMobileCodes(t *testing.T) {
	s, d, c := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, testAdmin, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMobileCode(ctx, u.ID, challengeOf(testVerifier)); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute)
	if _, err := s.PurgeExpiredSessions(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM mobile_codes`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("codes left = %d (%v)", n, err)
	}
}

func TestFinishLogin(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, testAdmin, "", "")
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewGoogle(config.Config{AppOrigin: testOrigin, GoogleClientID: "id", GoogleClientSecret: "secret", SessionTTL: time.Hour}, s)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("mobile", func(t *testing.T) {
		w := httptest.NewRecorder()
		g.finish(w, httptest.NewRequest(http.MethodGet, "/auth/callback", nil), u, mobileNext+challengeOf(testVerifier))
		page := w.Body.String()
		if w.Code != http.StatusOK || w.Header().Get("Location") != "" || !strings.Contains(page, "Đăng nhập ứng dụng Artifold") ||
			!strings.Contains(page, testAdmin) || !strings.Contains(page, `action="/auth/mobile/confirm"`) {
			t.Fatalf("interstitial = %d %q %s", w.Code, w.Header().Get("Location"), page)
		}
		if c := strings.Join(w.Header().Values("Set-Cookie"), "\n"); strings.Contains(c, SessionCookie+"=") || !strings.Contains(c, mobilePendingCookie) || !strings.Contains(c, "SameSite=Strict") {
			t.Fatalf("cookies = %q", c)
		}
		tok := page[strings.Index(page, `name="t" value="`)+len(`name="t" value="`):]
		tok = tok[:strings.Index(tok, `"`)]
		confirm := func(withCookie bool, form string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodPost, "/auth/mobile/confirm", strings.NewReader(form))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if withCookie {
				for _, c := range w.Result().Cookies() {
					r.AddCookie(c)
				}
			}
			rec := httptest.NewRecorder()
			MobileConfirm(s)(rec, r)
			return rec
		}
		if rec := confirm(false, "t="+tok); rec.Code != http.StatusForbidden {
			t.Fatalf("confirm without the cookie = %d", rec.Code)
		}
		if rec := confirm(true, "t=wrong"); rec.Code != http.StatusForbidden {
			t.Fatalf("confirm with a wrong token = %d", rec.Code)
		}
		rec := confirm(true, "t="+tok)
		loc, err := url.Parse(rec.Header().Get("Location"))
		if rec.Code != http.StatusFound || err != nil || loc.Scheme != "artifold" || loc.Host != "auth" || loc.Path != "" {
			t.Fatalf("confirm = %d %q", rec.Code, rec.Header().Get("Location"))
		}
		if _, got, err := s.ExchangeMobileCode(ctx, loc.Query().Get("code"), testVerifier); err != nil || got.ID != u.ID {
			t.Fatalf("exchange = %+v, %v", got, err)
		}
		if rec := confirm(true, "t="+tok); rec.Code != http.StatusForbidden {
			t.Fatalf("second confirm = %d", rec.Code)
		}
	})
	t.Run("web", func(t *testing.T) {
		w := httptest.NewRecorder()
		g.finish(w, httptest.NewRequest(http.MethodGet, "/auth/callback", nil), u, "/a/x")
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/a/x" || !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), "\n"), SessionCookie+"=") {
			t.Fatalf("got %d %q %q", w.Code, w.Header().Get("Location"), w.Header().Get("Set-Cookie"))
		}
	})
}

// Only bad challenges are tested: a valid one would start OIDC discovery over the network.
func TestMobileStartRejectsBadChallenge(t *testing.T) {
	s, _, _ := newTestStore(t)
	g, err := NewGoogle(config.Config{AppOrigin: testOrigin, GoogleClientID: "id", GoogleClientSecret: "secret"}, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", "?code_challenge=short", "?code_challenge=" + url.QueryEscape(strings.Repeat("a", 42)+"/")} {
		w := httptest.NewRecorder()
		g.MobileStart(w, httptest.NewRequest(http.MethodGet, "/auth/mobile/start"+q, nil))
		if w.Code != http.StatusBadRequest || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("%q: got %d, cookie %q", q, w.Code, w.Header().Get("Set-Cookie"))
		}
	}
}

func TestSuggestEmails(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	for _, e := range []string{"bob@x.com", "amy@x.com", "admin@example.com"} {
		if err := s.AddAllowed(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		q     string
		limit int
		want  string
	}{
		{"", 10, "admin@example.com,amy@x.com,bob@x.com"},
		{"X.COM", 10, "amy@x.com,bob@x.com"},
		{"", 2, "admin@example.com,amy@x.com"},
		{"zzz", 10, ""},
	}
	for _, tt := range tests {
		got, err := s.SuggestEmails(ctx, tt.q, tt.limit)
		if err != nil || strings.Join(got, ",") != tt.want {
			t.Errorf("SuggestEmails(%q, %d) = %v, %v; want %s", tt.q, tt.limit, got, err, tt.want)
		}
	}
}

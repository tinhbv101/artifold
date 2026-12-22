package content

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSignedOutReadersCanAskForATheme(t *testing.T) {
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(string, int, string) string { return t.TempDir() }, nil, nil, nil, nil, func() time.Time { return now })
	tok := Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), Public: true})
	for theme, want := range map[string]string{"dark": "color-scheme:dark", "light": "color-scheme:light}", "sepia": "color-scheme:light dark"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/t/"+WithTheme(tok, theme)+"/_rt/doc@1.css", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: status %d, want %q", theme, w.Code, want)
		}
	}
	for _, u := range []string{"/t/" + tok + "/_rt/doc@1.css?theme=dark", "/t/" + WithTheme(tok, "light") + "/_rt/doc@1.css?theme=dark"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if !strings.Contains(w.Body.String(), "color-scheme:dark") {
			t.Errorf("%s is not dark", u)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/t/"+WithTheme(tok[1:], "dark")+"/_rt/doc@1.css", nil))
	if w.Code != 403 {
		t.Errorf("bad token with a theme = %d", w.Code)
	}
}

func TestAskedThemeWinsOverTheMembersChoice(t *testing.T) {
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(string, int, string) string { return t.TempDir() }, nil, nil, nil, nil, func() time.Time { return now },
		WithUserTheme(func(context.Context, int64) (string, error) { return "dark", nil }))
	tok := Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), UserID: 1})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/t/"+WithTheme(tok, "light")+"/_rt/docs@1.css", nil))
	if b := w.Body.String(); w.Code != 200 || strings.Contains(b, "prefers-color-scheme") || !strings.Contains(b, "(max-width:0)") {
		t.Errorf("status %d, dark member did not get the light sheet asked for", w.Code)
	}
}

func TestRuntimeStylesFollowTheViewersTheme(t *testing.T) {
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	themes := map[int64]string{1: "dark", 2: "light", 3: "system"}
	h := NewHandler(key, func(string, int, string) string { return t.TempDir() }, nil, nil, nil, nil, func() time.Time { return now },
		WithUserTheme(func(_ context.Context, id int64) (string, error) { return themes[id], nil }))
	for _, tc := range []struct {
		name, scheme, query string
		tok                 Token
	}{
		{"dark member", "color-scheme:dark", "(min-width:0)", Token{UserID: 1}},
		{"light member", "color-scheme:light}", "(max-width:0)", Token{UserID: 2}},
		{"system member", "color-scheme:light dark", "(prefers-color-scheme:dark)", Token{UserID: 3}},
		{"public reader", "color-scheme:light dark", "(prefers-color-scheme:dark)", Token{Public: true}},
		{"render for a dark member", "color-scheme:light}", "(max-width:0)", Token{UserID: 1, Render: true, RenderFor: 1}},
	} {
		tc.tok.PageID, tc.tok.Version, tc.tok.Exp = testPageID, 1, now.Add(time.Minute)
		for _, css := range []string{"doc@1.css", "whiteboard@1.css", "sheet@1.css"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/t/"+Sign(key, tc.tok)+"/_rt/"+css, nil))
			b := w.Body.String()
			if w.Code != 200 || !strings.Contains(b, tc.scheme) || !strings.Contains(b, tc.query) {
				t.Errorf("%s %s: status %d, want %q and %q", tc.name, css, w.Code, tc.scheme, tc.query)
			}
		}
	}
}

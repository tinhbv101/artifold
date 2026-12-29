package content

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilesOfAnOpenPageOutliveTheirToken(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"index.html": "<h1>hi</h1>", "logo.png": "\x89PNG"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	allowed, linkOn, asked := true, true, 0
	h := NewHandler(key, func(_ string, _ int, p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }, nil, nil, nil,
		func(context.Context, string, int64) error {
			if !linkOn {
				return errors.New("off")
			}
			return nil
		}, func() time.Time { return now },
		WithLateFiles(func(_ context.Context, tok Token) bool {
			asked++
			return allowed && tok.Session == 3 && tok.UserID == 5
		}))
	get := func(tok Token, p string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/t/"+Sign(key, tok)+"/"+p, nil))
		return w.Code
	}
	at := func(ago time.Duration, tok Token) Token {
		tok.PageID, tok.Version, tok.Exp = testPageID, 1, now.Add(-ago)
		return tok
	}
	member, link := Token{UserID: 5, Session: 3}, Token{Public: true, LinkGen: 9}
	if code := get(at(-time.Minute, member), "logo.png"); code != 200 || asked != 0 {
		t.Errorf("a fresh token = %d, asked %d times", code, asked)
	}
	for name, c := range map[string]struct {
		tok  Token
		want int
	}{
		"member":           {at(time.Hour, member), 200},
		"view token":       {at(time.Hour, Token{UserID: 5, Session: 3, View: true}), 200},
		"public link":      {at(time.Hour, link), 200},
		"too old":          {at(LateFiles+time.Second, member), 403},
		"too old link":     {at(LateFiles+time.Second, link), 403},
		"other session":    {at(time.Hour, Token{UserID: 5, Session: 4}), 403},
		"no session":       {at(time.Hour, Token{UserID: 5}), 403},
		"nobody":           {at(time.Hour, Token{}), 403},
		"link without gen": {at(time.Hour, Token{Public: true}), 403},
		"render":           {at(time.Hour, Token{Render: true, RenderFor: 5}), 403},
		"snapshot":         {at(time.Hour, Token{UserID: 5, Session: 3, Snapshot: 2}), 403},
	} {
		if code := get(c.tok, "logo.png"); code != c.want {
			t.Errorf("%s = %d, want %d", name, code, c.want)
		}
	}
	for name, tok := range map[string]Token{"member": at(time.Hour, member), "public link": at(time.Hour, link)} {
		if code := get(tok, "_data/sales"); code != 403 {
			t.Errorf("late live data for a %s = %d", name, code)
		}
		r, w := httptest.NewRequest("GET", "/t/"+Sign(key, tok)+"/index.html", nil), httptest.NewRecorder()
		r.Header.Set("Sec-Fetch-Dest", "document")
		if h.ServeHTTP(w, r); w.Code != 403 {
			t.Errorf("a late address opened on its own by a %s = %d", name, w.Code)
		}
	}
	allowed, linkOn = false, false
	for name, tok := range map[string]Token{"member without access": at(time.Hour, member), "link turned off": at(time.Hour, link)} {
		if code := get(tok, "logo.png"); code != 403 {
			t.Errorf("%s = %d", name, code)
		}
	}
}

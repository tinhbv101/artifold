package content

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPagesOfPeopleGetTheLinkScript(t *testing.T) {
	dir := t.TempDir()
	const page = "<!doctype html><p>chào</p>"
	for name, body := range map[string]string{"index.html": page, "sub/b.html": page, "wide.html": "\xff\xfe<\x00p\x00", "a.txt": page} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(_ string, _ int, p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }, nil, nil, nil, nil, func() time.Time { return now })
	get := func(method string, tok Token, p, span string) *httptest.ResponseRecorder {
		tok.PageID, tok.Version, tok.Exp = testPageID, 1, now.Add(time.Minute)
		r, w := httptest.NewRequest(method, "/t/"+Sign(key, tok)+"/"+p, nil), httptest.NewRecorder()
		if span != "" {
			r.Header.Set("Range", span)
		}
		h.ServeHTTP(w, r)
		return w
	}
	member := Token{UserID: 5}
	for _, p := range []string{"index.html", "sub/b.html"} {
		got := get("GET", member, p, "")
		body := got.Body.String()
		if !strings.HasPrefix(body, page) || body != page+linkScript || got.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
			t.Errorf("%s = %q %s", p, body, got.Header().Get("Content-Length"))
		}
	}
	if got := get("HEAD", member, "index.html", ""); got.Header().Get("Content-Length") != strconv.Itoa(len(page+linkScript)) {
		t.Errorf("HEAD length = %s", got.Header().Get("Content-Length"))
	}
	if got := get("GET", member, "index.html", "bytes=0-8"); got.Code != 206 || got.Body.String() != page[:9] {
		t.Errorf("range = %d %q", got.Code, got.Body)
	}
	all := page + linkScript
	for span, want := range map[string]string{
		"bytes=" + strconv.Itoa(len(page)-3) + "-" + strconv.Itoa(len(page)+4): all[len(page)-3 : len(page)+5],
		"bytes=" + strconv.Itoa(len(page)+2) + "-":                             all[len(page)+2:],
		"bytes=-4": all[len(all)-4:],
	} {
		if got := get("GET", member, "index.html", span); got.Code != 206 || got.Body.String() != want {
			t.Errorf("%s = %d %q, want %q", span, got.Code, got.Body, want)
		}
	}
	for name, got := range map[string]string{
		"text":      get("GET", member, "a.txt", "").Body.String(),
		"utf-16":    get("GET", member, "wide.html", "").Body.String(),
		"own shell": get("GET", Token{UserID: 5, Shell: true}, "index.html", "").Body.String(),
		"render":    get("GET", Token{Render: true, RenderFor: 5}, "index.html", "").Body.String(),
	} {
		if strings.Contains(got, linkScript) || got == "" {
			t.Errorf("%s = %q", name, got)
		}
	}
}

func TestAnEnglishReaderOfAPageWithARuntimeGetsBothScripts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<html><head></head><script src="_rt/live@1.js"></script></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	key, now := []byte("k"), time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(_ string, _ int, p string) string { return filepath.Join(dir, p) }, nil, nil, nil, nil, func() time.Time { return now })
	r, w := httptest.NewRequest("GET", "/t/"+Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), Public: true})+"/index.html", nil), httptest.NewRecorder()
	r.Header.Set("Accept-Language", "en")
	h.ServeHTTP(w, r)
	if body := w.Body.String(); !strings.Contains(body, string(catalogTag)) || !strings.HasSuffix(body, linkScript) {
		t.Errorf("page = %q", body)
	}
}

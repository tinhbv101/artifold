package content

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const runtimeShell = "<!DOCTYPE html>\n<html lang=\"vi\">\n<head>\n<meta charset=\"utf-8\">\n<script src=\"_rt/live@1.js\" defer></script>\n</head>\n<body></body>\n</html>\n"

func langEnv(t *testing.T, index string) (func(tok Token, acceptLang string) string, func(Token) Token) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	userLang := func(_ context.Context, id int64) (string, error) {
		if id == 7 {
			return "en", nil
		}
		return "vi", nil
	}
	h := NewHandler(key, func(string, int, string) string { return dir }, nil, nil, nil, nil, func() time.Time { return now }, WithUserLang(userLang))
	get := func(tok Token, acceptLang string) string {
		r := httptest.NewRequest("GET", "/t/"+Sign(key, tok)+"/", nil)
		if acceptLang != "" {
			r.Header.Set("Accept-Language", acceptLang)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		return w.Body.String()
	}
	fill := func(tok Token) Token {
		tok.PageID, tok.Version, tok.Exp = testPageID, 1, now.Add(time.Minute)
		return tok
	}
	return get, fill
}

const enScript = `<script src="_rt/i18n.en@1.js"></script>`

func TestRuntimeShellGetsTheViewersCatalog(t *testing.T) {
	get, fill := langEnv(t, runtimeShell)
	if b := get(fill(Token{UserID: 7}), "vi"); !strings.Contains(b, "<head>\n"+enScript) {
		t.Fatalf("english member did not get the catalog script:\n%s", b)
	}
	if b := get(fill(Token{UserID: 8}), "en"); strings.Contains(b, enScript) || strings.TrimSuffix(b, linkScript) != runtimeShell {
		t.Fatalf("vietnamese member's shell changed:\n%s", b)
	}
	if b := get(fill(Token{Public: true}), "en-US,en;q=0.9"); !strings.Contains(b, enScript) {
		t.Fatal("public english reader did not get the catalog script")
	}
	if b := get(fill(Token{Public: true}), ""); strings.Contains(b, enScript) {
		t.Fatal("public reader without Accept-Language got english")
	}
}

func TestUploadedHTMLIsKeptWholeBeforeTheLinkScript(t *testing.T) {
	page := "<html><head></head><body>hi</body></html>"
	get, fill := langEnv(t, page)
	if b := get(fill(Token{UserID: 7}), "en"); b != page+linkScript {
		t.Fatalf("plain page changed: %s", b)
	}
}

func TestCatalogRuntimeIsServed(t *testing.T) {
	h, tok := runtimeEnv(t)
	rec := serve(h, "GET", "/t/"+tok(false)+"/_rt/i18n.en@1.js")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "globalThis.TP_I18N") {
		t.Fatalf("status %d body %.80s", rec.Code, rec.Body)
	}
}

package content

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runtimeEnv(t *testing.T) (http.Handler, func(bool) string) {
	dir := t.TempDir()
	// A page file at _rt/docs@1.css must never shadow the embedded runtime.
	if err := os.MkdirAll(filepath.Join(dir, "_rt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "_rt", "docs@1.css"), []byte("page"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(string, int, string) string { return dir }, nil, nil, nil, nil, func() time.Time { return now })
	tok := func(public bool) string {
		return Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), Public: public})
	}
	return h, tok
}

func TestRuntimeServedForMemberAndPublic(t *testing.T) {
	h, tok := runtimeEnv(t)
	for _, public := range []bool{false, true} {
		rec := serve(h, "GET", "/t/"+tok(public)+"/_rt/docs@1.css")
		if rec.Code != 200 {
			t.Fatalf("public=%v: status %d", public, rec.Code)
		}
		if rec.Body.String() == "page" {
			t.Errorf("public=%v: page file shadowed the runtime", public)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
			t.Errorf("public=%v: Content-Type %q", public, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("public=%v: Cache-Control %q", public, cc)
		}
	}
}

func TestRuntimeUnknownNames(t *testing.T) {
	h, tok := runtimeEnv(t)
	for _, p := range []string{"_rt/", "_rt/.", "_rt/nope.js", "_rt/../index.html", "_rt/sub/x.js", "_rt/DOCS@1.css"} {
		if rec := serve(h, "GET", "/t/"+tok(false)+"/"+p); rec.Code != 404 {
			t.Errorf("%s: status %d, body %q", p, rec.Code, rec.Body)
		}
	}
}

func TestRuntimeBadToken(t *testing.T) {
	h, _ := runtimeEnv(t)
	rec := serve(h, "GET", "/t/garbage/_rt/docs@1.css")
	if rec.Code != 403 {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestRuntimeD3ContentType(t *testing.T) {
	h, tok := runtimeEnv(t)
	rec := serve(h, "GET", "/t/"+tok(false)+"/_rt/d3@7.js")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
}

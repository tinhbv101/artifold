package content

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	testPageID = "7f0c3c1e-2b1a-4d5e-9f00-112233445566"
	// No frame-ancestors: a sandboxed page has an opaque origin, which no source matches, so nested iframes would break.
	wantCSP = "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads"
)

func TestHandler(t *testing.T) {
	dir := t.TempDir()
	write := func(p, body string) {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pages/"+testPageID+"/1/index.html", "<h1>hi</h1>")
	write("pages/"+testPageID+"/1/ảnh 1.png", "\x89PNG")
	write("pages/"+testPageID+"/1/sub/x.txt", "x")
	write("secret.txt", "secret") // outside the version dir
	fileOnDisk := func(id string, v int, p string) string {
		return filepath.Join(dir, "pages", id, "1", filepath.FromSlash(p))
	}
	if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "pages", testPageID, "1", "link.txt")); err != nil {
		t.Fatal(err)
	}

	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	h := NewHandler(key, fileOnDisk, nil, func() time.Time { return now })
	valid := Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(15 * time.Minute)})
	expired := Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(-time.Second)})

	cases := []struct {
		name, method, target string
		status               int
		ctype                string
	}{
		{"index", "GET", "/t/" + valid + "/index.html", 200, "text/html; charset=utf-8"},
		{"empty path is index", "GET", "/t/" + valid + "/", 200, "text/html; charset=utf-8"},
		{"unicode and space", "GET", "/t/" + valid + "/%E1%BA%A3nh%201.png", 200, "image/png"},
		{"head", "HEAD", "/t/" + valid + "/index.html", 200, "text/html; charset=utf-8"},
		{"missing file", "GET", "/t/" + valid + "/nope.html", 404, ""},
		{"symlink out of version dir", "GET", "/t/" + valid + "/link.txt", 404, ""},
		{"directory", "GET", "/t/" + valid + "/sub", 404, ""},
		{"encoded traversal", "GET", "/t/" + valid + "/..%2F..%2F..%2Fsecret.txt", 404, ""},
		{"etc passwd", "GET", "/t/" + valid + "/..%2F..%2Fetc%2Fpasswd", 404, ""},
		{"raw traversal", "GET", "/t/" + valid + "/../../../secret.txt", 404, ""},
		{"no path slash", "GET", "/t/" + valid, 404, ""},
		{"other prefix", "GET", "/x", 404, ""},
		{"expired token", "GET", "/t/" + expired + "/index.html", 403, ""},
		{"bad token", "GET", "/t/garbage/index.html", 403, ""},
		{"post", "POST", "/t/" + valid + "/index.html", 405, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.target, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d; body %q; Location %q", rec.Code, c.status, rec.Body.String(), rec.Header().Get("Location"))
			}
			hd := rec.Header()
			if got := hd.Get("Content-Security-Policy"); got != wantCSP {
				t.Errorf("CSP %q", got)
			}
			if got := hd.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options %q", got)
			}
			if got := hd.Get("Referrer-Policy"); got != "no-referrer" {
				t.Errorf("Referrer-Policy %q", got)
			}
			// Sandboxed pages send Origin: null on module scripts, fonts and fetch.
			if got := hd.Get("Access-Control-Allow-Origin"); got != "*" {
				t.Errorf("Access-Control-Allow-Origin %q", got)
			}
			if _, ok := hd["Access-Control-Allow-Credentials"]; ok {
				t.Error("Access-Control-Allow-Credentials present")
			}
			wantCache := ""
			if c.status == 200 {
				wantCache = "private, max-age=900"
			}
			if got := hd.Get("Cache-Control"); got != wantCache {
				t.Errorf("Cache-Control %q, want %q", got, wantCache)
			}
			if _, ok := hd["Set-Cookie"]; ok {
				t.Error("Set-Cookie present")
			}
			if c.ctype != "" && hd.Get("Content-Type") != c.ctype {
				t.Errorf("Content-Type %q, want %q", hd.Get("Content-Type"), c.ctype)
			}
			if c.status != 200 && rec.Body.String() == "secret" {
				t.Error("leaked file outside version dir")
			}
		})
	}
}

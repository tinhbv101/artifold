package content

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestThumbRoute(t *testing.T) {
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
	const otherID = "8f0c3c1e-2b1a-4d5e-9f00-112233445566"
	const liveID = "9f0c3c1e-2b1a-4d5e-9f00-112233445566"
	write("files/"+testPageID+"/2/_thumb.jpg", "page file")
	write("thumbs/"+testPageID+"/2.jpg", "thumb p2")
	fileOnDisk := func(id string, v int, p string) string {
		return filepath.Join(dir, "files", id, strconv.Itoa(v), filepath.FromSlash(p))
	}
	write("thumbs/"+liveID+"/live.jpg", "live thumb")
	thumbPath := func(id string, v int) (string, bool) {
		switch id {
		case "bad":
			return "", false
		case liveID:
			return filepath.Join(dir, "thumbs", id, "live.jpg"), true
		}
		return filepath.Join(dir, "thumbs", id, strconv.Itoa(v)+".jpg"), false
	}
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	h := NewHandler(key, fileOnDisk, thumbPath, nil, nil, nil, func() time.Time { return now })
	tok := func(id string, v int, public bool) string {
		return Sign(key, Token{PageID: id, Version: v, Exp: now.Add(time.Minute), Public: public})
	}

	for _, public := range []bool{false, true} {
		rec := serve(h, "GET", "/t/"+tok(testPageID, 2, public)+"/_thumb.jpg")
		if rec.Code != 200 || rec.Body.String() != "thumb p2" {
			t.Fatalf("public=%v: %d %q", public, rec.Code, rec.Body.String())
		}
		hd := rec.Header()
		if hd.Get("Content-Type") != "image/jpeg" {
			t.Errorf("Content-Type %q", hd.Get("Content-Type"))
		}
		if hd.Get("Cache-Control") != map[bool]string{false: "private, max-age=86400", true: "private, no-cache"}[public] {
			t.Errorf("Cache-Control %q", hd.Get("Cache-Control"))
		}
		if hd.Get("Content-Security-Policy") != wantCSP || hd.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("security headers missing: %v", hd)
		}
	}
	// A live thumbnail is replaced in place, so clients must revalidate it.
	rec := serve(h, "GET", "/t/"+tok(liveID, 3, false)+"/_thumb.jpg")
	if rec.Code != 200 || rec.Body.String() != "live thumb" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("live: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	for name, target := range map[string]string{
		"no thumbnail for version": "/t/" + tok(testPageID, 1, false) + "/_thumb.jpg",
		"other page's token":       "/t/" + tok(otherID, 2, false) + "/_thumb.jpg",
		"invalid path":             "/t/" + tok("bad", 2, false) + "/_thumb.jpg",
	} {
		if rec := serve(h, "GET", target); rec.Code != 404 {
			t.Errorf("%s: status %d body %q", name, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(h, "GET", "/t/garbage/_thumb.jpg"); rec.Code != 403 {
		t.Errorf("bad token: status %d", rec.Code)
	}
}

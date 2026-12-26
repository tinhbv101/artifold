package content

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPublicTokenCarriesLinkGen(t *testing.T) {
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	s := Sign(key, Token{PageID: testPageID, Version: 2, Exp: now.Add(time.Minute), Public: true, LinkGen: 77})
	got, err := Verify(key, s, now)
	if err != nil || !got.Public || got.LinkGen != 77 || got.UserID != 0 {
		t.Fatalf("Verify = %+v, %v", got, err)
	}
	old := Sign(key, Token{PageID: testPageID, Version: 2, Exp: now.Add(time.Minute), Public: true})
	if got, err := Verify(key, old, now); err != nil || got.LinkGen != 0 {
		t.Fatalf("gen-less public token = %+v, %v", got, err)
	}
	m := Sign(key, Token{PageID: testPageID, Version: 2, Exp: now.Add(time.Minute), UserID: 5, LinkGen: 77})
	if got, err := Verify(key, m, now); err != nil || got.LinkGen != 0 || got.UserID != 5 {
		t.Fatalf("member token = %+v, %v", got, err)
	}
	bad := signPayload(key, testPageID+"|2|1800000060|p|0|x")
	if _, err := Verify(key, bad, now); err == nil {
		t.Fatal("non-numeric gen accepted")
	}
}

func TestHandlerChecksPublicLinkGen(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1", "index.html"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	current := int64(5)
	gen := func(_ context.Context, id string, g int64) error {
		if id != testPageID || current == 0 || g != current {
			return errors.New("link off")
		}
		return nil
	}
	fileOnDisk := func(_ string, v int, p string) string { return filepath.Join(dir, "1", p) }
	h := NewHandler(key, fileOnDisk, nil, nil, nil, gen, func() time.Time { return now })
	tok := func(g int64, public bool) string {
		return Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), Public: public, LinkGen: g, UserID: map[bool]int64{true: 0, false: 3}[public]})
	}
	if rec := serve(h, "GET", "/t/"+tok(5, true)+"/index.html"); rec.Code != 200 {
		t.Fatalf("current gen = %d", rec.Code)
	} else if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Errorf("a visitor's copy may outlive the link: %q", cc)
	}
	if rec := serve(h, "GET", "/t/"+tok(4, true)+"/index.html"); rec.Code != 403 {
		t.Errorf("old gen = %d", rec.Code)
	}
	if rec := serve(h, "GET", "/t/"+tok(4, true)+"/_thumb.jpg"); rec.Code != 403 {
		t.Errorf("old gen thumb = %d", rec.Code)
	}
	if rec := serve(h, "GET", "/t/"+tok(0, false)+"/index.html"); rec.Code != 200 {
		t.Errorf("member token = %d", rec.Code)
	}
	current = 0
	if rec := serve(h, "GET", "/t/"+tok(5, true)+"/index.html"); rec.Code != 403 {
		t.Errorf("link off = %d", rec.Code)
	}
}

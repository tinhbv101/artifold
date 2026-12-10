package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"teampages/internal/export"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

// fakeChrome renders thumbnails and captures exports, recording the URLs.
type fakeChrome struct {
	fakeRenderer
	mu       sync.Mutex
	captured []string
}

func (f *fakeChrome) Capture(_ context.Context, url string, _ thumbs.Shot) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.captured = append(f.captured, url)
	return []byte("out"), nil
}

func TestExportOffWithoutChrome(t *testing.T) {
	a, _ := newTestApp(t)
	if a.export.Enabled() {
		t.Error("export enabled with no Chrome")
	}
	if _, err := a.export.Export(context.Background(), 1, "x", "pdf", ""); !errors.Is(err, export.ErrOff) {
		t.Errorf("err = %v, want ErrOff", err)
	}
}

// Export signs exactly what thumbnails sign: a no-user token for plain pages, a render token for the owner on live ones.
func TestExportSignsLikeThumbs(t *testing.T) {
	fc := &fakeChrome{}
	a, cfg := newTestAppWith(t, fc)
	ctx := context.Background()
	owner := sessionUser(t, a, cfg)
	viewer := signIn(t, a.handler, a.store, cfg.SigningKey, "viewer@example.com")
	vu, err := a.store.SessionUser(ctx, viewer.sess)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := a.pages.Create(ctx, owner, "p", plainFiles)
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.pages.Create(ctx, owner, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.export.Export(ctx, vu.ID, b.ID, "png", ""); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("unshared viewer: err = %v", err)
	}
	if err := a.pages.SetShare(ctx, owner, b.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}

	if _, err := a.export.Export(ctx, owner.ID, plain.ID, "pdf", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.export.Export(ctx, vu.ID, b.ID, "png", ""); err != nil {
		t.Fatal(err)
	}
	if len(fc.captured) != 2 {
		t.Fatalf("captured %d", len(fc.captured))
	}
	_, got := renderToken(t, cfg, fc.captured[0])
	if got.Render || got.UserID != 0 || got.Public || got.PageID != plain.ID || got.Version != 1 {
		t.Errorf("plain token = %+v", got)
	}
	_, got = renderToken(t, cfg, fc.captured[1])
	if !got.Render || got.RenderFor != owner.ID || got.UserID != 0 || got.PageID != b.ID {
		t.Errorf("live token = %+v, want render for owner %d", got, owner.ID)
	}
	if strings.Contains(fc.captured[1], "#") {
		t.Errorf("board URL has a fragment: %q", fc.captured[1])
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

type fakeRenderer struct {
	mu   sync.Mutex
	urls []string
}

func (f *fakeRenderer) Render(_ context.Context, url string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, url)
	return []byte("jpeg"), nil
}

func waitThumb(t *testing.T, th *thumbs.Service, id string, version int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !th.Has(id, version); {
		if time.Now().After(deadline) {
			t.Fatalf("no thumbnail for %s@%d", id, version)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sessionUser(t *testing.T, a app, cfg config.Config) auth.User {
	t.Helper()
	s := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com")
	u, err := a.store.SessionUser(context.Background(), s.sess)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

var plainFiles = []pages.File{{Path: "index.html", Data: []byte("hi")}}

func TestThumbsRenderNewVersions(t *testing.T) {
	r := &fakeRenderer{}
	a, cfg := newTestAppWith(t, r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := sessionUser(t, a, cfg)
	startThumbs(ctx, a)
	p, err := a.pages.Create(ctx, u, "new", plainFiles)
	if err != nil {
		t.Fatal(err)
	}
	waitThumb(t, a.thumbs, p.ID, 1)

	r.mu.Lock()
	url := r.urls[len(r.urls)-1]
	r.mu.Unlock()
	prefix := cfg.ContentOrigin + "/t/"
	tok, ok := strings.CutSuffix(strings.TrimPrefix(url, prefix), "/index.html")
	if !strings.HasPrefix(url, prefix) || !ok {
		t.Fatalf("frame URL = %q", url)
	}
	got, err := content.Verify(cfg.SigningKey, tok, time.Now())
	if err != nil || got.PageID != p.ID || got.Version != 1 || got.UserID != 0 || got.Public {
		t.Fatalf("token = %+v, %v", got, err)
	}
	if ttl := time.Until(got.Exp); ttl > renderTokenTTL || ttl < renderTokenTTL-time.Minute {
		t.Errorf("token TTL = %v", ttl)
	}

	// The render token reads the page and its data but never acts as a user on live routes.
	do := func(path string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.Host = contentHost
		a.handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do("/t/" + tok + "/index.html"); c != 200 {
		t.Errorf("index.html = %d", c)
	}
	if c := do("/t/" + tok + "/_data/tasks"); c == 403 {
		t.Errorf("_data = %d", c)
	}
	if c := do("/t/" + tok + "/_live/stream?since=0"); c != 403 {
		t.Errorf("live stream = %d, want 403", c)
	}
	live, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	liveTok := content.Sign(cfg.SigningKey, content.Token{PageID: live.ID, Version: 1, Exp: time.Now().Add(time.Minute)})
	if c := do("/t/" + liveTok + "/_live/stream?since=0"); c != 403 {
		t.Errorf("live stream on live page = %d, want 403", c)
	}
}

func TestThumbsBackfill(t *testing.T) {
	// Disabled app: the page gets no thumbnail when created.
	a, cfg := newTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := a.pages.Create(ctx, sessionUser(t, a, cfg), "old", plainFiles)
	if err != nil {
		t.Fatal(err)
	}
	if a.thumbs.Has(p.ID, 1) {
		t.Fatal("disabled app rendered a thumbnail")
	}
	th := thumbs.NewService(cfg.DataDir, &fakeRenderer{}, thumbFrameURL(cfg, a.pages))
	go th.Run(ctx)
	backfill(ctx, a.pages, th)
	waitThumb(t, th, p.ID, 1)
}

func TestThumbFrameURLOnlyForAccessibleCurrentVersion(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u := sessionUser(t, a, cfg)
	frame := thumbFrameURL(cfg, a.pages)
	p, err := a.pages.Create(ctx, u, "p", plainFiles)
	if err != nil {
		t.Fatal(err)
	}
	if frame(ctx, p.ID, 1, u.ID) == "" {
		t.Fatal("current version: empty URL")
	}
	if _, err := a.pages.NewVersion(ctx, u, p.ID, 1, plainFiles, nil); err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, p.ID, 1, u.ID); got != "" {
		t.Errorf("non-current version: %q", got)
	}
	if err := a.store.RemoveAllowed(ctx, u.Email); err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, p.ID, 2, u.ID); got != "" {
		t.Errorf("owner without access: %q", got)
	}
	if err := a.store.AddAllowed(ctx, u.Email); err != nil {
		t.Fatal(err)
	}
	if frame(ctx, p.ID, 2, u.ID) == "" {
		t.Fatal("access restored: empty URL")
	}
	if err := a.pages.Delete(ctx, u, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, p.ID, 2, u.ID); got != "" {
		t.Errorf("trashed page: %q", got)
	}
}

func writeTestPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNewRendererDisabledWithoutChrome(t *testing.T) {
	r, closeProxy := newRenderer(context.Background(), "", t.TempDir())
	defer closeProxy()
	if r != nil {
		t.Errorf("renderer = %v, want nil", r)
	}
}

func TestNewRendererCheckFailureDisables(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake-chrome")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho no sandbox >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	tmp := filepath.Join(t.TempDir(), "profiles")
	r, closeProxy := newRenderer(context.Background(), bin, tmp)
	defer closeProxy()
	if r != nil {
		t.Errorf("renderer = %v, want nil", r)
	}
	if !strings.Contains(buf.String(), "thumbnails disabled: ") {
		t.Errorf("log = %q", buf.String())
	}
	if fi, err := os.Stat(tmp); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("tmp dir = %v, %v", fi, err)
	}
}

func TestNewRendererCheckSuccess(t *testing.T) {
	shot := writeTestPNG(t)
	bin := filepath.Join(t.TempDir(), "fake-chrome")
	script := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in --screenshot=*) cp '" + shot + "' \"${a#--screenshot=}\";; esac; done\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// A separate profile root, as TP_CHROME_TMP sets it.
	tmp := filepath.Join(t.TempDir(), "profiles")
	if err := os.MkdirAll(filepath.Join(tmp, "chrome-stale", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	r, closeProxy := newRenderer(context.Background(), bin, tmp)
	defer closeProxy()
	if r == nil {
		t.Fatal("renderer = nil, want Chrome")
	}
	if !strings.Contains(buf.String(), "thumbnails enabled") {
		t.Errorf("log = %q", buf.String())
	}
	if fi, err := os.Stat(tmp); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("tmp dir = %v, %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "chrome-stale")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale profile not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "keep")); err != nil {
		t.Errorf("non-profile file removed: %v", err)
	}
}

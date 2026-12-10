package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/live/design"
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

const boardHTML = `<script src="/_rt/whiteboard@1.js"></script>`

// renderToken extracts and verifies the token of a frame URL.
func renderToken(t *testing.T, cfg config.Config, url string) (string, content.Token) {
	t.Helper()
	tok, ok := strings.CutSuffix(strings.TrimPrefix(url, cfg.ContentOrigin+"/t/"), "/index.html")
	if !strings.HasPrefix(url, cfg.ContentOrigin+"/t/") || !ok {
		t.Fatalf("frame URL = %q", url)
	}
	got, err := content.Verify(cfg.SigningKey, tok, time.Now())
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	return tok, got
}

func TestLiveThumbFrameURL(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u := sessionUser(t, a, cfg)
	frame := liveThumbFrameURL(cfg, a.pages)
	plain, err := a.pages.Create(ctx, u, "p", plainFiles)
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, plain.ID); got != "" {
		t.Errorf("plain page: %q", got)
	}
	if got := thumbFrameURL(cfg, a.pages)(ctx, b.ID, 1, u.ID); got != "" {
		t.Errorf("versioned frame for live page: %q", got)
	}
	url := frame(ctx, b.ID)
	tok, got := renderToken(t, cfg, url)
	if !got.Render || got.RenderFor != u.ID || got.UserID != 0 || got.Public || got.PageID != b.ID || got.Version != 1 {
		t.Fatalf("token = %+v", got)
	}
	if ttl := time.Until(got.Exp); ttl > renderTokenTTL || ttl < renderTokenTTL-time.Minute {
		t.Errorf("token TTL = %v", ttl)
	}

	do := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(`{"ops":[]}`))
		req.Host = contentHost
		a.handler.ServeHTTP(rec, req)
		return rec
	}
	if c := do("GET", "/t/"+tok+"/index.html").Code; c != 200 {
		t.Errorf("index.html = %d", c)
	}
	if c := do("GET", "/t/"+tok+"/_data/tasks").Code; c != 403 {
		t.Errorf("_data = %d, want 403", c)
	}
	for _, route := range []string{"ops", "presence"} {
		if c := do("POST", "/t/"+tok+"/_live/"+route).Code; c != 403 {
			t.Errorf("%s = %d, want 403", route, c)
		}
	}
	// The stream answers with one final hello and ends, so reading the body returns.
	ts := httptest.NewServer(a.handler)
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/t/"+tok+"/_live/stream?since=0", nil)
	req.Host = contentHost
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), `"final":true`) || strings.Contains(string(body), "liveToken") {
		t.Errorf("stream = %d %q %v", resp.StatusCode, body, err)
	}

	if err := a.store.RemoveAllowed(ctx, u.Email); err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, b.ID); got != "" {
		t.Errorf("owner without access: %q", got)
	}
	if c := do("GET", "/t/"+tok+"/_live/stream?since=0").Code; c != 403 {
		t.Errorf("stream after access lost = %d", c)
	}
	if err := a.store.AddAllowed(ctx, u.Email); err != nil {
		t.Fatal(err)
	}
	if err := a.pages.Delete(ctx, u, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := frame(ctx, b.ID); got != "" {
		t.Errorf("trashed page: %q", got)
	}
	if got := frame(ctx, "missing"); got != "" {
		t.Errorf("missing page: %q", got)
	}
}

func TestLiveEditsRenderThumbAndReindex(t *testing.T) {
	r := &fakeRenderer{}
	a, cfg := newTestAppWith(t, r)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := sessionUser(t, a, cfg)
	a.thumbs.SetLive(liveThumbFrameURL(cfg, a.pages), 50*time.Millisecond)
	b, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
	if err != nil {
		t.Fatal(err)
	}
	startThumbs(ctx, a)
	wait := startSearch(ctx, a)
	defer func() { cancel(); wait() }()
	// Backfill renders the live page that has no thumbnail yet.
	waitFor(t, "backfill live thumb", func() bool { return a.thumbs.HasLive(b.ID) })
	if err := os.Remove(thumbs.LivePath(cfg.DataDir, b.ID)); err != nil {
		t.Fatal(err)
	}

	el := live.Op{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"quokka"}`)}
	if _, err := a.liveSrv.Write(ctx, u.ID, b.ID, []live.Op{el}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "live thumb after edit", func() bool { return a.thumbs.HasLive(b.ID) })
	r.mu.Lock()
	last := r.urls[len(r.urls)-1]
	r.mu.Unlock()
	if _, got := renderToken(t, cfg, last); !got.Render || got.RenderFor != u.ID || got.UserID != 0 {
		t.Errorf("render token = %+v", got)
	}
	// Search still hears live commits through the same hook.
	hit := func() bool {
		ps, err := a.pages.List(ctx, u, pages.ListFilter{Tab: pages.TabMine, Query: "quokka"})
		return err == nil && len(ps) == 1
	}
	for deadline := time.Now().Add(15 * time.Second); !hit(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("live edit never reindexed")
		}
	}

	// The content route serves live.jpg for the live page.
	tok := content.Sign(cfg.SigningKey, content.Token{PageID: b.ID, Version: 1, Exp: time.Now().Add(time.Minute), UserID: u.ID})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/t/"+tok+"/_thumb.jpg", nil)
	req.Host = contentHost
	a.handler.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "jpeg" || rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("_thumb.jpg = %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
}

// A live page published while the server runs renders at once, without waiting for the edit throttle.
func TestNewLivePageRendersWithoutEdits(t *testing.T) {
	a, cfg := newTestAppWith(t, &fakeRenderer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := sessionUser(t, a, cfg)
	a.thumbs.SetLive(liveThumbFrameURL(cfg, a.pages), time.Hour)
	startThumbs(ctx, a)
	b, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "live thumb for new page", func() bool { return a.thumbs.HasLive(b.ID) })
}

// The render stream withholds design comments because the design kind marks them private.
func TestDesignCommentsArePrivate(t *testing.T) {
	a, _ := newTestApp(t)
	k, ok := a.liveSrv.Kind(design.Kind.Name)
	if !ok || !slices.Contains(k.Private, "comments") {
		t.Fatalf("design kind private = %v", k.Private)
	}
}

// A page that turns plain drops its live thumbnail, so no plain version serves it.
func TestPlainVersionDropsLiveThumb(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u := sessionUser(t, a, cfg)
	b, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
	if err != nil {
		t.Fatal(err)
	}
	lp := thumbs.LivePath(cfg.DataDir, b.ID)
	if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lp, []byte("live"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.NewVersion(ctx, u, b.ID, 1, plainFiles, nil); err != nil {
		t.Fatal(err)
	}
	tok := content.Sign(cfg.SigningKey, content.Token{PageID: b.ID, Version: 2, Exp: time.Now().Add(time.Minute), UserID: u.ID})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/t/"+tok+"/_thumb.jpg", nil)
	req.Host = contentHost
	a.handler.ServeHTTP(rec, req)
	if rec.Code != 404 || a.thumbs.HasLive(b.ID) {
		t.Fatalf("plain version thumb = %d %q, live kept = %v", rec.Code, rec.Body.String(), a.thumbs.HasLive(b.ID))
	}
}

// hookRenderer runs during each render, standing in for a change while Chrome loads the page.
type hookRenderer struct {
	fakeRenderer
	during func()
}

func (h *hookRenderer) Render(ctx context.Context, url string) ([]byte, error) {
	h.during()
	return h.fakeRenderer.Render(ctx, url)
}

// When the render stream would be refused (trash, lost access, no longer live), no live.jpg is stored.
func TestRefusedLiveRenderStoresNothing(t *testing.T) {
	for name, change := range map[string]func(a app, u auth.User, id string) error{
		"trashed": func(a app, u auth.User, id string) error { return a.pages.Delete(context.Background(), u, id) },
		"owner lost access": func(a app, u auth.User, _ string) error {
			return a.store.RemoveAllowed(context.Background(), u.Email)
		},
		"turned plain": func(a app, u auth.User, id string) error {
			_, err := a.pages.NewVersion(context.Background(), u, id, 1, plainFiles, nil)
			return err
		},
	} {
		for _, before := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s before=%v", name, before), func(t *testing.T) {
				r := &hookRenderer{}
				a, cfg := newTestAppWith(t, r)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				u := sessionUser(t, a, cfg)
				b, err := a.pages.Create(ctx, u, "B", []pages.File{{Path: "index.html", Data: []byte(boardHTML)}})
				if err != nil {
					t.Fatal(err)
				}
				var once sync.Once
				apply := func() {
					once.Do(func() {
						if err := change(a, u, b.ID); err != nil {
							t.Error(err)
						}
					})
				}
				r.during = apply
				if before {
					apply()
				}
				a.thumbs.SetLive(liveThumbFrameURL(cfg, a.pages), time.Hour)
				go a.thumbs.Run(ctx)
				a.thumbs.EnqueueLiveNow(b.ID)
				time.Sleep(200 * time.Millisecond)
				// Count live renders only; turning plain also queues a versioned render.
				r.mu.Lock()
				calls := 0
				for _, u := range r.urls {
					if _, tok := renderToken(t, cfg, u); tok.Render {
						calls++
					}
				}
				r.mu.Unlock()
				if a.thumbs.HasLive(b.ID) || (before && calls != 0) || (!before && calls != 1) {
					t.Fatalf("live.jpg stored = %v, renders = %d", a.thumbs.HasLive(b.ID), calls)
				}
			})
		}
	}
}

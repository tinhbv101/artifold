package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

const appHost, contentHost = "localhost:8080", "127.0.0.1:8080"

type user struct {
	t    *testing.T
	srv  http.Handler
	key  []byte
	sess string
}

func (u user) do(method, target string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, body)
	if r.Host == "example.com" { // relative target: app host
		r.Host = appHost
	}
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: u.sess})
	if method == http.MethodPost {
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(u.key, u.sess))
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	u.srv.ServeHTTP(w, r)
	return w
}

func (u user) form(path string, v url.Values) *httptest.ResponseRecorder {
	return u.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded")
}

func (u user) upload(title, name, data string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("title", title)
	fw, _ := mw.CreateFormFile("files", name)
	fw.Write([]byte(data))
	mw.Close()
	return u.do(http.MethodPost, "/pages", &b, mw.FormDataContentType())
}

func signIn(t *testing.T, srv http.Handler, store *auth.Store, key []byte, email string) user {
	t.Helper()
	ctx := context.Background()
	if err := store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	acc, err := store.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.CreateSession(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	return user{t, srv, key, sess}
}

var iframeSrc = regexp.MustCompile(`<iframe[^>]*src="([^"]+)"`)

func newTestApp(t *testing.T) (app, config.Config) {
	t.Helper()
	return newTestAppWith(t, nil)
}

func newTestAppWith(t *testing.T, r thumbs.Renderer) (app, config.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		AppOrigin: "http://" + appHost, ContentOrigin: "http://" + contentHost, DataDir: dir,
		AdminEmail: "admin@example.com", GoogleClientID: "id", GoogleClientSecret: "secret",
		SigningKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
		ContentTokenTTL: 15 * time.Minute, TrashRetention: 30 * 24 * time.Hour,
		MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxVersionFiles: 20,
	}
	d, err := db.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a, err := newApp(cfg, d, r)
	if err != nil {
		t.Fatal(err)
	}
	return a, cfg
}

func TestEndToEnd(t *testing.T) {
	a, cfg := newTestApp(t)
	dir := cfg.DataDir
	owner := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com")
	friend := signIn(t, a.handler, a.store, cfg.SigningKey, "friend@example.com")

	// 1. Owner uploads a page.
	w := owner.upload("Report", "index.html", "<h1>hello team</h1>")
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/a/") {
		t.Fatalf("upload: %d %q %s", w.Code, loc, w.Body)
	}
	id := strings.TrimPrefix(loc, "/a/")

	// 2. Owner shares view with friend (email case and spaces must not matter).
	if w := owner.form(loc+"/shares", url.Values{"email": {" Friend@Example.com "}, "role": {"view"}}); w.Code != http.StatusOK {
		t.Fatalf("share: %d %s", w.Code, w.Body)
	}

	// 3. Friend opens the page and follows the iframe URL on the content host.
	w = friend.do(http.MethodGet, loc, nil, "")
	m := iframeSrc.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || m == nil {
		t.Fatalf("friend view: %d, iframe %v", w.Code, m)
	}
	w = friend.do(http.MethodGet, strings.ReplaceAll(m[1], "&amp;", "&"), nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "hello team") ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content: %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}

	// 4. Owner removes the share; friend gets 404.
	if w := owner.form(loc+"/shares/delete", url.Values{"email": {"friend@example.com"}}); w.Code != http.StatusOK {
		t.Fatalf("unshare: %d %s", w.Code, w.Body)
	}
	if w := friend.do(http.MethodGet, loc, nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("friend after unshare: %d", w.Code)
	}

	// 5. Owner trashes it; a purge 31 days later removes row and folder.
	if w := owner.form(loc+"/delete", url.Values{}); w.Code >= 400 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	maintain(context.Background(), a, time.Now().Add(31*24*time.Hour), cfg.TrashRetention)
	if _, err := os.Stat(filepath.Join(dir, "pages", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("page folder still on disk: %v", err)
	}
	ownerAcc, err := a.store.SessionUser(context.Background(), owner.sess)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.Get(context.Background(), ownerAcc, id); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("Get after purge: %v", err)
	}
}

func TestMaintainKeepsRecentTrash(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "P", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.Delete(ctx, u, p.ID); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now().Add(29*24*time.Hour), cfg.TrashRetention)
	if err := a.pages.Restore(ctx, u, p.ID, ""); err != nil {
		t.Fatalf("restore after early purge: %v", err)
	}
}

func TestMaintainPurgesOldTombstones(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "P", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	by := live.Author{ID: u.ID}
	if _, err := a.live.Apply(ctx, p.ID, live.Board.Name, by, []live.Op{{Op: "set", Coll: "elements", ID: "a", Data: []byte(`{}`)}}, nil, live.Board.Limits); err != nil {
		t.Fatal(err)
	}
	if _, err := a.live.Apply(ctx, p.ID, live.Board.Name, by, []live.Op{{Op: "delete", Coll: "elements", ID: "a"}}, nil, live.Board.Limits); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now().Add(29*24*time.Hour), cfg.TrashRetention)
	if _, recs, err := a.live.Since(ctx, p.ID, 0); err != nil || len(recs) != 1 {
		t.Fatalf("tombstone purged early: %+v %v", recs, err)
	}
	maintain(ctx, a, time.Now().Add(31*24*time.Hour), cfg.TrashRetention)
	if _, _, err := a.live.Since(ctx, p.ID, 0); !errors.Is(err, live.ErrStale) {
		t.Fatalf("tombstone kept: %v", err)
	}
}

func TestMaintainCompactsSheets(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "S", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/sheet@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.liveSrv.SeedIfEmpty(ctx, sheet.Kind, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	n := 0
	ids := func() string { n++; return fmt.Sprint("d", n) }
	if _, err := a.liveSrv.EditAsSystem(ctx, p.ID, "sheet", sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), []sheet.A1Op{{DeleteRows: &sheet.Span{At: 50}}}, ids)
	}); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		_, recs, err := a.live.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}
	maintain(ctx, a, time.Now().Add(29*24*time.Hour), cfg.TrashRetention)
	if got := count(); got != 78 {
		t.Fatalf("records after early maintain = %d", got)
	}
	maintain(ctx, a, time.Now().Add(31*24*time.Hour), cfg.TrashRetention)
	if got := count(); got != 77 {
		t.Fatalf("records after maintain = %d, want the gone row dropped", got)
	}
}

func TestMaintainCompactsDesigns(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "D", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/design@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.liveSrv.SeedIfEmpty(ctx, design.Kind, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.liveSrv.EditAsSystem(ctx, p.ID, "design", 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "artboards", ID: "a1", Fields: map[string]json.RawMessage{"gone": json.RawMessage("1")}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		_, recs, err := a.live.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}
	maintain(ctx, a, time.Now().Add(29*24*time.Hour), cfg.TrashRetention)
	if got := count(); got != 3 {
		t.Fatalf("records after early maintain = %d", got)
	}
	maintain(ctx, a, time.Now().Add(31*24*time.Hour), cfg.TrashRetention)
	if got := count(); got != 1 {
		t.Fatalf("records after maintain = %d, want the gone artboard and its html dropped", got)
	}
}

// TestLiveStreamThroughApp exercises the real handler chain, Access adapter and OnAccessChange wiring.
func TestLiveStreamThroughApp(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddAllowed(ctx, "friend@example.com"); err != nil {
		t.Fatal(err)
	}
	friend, err := a.store.UpsertUser(ctx, "friend@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, owner, "B", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, friend.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(a.handler)
	defer ts.Close()
	do := func(method, path, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Host = contentHost
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	tok := content.Sign(cfg.SigningKey, content.Token{PageID: p.ID, Version: 1, Exp: time.Now().Add(time.Minute), UserID: friend.ID})
	resp := do("GET", "/t/"+tok+"/_live/stream?since=0", "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %v", resp.StatusCode, resp.Header)
	}
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				lines <- d
			}
		}
	}()
	next := func() string {
		t.Helper()
		select {
		case d, ok := <-lines:
			if !ok {
				t.Fatal("stream closed")
			}
			return d
		case <-time.After(5 * time.Second):
			t.Fatal("timeout")
		}
		return ""
	}
	var hello struct {
		Me        struct{ Name string }
		LiveToken string
	}
	if err := json.Unmarshal([]byte(next()), &hello); err != nil || hello.Me.Name != "Thành viên" || hello.LiveToken == "" {
		t.Fatalf("hello = %+v, %v", hello, err)
	}
	r := do("POST", "/t/"+hello.LiveToken+"/_live/ops", `{"ops":[{"op":"set","coll":"elements","id":"a","data":{"type":"text","x":1,"y":0,"text":"a"}}]}`)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("ops = %d", r.StatusCode)
	}
	if b := next(); !strings.Contains(b, `"seq":1`) || !strings.Contains(b, `"id":"a"`) {
		t.Errorf("batch = %s", b)
	}
	if err := a.pages.RemoveShare(ctx, owner, p.ID, friend.Email); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-lines:
		if ok {
			t.Error("unexpected event after unshare")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream not closed after unshare")
	}
}

func TestMaintainPurgesStaleDevices(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.devices.Register(ctx, u.ID, 0, "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now().Add(cfg.SessionTTL-time.Hour), cfg.TrashRetention)
	if got, _ := a.devices.ForUser(ctx, u.ID); len(got) != 1 {
		t.Fatalf("device purged before the session TTL: %+v", got)
	}
	maintain(ctx, a, time.Now().Add(cfg.SessionTTL+time.Hour), cfg.TrashRetention)
	if got, _ := a.devices.ForUser(ctx, u.ID); len(got) != 0 {
		t.Fatalf("stale device kept: %+v", got)
	}
}

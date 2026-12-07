package main

import (
	"bytes"
	"context"
	"errors"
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
	"teampages/internal/db"
	"teampages/internal/pages"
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
	dir := t.TempDir()
	cfg := config.Config{
		AppOrigin: "http://" + appHost, ContentOrigin: "http://" + contentHost, DataDir: dir,
		AdminEmail: "admin@x.com", GoogleClientID: "id", GoogleClientSecret: "secret",
		SigningKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
		ContentTokenTTL: 15 * time.Minute, TrashRetention: 30 * 24 * time.Hour,
		MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxVersionFiles: 20,
	}
	d, err := db.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a, err := newApp(cfg, d)
	if err != nil {
		t.Fatal(err)
	}
	return a, cfg
}

func TestEndToEnd(t *testing.T) {
	a, cfg := newTestApp(t)
	dir := cfg.DataDir
	owner := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@x.com")
	friend := signIn(t, a.handler, a.store, cfg.SigningKey, "friend@x.com")

	// 1. Owner uploads a page.
	w := owner.upload("Report", "index.html", "<h1>hello team</h1>")
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/a/") {
		t.Fatalf("upload: %d %q %s", w.Code, loc, w.Body)
	}
	id := strings.TrimPrefix(loc, "/a/")

	// 2. Owner shares view with friend (email case and spaces must not matter).
	if w := owner.form(loc+"/shares", url.Values{"email": {" Friend@X.com "}, "role": {"view"}}); w.Code != http.StatusOK {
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
	if w := owner.form(loc+"/shares/delete", url.Values{"email": {"friend@x.com"}}); w.Code != http.StatusOK {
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
	u, err := a.store.UpsertUser(ctx, "owner@x.com", "", "")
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
	if err := a.pages.Restore(ctx, u, p.ID); err != nil {
		t.Fatalf("restore after early purge: %v", err)
	}
}

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
)

type client struct {
	t    *testing.T
	srv  http.Handler
	ps   *pages.Service
	user auth.User
	sess string
}

func (e testEnv) login(t *testing.T, email string) client {
	t.Helper()
	ctx := context.Background()
	if err := e.store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.store.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.store.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return client{t, e.srv, e.ps, u, sess}
}

// do sends a same-origin request; csrf adds the X-CSRF-Token header.
func (c client) do(method, path string, body io.Reader, ctype string, csrf bool, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	r.Host = "localhost:8080"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: c.sess})
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	if csrf {
		r.Header.Set("X-CSRF-Token", auth.CSRFToken(testCfg.SigningKey, c.sess))
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	c.srv.ServeHTTP(w, r)
	return w
}

func (c client) get(path string, hdr ...string) *httptest.ResponseRecorder {
	return c.do(http.MethodGet, path, nil, "", false, hdr...)
}

// form posts urlencoded values with the token in the body, as a plain HTML form does.
func (c client) form(path string, v url.Values) *httptest.ResponseRecorder {
	v.Set("csrf", auth.CSRFToken(testCfg.SigningKey, c.sess))
	return c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", false)
}

func multipartBody(t *testing.T, fields map[string]string, files map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range files {
		fw, err := mw.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte(data))
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func (c client) create(title string) pages.Page {
	c.t.Helper()
	p, err := c.ps.Create(context.Background(), c.user, title, []pages.File{{Path: "index.html", Data: []byte("<h1>hi</h1>")}})
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func TestListTabs(t *testing.T) {
	e := newTestEnv(t)
	owner, friend := e.login(t, "owner@x.com"), e.login(t, "friend@x.com")
	p := owner.create("Quarterly Report")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "friend@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		c    client
		path string
		want bool
	}{
		{"owner mine", owner, "/?tab=mine", true},
		{"owner shared", owner, "/?tab=shared", false},
		{"friend shared", friend, "/?tab=shared", true},
		{"friend mine", friend, "/?tab=mine", false},
		{"query matches", owner, "/?tab=mine&q=quarter", true},
		{"query misses", owner, "/?tab=mine&q=nope", false},
		{"default tab is mine", owner, "/", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := tt.c.get(tt.path)
			if w.Code != http.StatusOK {
				t.Fatalf("code = %d", w.Code)
			}
			if got := strings.Contains(w.Body.String(), "/a/"+p.ID); got != tt.want {
				t.Fatalf("page listed = %v, want %v", got, tt.want)
			}
		})
	}
	w := owner.get("/?tab=mine", "HX-Request", "true")
	if body := w.Body.String(); w.Code != 200 || strings.Contains(body, "<html") || !strings.Contains(body, "/a/"+p.ID) {
		t.Fatalf("htmx rows: %d %q", w.Code, body)
	}
	if w := owner.get("/?tab=bogus"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad tab code = %d", w.Code)
	}
}

func TestTitleEscaped(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create(`<img src=x onerror=alert(1)> hx-get="/x"`)
	for _, path := range []string{"/", "/a/" + p.ID} {
		body := owner.get(path).Body.String()
		if !strings.Contains(body, "&lt;img") {
			t.Fatalf("%s: escaped title missing", path)
		}
		if strings.Contains(body, "<img src=x") || strings.Contains(body, `hx-get="/x"`) {
			t.Fatalf("%s: unescaped title in %q", path, body)
		}
		if !regexp.MustCompile(`title="&lt;img`).MatchString(body) {
			t.Fatalf("%s: title not rendered inside an attribute", path)
		}
	}
}

func TestUploadFolder(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	body, ct := multipartBody(t, map[string]string{"title": "Site"},
		map[string]string{"site/index.html": "<h1>x</h1>", "site/ảnh 1.png": "png"})
	w := owner.do(http.MethodPost, "/pages", body, ct, true)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/a/") {
		t.Fatalf("got %d %q: %s", w.Code, loc, w.Body)
	}
	files, err := e.ps.ReadFiles(context.Background(), owner.user, strings.TrimPrefix(loc, "/a/"), 0)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"index.html", "ảnh 1.png"}) {
		t.Fatalf("paths = %q", paths)
	}
}

func TestUploadErrors(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	big := strings.Repeat("a", int(testCfg.MaxVersionBytes+2<<20))
	tests := []struct {
		name  string
		files map[string]string
		csrf  bool
		want  int
	}{
		{"no index.html", map[string]string{"a.html": "x"}, true, http.StatusBadRequest},
		{"missing csrf", map[string]string{"index.html": "x"}, false, http.StatusForbidden},
		{"body over cap", map[string]string{"index.html": big}, true, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, ct := multipartBody(t, map[string]string{"title": "T"}, tt.files)
			if w := owner.do(http.MethodPost, "/pages", body, ct, tt.csrf); w.Code != tt.want {
				t.Fatalf("code = %d, want %d: %s", w.Code, tt.want, w.Body)
			}
		})
	}
	for _, sub := range []string{"tmp", "pages"} {
		entries, _ := os.ReadDir(filepath.Join(e.dataDir, sub))
		if len(entries) != 0 {
			t.Fatalf("%s left on disk: %v", sub, entries)
		}
	}
}

var iframeSrc = regexp.MustCompile(`<iframe[^>]*src="([^"]+)"`)

func TestView(t *testing.T) {
	e := newTestEnv(t)
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "stranger@x.com")
	p := owner.create("Page")
	w := owner.get("/a/" + p.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `sandbox="allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"`) {
		t.Fatal("iframe sandbox missing")
	}
	if !strings.Contains(body, `allow="fullscreen *"`) {
		t.Fatal("iframe allow=fullscreen missing")
	}
	m := iframeSrc.FindStringSubmatch(body)
	if m == nil || !strings.HasPrefix(m[1], testCfg.ContentOrigin+"/t/") {
		t.Fatalf("iframe src = %v", m)
	}
	checkToken(t, m[1], p.ID, p.CurrentVersion)
	if w := stranger.get("/a/" + p.ID); w.Code != http.StatusNotFound {
		t.Fatalf("stranger code = %d", w.Code)
	}
}

// checkToken verifies the token segment of a content URL and returns it.
func checkToken(t *testing.T, u, id string, version int) content.Token {
	t.Helper()
	seg := strings.SplitN(strings.TrimPrefix(u, testCfg.ContentOrigin+"/t/"), "/", 2)[0]
	tok, err := content.Verify(testCfg.SigningKey, seg, time.Now())
	if err != nil || tok.PageID != id || tok.Version != version {
		t.Fatalf("token %+v err %v", tok, err)
	}
	return tok
}

func TestFrameURL(t *testing.T) {
	e := newTestEnv(t)
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "stranger@x.com")
	p := owner.create("Page")
	before := time.Now()
	w := owner.get("/a/" + p.ID + "/frame-url")
	after := time.Now()
	var got struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("code %d body %q err %v", w.Code, w.Body, err)
	}
	tok := checkToken(t, got.URL, p.ID, p.CurrentVersion)
	lo, hi := before.Add(15*time.Minute).Truncate(time.Second), after.Add(15*time.Minute)
	if tok.Exp.Before(lo) || tok.Exp.After(hi) {
		t.Fatalf("exp %v not in [%v, %v]", tok.Exp, lo, hi)
	}
	if w := stranger.get("/a/" + p.ID + "/frame-url"); w.Code != http.StatusNotFound {
		t.Fatalf("stranger code = %d", w.Code)
	}
}

func TestFrameURLCarriesUser(t *testing.T) {
	e := newTestEnv(t)
	owner, editor := e.login(t, "owner@x.com"), e.login(t, "editor@x.com")
	p := owner.create("Page")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "editor@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	for _, c := range []client{owner, editor} {
		m := iframeSrc.FindStringSubmatch(c.get("/a/" + p.ID).Body.String())
		if m == nil {
			t.Fatalf("%s: no iframe", c.user.Email)
		}
		if tok := checkToken(t, html.UnescapeString(m[1]), p.ID, p.CurrentVersion); tok.UserID != c.user.ID || tok.Public {
			t.Errorf("%s view: token %+v, want user %d", c.user.Email, tok, c.user.ID)
		}
		var got struct{ URL string }
		if err := json.NewDecoder(c.get("/a/" + p.ID + "/frame-url").Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if tok := checkToken(t, got.URL, p.ID, p.CurrentVersion); tok.UserID != c.user.ID {
			t.Errorf("%s frame-url: token %+v, want user %d", c.user.Email, tok, c.user.ID)
		}
	}
	m := publicURL.FindStringSubmatch(owner.form("/a/"+p.ID+"/public", url.Values{"on": {"1"}}).Body.String())
	if m == nil {
		t.Fatal("enable: no link")
	}
	src := iframeSrc.FindStringSubmatch(anon(e.srv, "/p/"+m[1]).Body.String())
	if src == nil {
		t.Fatal("public view: no iframe")
	}
	if tok := checkToken(t, html.UnescapeString(src[1]), p.ID, p.CurrentVersion); tok.UserID != 0 || !tok.Public {
		t.Errorf("public token %+v, want user 0", tok)
	}
}

func TestNewVersionConflict(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Page")
	tests := []struct {
		base string
		want int
	}{
		{strconv.Itoa(p.CurrentVersion), http.StatusSeeOther},
		{strconv.Itoa(p.CurrentVersion), http.StatusConflict}, // now stale
	}
	for _, tt := range tests {
		body, ct := multipartBody(t, map[string]string{"base_version": tt.base}, map[string]string{"index.html": "v"})
		w := owner.do(http.MethodPost, "/a/"+p.ID+"/versions", body, ct, true)
		if w.Code != tt.want {
			t.Fatalf("code = %d, want %d: %s", w.Code, tt.want, w.Body)
		}
		if tt.want == http.StatusConflict && !strings.Contains(w.Body.String(), "phiên bản hiện tại 2") {
			t.Fatalf("conflict body %q", w.Body)
		}
	}
}

func TestDeleteRestore(t *testing.T) {
	e := newTestEnv(t)
	owner, editor := e.login(t, "owner@x.com"), e.login(t, "editor@x.com")
	p := owner.create("Page")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "editor@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	// Rendered pages get a thumbnail signed for that page; trashed ones must not, their content is no longer served.
	const thumb = `_thumb.jpg`
	for _, hx := range []string{"", "true"} {
		w := owner.get("/?tab=mine", "HX-Request", hx)
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("HX-Request=%q: Cache-Control = %q, want no-store (thumbnail tokens expire)", hx, cc)
		}
		m := thumbSrc.FindStringSubmatch(w.Body.String())
		if m == nil {
			t.Fatalf("HX-Request=%q: page has no thumbnail", hx)
		}
		tok, err := content.Verify(testCfg.SigningKey, m[1], time.Now())
		if err != nil || tok.PageID != p.ID || tok.Version != p.CurrentVersion {
			t.Fatalf("HX-Request=%q: thumbnail token = %+v, %v; want page %s v%d", hx, tok, err, p.ID, p.CurrentVersion)
		}
	}
	if w := editor.form("/a/"+p.ID+"/delete", url.Values{}); w.Code != http.StatusForbidden {
		t.Fatalf("editor delete code = %d", w.Code)
	}
	if w := owner.form("/a/"+p.ID+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete code = %d: %s", w.Code, w.Body)
	}
	trash := owner.get("/?tab=trash").Body.String()
	if !strings.Contains(trash, "/a/"+p.ID) {
		t.Fatal("page not in trash")
	}
	if strings.Contains(trash, thumb) {
		t.Fatal("trashed page has a thumbnail")
	}
	if w := owner.form("/a/"+p.ID+"/restore", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("restore code = %d", w.Code)
	}
	if !strings.Contains(owner.get("/?tab=mine").Body.String(), "/a/"+p.ID) {
		t.Fatal("page not restored")
	}
}

func TestRename(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Old")
	if w := owner.form("/a/"+p.ID+"/rename", url.Values{"title": {"New name"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("rename code = %d", w.Code)
	}
	if w := owner.form("/a/"+p.ID+"/rename", url.Values{"title": {"  "}}); w.Code != http.StatusBadRequest {
		t.Fatalf("blank rename code = %d", w.Code)
	}
	if got, _ := e.ps.Get(context.Background(), owner.user, p.ID); got.Title != "New name" {
		t.Fatalf("title = %q", got.Title)
	}
}

var thumbSrc = regexp.MustCompile(`<img src="[^"]*/t/([^/"]+)/_thumb\.jpg"`)

func TestListThumbImage(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	owner.create("Page")
	body := owner.get("/?tab=mine").Body.String()
	if !thumbSrc.MatchString(body) || !strings.Contains(body, `loading="lazy"`) || strings.Contains(body, "<iframe") || strings.Contains(body, "peek-blank") {
		t.Fatalf("rendered page: want <img> thumbnail and no iframe:\n%s", body)
	}
	e.thumb.has = false
	body = owner.get("/?tab=mine").Body.String()
	if strings.Contains(body, "_thumb.jpg") || strings.Count(body, "peek-blank") != 1 || strings.Contains(body, "<iframe") {
		t.Fatalf("unrendered page: want blank placeholder:\n%s", body)
	}
}

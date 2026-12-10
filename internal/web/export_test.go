package web

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

// fakeCapture returns canned bytes; with gate set, each capture signals started and waits for gate.
type fakeCapture struct {
	mu      sync.Mutex
	n       int
	started chan struct{}
	gate    chan struct{}
}

func (f *fakeCapture) Capture(_ context.Context, _ string, s thumbs.Shot) ([]byte, error) {
	f.mu.Lock()
	f.n++
	f.mu.Unlock()
	if f.gate != nil {
		f.started <- struct{}{}
		<-f.gate
	}
	if s.PDF {
		return []byte("%PDF-fake"), nil
	}
	return []byte("PNG-fake"), nil
}

func (c client) createDesign(title string) pages.Page {
	c.t.Helper()
	p, err := c.ps.Create(context.Background(), c.user, title, []pages.File{{Path: "index.html", Data: []byte(designShell)}})
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func TestExportDownload(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.test")
	viewer := e.login(t, "viewer@example.test")
	stranger := e.login(t, "stranger@example.test")
	p := owner.create("Báo cáo")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "viewer@example.test", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	for format, mime := range map[string]string{"pdf": "application/pdf", "png": "image/png"} {
		w := viewer.get("/a/" + p.ID + "/export." + format)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", format, w.Code, w.Body)
		}
		if ct := w.Header().Get("Content-Type"); ct != mime {
			t.Errorf("%s: content type %q", format, ct)
		}
		if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''B%C3%A1o%20c%C3%A1o."+format) {
			t.Errorf("%s: content disposition %q", format, cd)
		}
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: cache control %q", format, cc)
		}
		if want := map[string]string{"pdf": "%PDF-fake", "png": "PNG-fake"}[format]; w.Body.String() != want {
			t.Errorf("%s: body %q", format, w.Body)
		}
	}
	if w := stranger.get("/a/" + p.ID + "/export.pdf"); w.Code != http.StatusNotFound {
		t.Errorf("stranger: %d, want 404", w.Code)
	}
	board, design := owner.createBoard("Sơ đồ"), owner.createDesign("Mẫu")
	for _, path := range []string{"/a/" + board.ID + "/export.pdf", "/a/" + design.ID + "/export.png", "/a/" + design.ID + "/export.png?artboard=nope"} {
		if w := owner.get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
	if err := e.ps.Delete(context.Background(), owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if w := owner.get("/a/" + p.ID + "/export.pdf"); w.Code != http.StatusNotFound {
		t.Errorf("trashed: %d, want 404", w.Code)
	}
	if strings.Contains(owner.get("/a/"+p.ID+"/export.pdf").Body.String(), "content.example.test") {
		t.Error("error leaks the frame URL")
	}
}

func TestExportOneAtATime(t *testing.T) {
	fc := &fakeCapture{started: make(chan struct{}), gate: make(chan struct{})}
	e := newTestEnvWith(t, fc)
	owner := e.login(t, "owner@example.test")
	p := owner.create("Báo cáo")
	done := make(chan int)
	go func() { done <- owner.get("/a/" + p.ID + "/export.png").Code }()
	<-fc.started
	if w := owner.get("/a/" + p.ID + "/export.pdf"); w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "Đang xuất một file khác") || w.Header().Get("Retry-After") != "10" {
		t.Errorf("second export: %d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body)
	}
	close(fc.gate)
	if code := <-done; code != http.StatusOK {
		t.Errorf("first export: %d", code)
	}
}

func TestExportOff(t *testing.T) {
	e := newTestEnvWith(t, nil)
	owner := e.login(t, "owner@example.test")
	p := owner.create("Báo cáo")
	if w := owner.get("/a/" + p.ID + "/export.pdf"); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" {
		t.Errorf("off: %d %q, want 503 with Retry-After", w.Code, w.Header().Get("Retry-After"))
	}
	if body := owner.get("/a/" + p.ID).Body.String(); strings.Contains(body, "Tải về") {
		t.Error("menu shown with export off")
	}
	d := owner.createDesign("Mẫu")
	if body := owner.get("/a/" + d.ID).Body.String(); strings.Contains(body, "data-export-png") {
		t.Error("design artboard export offered with export off")
	}
}

func TestViewExportMenu(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.test")
	viewer := e.login(t, "viewer@example.test")
	plain := owner.create("Báo cáo")
	if err := e.ps.SetShare(context.Background(), owner.user, plain.ID, "viewer@example.test", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	body := viewer.get("/a/" + plain.ID).Body.String()
	for _, want := range []string{"Tải về", `href="/a/` + plain.ID + `/export.pdf"`, `href="/a/` + plain.ID + `/export.png"`} {
		if !strings.Contains(body, want) {
			t.Errorf("plain view lacks %q", want)
		}
	}

	board, sh, d := owner.createBoard("Sơ đồ"), owner.createSheet("Chi phí"), owner.createDesign("Mẫu")
	for _, tc := range []struct {
		p        pages.Page
		has, not []string
	}{
		{board, []string{"/export.png\""}, []string{"/export.pdf\"", "data-export-png"}},
		{sh, []string{"/export.png\"", "Tải .xlsx"}, []string{"/export.pdf\""}},
		{d, []string{"PDF các slide", "/export.pdf\"", `data-export-png="/a/` + d.ID + `/export.png"`}, []string{`href="/a/` + d.ID + `/export.png"`}},
	} {
		body := owner.get("/a/" + tc.p.ID).Body.String()
		for _, s := range tc.has {
			if !strings.Contains(body, s) {
				t.Errorf("%s lacks %q", tc.p.Title, s)
			}
		}
		for _, s := range tc.not {
			if strings.Contains(body, s) {
				t.Errorf("%s has %q", tc.p.Title, s)
			}
		}
	}

	if w := owner.postVersion(plain.ID, 1); w.Code != http.StatusSeeOther {
		t.Fatalf("new version: %d", w.Code)
	}
	if body := owner.get("/a/" + plain.ID + "?v=1").Body.String(); strings.Contains(body, "Tải về") {
		t.Error("old version shows the export menu")
	}
	if body := owner.get("/a/" + plain.ID).Body.String(); !strings.Contains(body, "Tải về") {
		t.Error("current version lacks the export menu")
	}
	for _, p := range []pages.Page{plain, d} {
		if err := e.ps.Delete(context.Background(), owner.user, p.ID); err != nil {
			t.Fatal(err)
		}
		if body := owner.get("/a/" + p.ID).Body.String(); strings.Contains(body, "Tải về") || strings.Contains(body, "data-export-png") {
			t.Errorf("trashed %s offers export", p.Title)
		}
	}
}

// A cross-site navigation carries the Lax cookie, so it must not start an export in the victim's name.
func TestExportRefusesCrossSite(t *testing.T) {
	fc := &fakeCapture{}
	e := newTestEnvWith(t, fc)
	owner := e.login(t, "owner@example.test")
	p := owner.create("Báo cáo")
	for _, f := range []string{"pdf", "png"} {
		if w := owner.get("/a/"+p.ID+"/export."+f, "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
			t.Errorf("%s cross-site: %d, want 403", f, w.Code)
		}
	}
	if fc.n != 0 {
		t.Errorf("cross-site captured %d times", fc.n)
	}
	for _, site := range []string{"same-origin", "same-site", "none", ""} {
		if w := owner.get("/a/"+p.ID+"/export.pdf", "Sec-Fetch-Site", site); w.Code != http.StatusOK {
			t.Errorf("Sec-Fetch-Site %q: %d, want 200", site, w.Code)
		}
	}
}

// A HEAD (link previews) must not spend a slot on a render.
func TestExportHeadDoesNotRender(t *testing.T) {
	fc := &fakeCapture{}
	e := newTestEnvWith(t, fc)
	owner := e.login(t, "owner@example.test")
	p := owner.create("Báo cáo")
	for _, f := range []string{"pdf", "png"} {
		if w := owner.do(http.MethodHead, "/a/"+p.ID+"/export."+f, nil, "", false); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
			t.Errorf("HEAD %s: %d Allow %q", f, w.Code, w.Header().Get("Allow"))
		}
	}
	if fc.n != 0 {
		t.Errorf("HEAD captured %d times", fc.n)
	}
}

// Menu items go through the fetch download in app.js, which shows errors and a busy state.
func TestExportMenuUsesFetch(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.test")
	p, sh := owner.create("Báo cáo"), owner.createSheet("Chi phí")
	body := owner.get("/a/" + p.ID).Body.String()
	if !strings.Contains(body, `href="/a/`+p.ID+`/export.pdf" class="menu-item" data-export`) {
		t.Errorf("menu item lacks data-export: %s", body)
	}
	if body := owner.get("/a/" + sh.ID).Body.String(); strings.Contains(body, `export.xlsx" class="btn btn-ghost btn-sm" data-export`) {
		t.Error(".xlsx link must stay a plain link")
	}
}

package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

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

func (c client) createWith(title, html string) pageBody {
	c.e.t.Helper()
	return decode[pageBody](c.e.t, c.upload("/api/v1/pages", map[string]string{"title": title}, "files",
		map[string]string{"index.html": html}), http.StatusCreated)
}

func TestExportRoutes(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.test"), e.signIn("bob@example.test")
	p := alice.createPage("Báo cáo")
	for format, mime := range map[string]string{"pdf": "application/pdf", "png": "image/png"} {
		w := alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/export."+format, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", format, w.Code, w.Body)
		}
		if ct := w.Header().Get("Content-Type"); ct != mime {
			t.Errorf("%s: content type %q", format, ct)
		}
		if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''B%C3%A1o%20c%C3%A1o."+format) {
			t.Errorf("%s: content disposition %q", format, cd)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: cache control %q", format, w.Header().Get("Cache-Control"))
		}
	}
	path := "/api/v1/pages/" + p.ID + "/export.pdf"
	decode[errBody](t, bob.do(http.MethodGet, path, nil), http.StatusNotFound)
	decode[errBody](t, client{e: e}.do(http.MethodGet, path, nil), http.StatusUnauthorized)
	board := alice.createWith("Sơ đồ", `<script src="_rt/whiteboard@1.js"></script>`)
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+board.ID+"/export.pdf", nil), http.StatusNotFound)
	design := alice.createWith("Mẫu", `<script src="_rt/design@1.js"></script>`)
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+design.ID+"/export.png?artboard=nope", nil), http.StatusNotFound)
}

func TestExportBusyAndOff(t *testing.T) {
	fc := &fakeCapture{started: make(chan struct{}), gate: make(chan struct{})}
	e := newEnvWith(t, fc)
	alice := e.signIn("alice@example.test")
	p := alice.createPage("Báo cáo")
	done := make(chan int)
	go func() { done <- alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/export.png", nil).Code }()
	<-fc.started
	w := alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/export.pdf", nil)
	if b := decode[errBody](t, w, http.StatusTooManyRequests); b.Error != "Đang xuất một file khác" || w.Header().Get("Retry-After") != "10" {
		t.Errorf("busy: %q, Retry-After %q", b.Error, w.Header().Get("Retry-After"))
	}
	close(fc.gate)
	if code := <-done; code != http.StatusOK {
		t.Errorf("first export: %d", code)
	}

	off := newEnvWith(t, nil)
	bob := off.signIn("bob@example.test")
	q := bob.createPage("Báo cáo")
	if w := bob.do(http.MethodGet, "/api/v1/pages/"+q.ID+"/export.pdf", nil); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" {
		t.Errorf("off: %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	if w := bob.do(http.MethodGet, "/api/v1/pages/"+q.ID, nil); !strings.Contains(w.Body.String(), `"exports":[]`) {
		t.Errorf("off: page JSON %s", w.Body)
	}
}

// Apps have no artboard picker, so a design lists only pdf.
func TestExportsField(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.test")
	for html, want := range map[string]string{
		"<h1>hi</h1>": `"exports":["pdf","png"]`,
		`<script src="_rt/whiteboard@1.js"></script>`: `"exports":["png"]`,
		`<script src="_rt/sheet@1.js"></script>`:      `"exports":["png"]`,
		`<script src="_rt/design@1.js"></script>`:     `"exports":["pdf"]`,
		`<script src="_rt/note@1.js"></script>`:       `"exports":[]`,
	} {
		p := alice.createWith("T", html)
		if w := alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil); !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: page JSON lacks %s: %s", html, want, w.Body)
		}
		if w := alice.do(http.MethodGet, "/api/v1/pages", nil); !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: list lacks %s", html, want)
		}
		decode[pageBody](t, alice.do(http.MethodDelete, "/api/v1/pages/"+p.ID, nil), http.StatusNoContent)
		if w := alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil); !strings.Contains(w.Body.String(), `"exports":[]`) {
			t.Errorf("%s: trashed page JSON %s", html, w.Body)
		}
	}
}

func TestExportHeadDoesNotRender(t *testing.T) {
	fc := &fakeCapture{}
	e := newEnvWith(t, fc)
	alice := e.signIn("alice@example.test")
	p := alice.createPage("Báo cáo")
	for _, f := range []string{"pdf", "png"} {
		if w := alice.raw(http.MethodHead, "/api/v1/pages/"+p.ID+"/export."+f, nil, ""); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
			t.Errorf("HEAD %s: %d Allow %q", f, w.Code, w.Header().Get("Allow"))
		}
	}
	if fc.n != 0 {
		t.Errorf("HEAD captured %d times", fc.n)
	}
}

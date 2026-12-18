package content

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeData struct{ calls []string }

func (f *fakeData) ServeData(w http.ResponseWriter, r *http.Request, pageID, name string) {
	f.calls = append(f.calls, pageID+" "+name)
	w.WriteHeader(299)
}

func dataEnv(t *testing.T, data DataServer) (http.Handler, func(bool) string) {
	dir := t.TempDir()
	// A file at _data/tasks must never shadow the data route.
	if err := os.MkdirAll(filepath.Join(dir, "_data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "_data", "tasks"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	h := NewHandler(key, func(string, int, string) string { return dir }, nil, data, nil, nil, func() time.Time { return now })
	tok := func(public bool) string {
		return Sign(key, Token{PageID: testPageID, Version: 1, Exp: now.Add(time.Minute), Public: public})
	}
	return h, tok
}

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func jsonError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", rec.Body.String(), err)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	return body.Error
}

func TestDataRouteRefusesPublicToken(t *testing.T) {
	f := &fakeData{}
	h, tok := dataEnv(t, f)
	rec := serve(h, "GET", "/t/"+tok(true)+"/_data/tasks")
	if rec.Code != 403 {
		t.Fatalf("status %d", rec.Code)
	}
	if got := jsonError(t, rec); got != "data is not available through a public link" {
		t.Errorf("error %q", got)
	}
	if len(f.calls) != 0 {
		t.Errorf("data server called: %v", f.calls)
	}
}

func TestDataRoute(t *testing.T) {
	f := &fakeData{}
	h, tok := dataEnv(t, f)
	for _, m := range []string{"GET", "HEAD"} {
		if rec := serve(h, m, "/t/"+tok(false)+"/_data/tasks"); rec.Code != 299 {
			t.Fatalf("%s: status %d, body %q", m, rec.Code, rec.Body)
		}
	}
	if len(f.calls) != 2 || f.calls[0] != testPageID+" tasks" {
		t.Fatalf("calls %v", f.calls)
	}
	if rec := serve(h, "GET", "/t/garbage/_data/tasks"); rec.Code != 403 || jsonError(t, rec) == "" {
		t.Errorf("bad token: %d", rec.Code)
	}
	for _, name := range []string{"Tasks", "a/b", "", "-x", "%2E%2E"} {
		if rec := serve(h, "GET", "/t/"+tok(false)+"/_data/"+name); rec.Code != 404 {
			t.Errorf("name %q: status %d", name, rec.Code)
		}
	}
	if rec := serve(h, "POST", "/t/"+tok(false)+"/_data/tasks"); rec.Code != 405 {
		t.Errorf("POST: status %d", rec.Code)
	}
	if len(f.calls) != 2 {
		t.Errorf("unexpected calls %v", f.calls)
	}

	nilH, tok2 := dataEnv(t, nil)
	if rec := serve(nilH, "GET", "/t/"+tok2(false)+"/_data/tasks"); rec.Code != 404 || rec.Body.String() == "file" {
		t.Errorf("nil data server: status %d body %q", rec.Code, rec.Body)
	}
}

func TestDataRouteRefusesRenderToken(t *testing.T) {
	f := &fakeData{}
	h, _ := dataEnv(t, f)
	tok := Sign([]byte("k"), Token{PageID: testPageID, Version: 1, Exp: time.Unix(1_800_000_060, 0), Render: true, RenderFor: 1})
	if rec := serve(h, "GET", "/t/"+tok+"/_data/tasks"); rec.Code != 403 || len(f.calls) != 0 {
		t.Fatalf("status %d, calls %v", rec.Code, f.calls)
	}
}

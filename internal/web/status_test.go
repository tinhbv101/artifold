package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"teampages/internal/monitor"
)

func TestHealthzOnEveryHost(t *testing.T) {
	e := newTestEnv(t)
	for _, host := range []string{"localhost:8080", "127.0.0.1:18640", "localhost", "127.0.0.1:8081"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			r := httptest.NewRequest(method, "/healthz", nil)
			r.Host = host
			w := httptest.NewRecorder()
			e.srv.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s %s: %d %s", method, host, w.Code, w.Body)
			}
			if method == http.MethodHead {
				continue
			}
			var body map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["ok"] != true || body["version"] != "test" {
				t.Fatalf("%s: %s %v", host, w.Body, err)
			}
		}
	}
	for _, tt := range []struct{ method, host, path string }{
		{http.MethodGet, "evil.test", "/"},
		{http.MethodGet, "evil.test", "/healthz/x"},
		{http.MethodPost, "evil.test", "/healthz"},
	} {
		r := httptest.NewRequest(tt.method, tt.path, nil)
		r.Host = tt.host
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, r)
		if w.Code != http.StatusMisdirectedRequest {
			t.Fatalf("%s %s %s: %d", tt.method, tt.host, tt.path, w.Code)
		}
	}
}

func TestAdminStatus(t *testing.T) {
	e := newTestEnv(t)
	admin, user := e.login(t, "admin@example.com"), e.login(t, "user@x.com")
	if code := user.get("/admin/status").Code; code != http.StatusNotFound {
		t.Fatalf("non-admin code = %d", code)
	}
	if code := anonGet(e.srv, "/admin/status").Code; code != http.StatusFound {
		t.Fatalf("anonymous code = %d", code)
	}
	e.mon.Record(monitor.KindExport, errors.New("capture"))
	e.mon.Record(monitor.KindThumbs, nil)
	e.mon.ServerError("GET /a/{id}", 500)
	w := admin.get("/admin/status")
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("admin: %d %s", w.Code, body)
	}
	for _, want := range []string{"Tình trạng", "GET /a/{id}", "thất bại", "Người dùng", "Ảnh thu nhỏ", "Xuất file", "Thông báo đẩy", `href="/admin/status"`} {
		if !strings.Contains(body, want) {
			t.Errorf("status page lacks %q", want)
		}
	}
}

func TestServerErrorsRecorded(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	e.db.Close()
	if w := u.get("/a/abc"); w.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d", w.Code)
	}
	errs := e.mon.Snapshot().Errors
	if len(errs) != 1 || errs[0].Where != "GET /a/{id}" || errs[0].Status != 500 {
		t.Fatalf("errors = %+v", errs)
	}
}

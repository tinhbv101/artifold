package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/archive"
	"teampages/internal/auth"
	"teampages/internal/i18n"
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

func TestARequestTheBrowserGaveUpIsNotAServerError(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/offline", nil)
	r.Host = "localhost:8080"
	r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: u.sess})
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d", w.Code)
	}
	if errs := e.mon.Snapshot().Errors; len(errs) != 0 {
		t.Fatalf("errors = %+v", errs)
	}
}

func backupEnv(t *testing.T) (testEnv, *archive.Checker) {
	t.Helper()
	e := newTestEnv(t)
	dataDir := t.TempDir()
	c := archive.NewChecker(archive.Runner{DB: e.db, DataDir: dataDir, Dir: filepath.Join(dataDir, "backups")},
		func(string) (uint64, uint64, error) { return 1 << 40, 1 << 41, nil }, func(string, string) bool { return true })
	d := e.deps
	d.Backups = c
	e.srv = NewServer(d)
	return e, c
}

func TestBackupCheckOnTheStatusPage(t *testing.T) {
	e, c := backupEnv(t)
	admin, user := e.login(t, testCfg.AdminEmail), e.login(t, "user@x.com")
	if w := user.form("/admin/status/check-backup", url.Values{}); w.Code != http.StatusNotFound {
		t.Fatalf("member: %d", w.Code)
	}
	if c.Status(time.Now()).Running {
		t.Fatal("a member started a check")
	}
	if _, err := c.Run(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if w := admin.form("/admin/status/check-backup", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("admin: %d %s", w.Code, w.Body)
	}
	if body := admin.get("/admin/status").Body.String(); !strings.Contains(body, "Đang khôi phục thử") {
		t.Fatal("the running check is not shown")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Work(ctx); close(done) }()
	wait := func() {
		for end := time.Now().Add(20 * time.Second); c.Status(time.Now()).Running; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timed out")
			}
		}
	}
	defer func() { cancel(); <-done }()
	wait()
	if body := admin.get("/admin/status").Body.String(); !strings.Contains(body, "Khôi phục thử được") || strings.Contains(body, `role="alert"`) {
		t.Fatalf("good check: %s", body)
	}
	list, err := archive.List(c.Dir)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if err := os.Truncate(filepath.Join(c.Dir, list[0].Name), list[0].Bytes/2); err != nil {
		t.Fatal(err)
	}
	c.Request()
	wait()
	for _, p := range []string{"/", "/activity", "/admin/status"} {
		if body := admin.get(p).Body.String(); !strings.Contains(body, `role="alert"`) || !strings.Contains(body, "bị cắt cụt hoặc hỏng") {
			t.Errorf("%s lacks the warning", p)
		}
		if body := user.get(p).Body.String(); strings.Contains(body, "bị cắt cụt hoặc hỏng") {
			t.Errorf("%s warns a member", p)
		}
	}
}

func TestEveryBackupCheckCodeHasText(t *testing.T) {
	for _, code := range []string{archive.CheckOK, archive.CheckArchive, archive.CheckUnsafe, archive.CheckDatabase, archive.CheckForeignKeys,
		archive.CheckMigrate, archive.CheckFiles, archive.CheckNoBackup, archive.CheckNoDisk, archive.CheckTimeout, archive.CheckFailed, "stale"} {
		if !i18n.Has("status.check_" + code) {
			t.Errorf("no text for %q", code)
		}
	}
}

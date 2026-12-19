package web

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/importer"
	"teampages/internal/live"
)

func newImportEnv(t *testing.T, lim importer.Limits) (testEnv, *importer.Service) {
	t.Helper()
	e := newTestEnv(t)
	liveSrv := live.NewServer(live.NewStore(e.db, time.Now), e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, testKinds, time.Now)
	svc := importer.New(importer.Deps{Pages: e.ps, Live: liveSrv, AppOrigin: testCfg.AppOrigin, Limits: lim})
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Keys: e.keys, Pages: e.ps, Notify: e.notes, Monitor: e.mon,
		LiveLabels: live.Labels(testKinds), Import: svc})
	return e, svc
}

func importBody(t *testing.T, name, content string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(content))
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestImportRoutes(t *testing.T) {
	e, svc := newImportEnv(t, importer.DefaultLimits)
	c, other := e.login(t, "a@example.com"), e.login(t, "b@example.com")

	list := c.get("/")
	if !strings.Contains(list.Body.String(), `aria-label="Nhập trang từ tệp"`) || !strings.Contains(list.Body.String(), "/static/import.js") {
		t.Fatalf("list lacks the import button:\n%s", list.Body.String())
	}

	body, ctype := importBody(t, "ghi chú.md", "# Xin chào\n")
	if w := c.do(http.MethodPost, "/import", body, ctype, false); w.Code != http.StatusForbidden {
		t.Fatalf("no csrf: %d", w.Code)
	}
	body, ctype = importBody(t, "ghi chú.md", "# Xin chào\n")
	w := c.do(http.MethodPost, "/import", body, ctype, true, "X-Requested-With", "fetch")
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	if _, err := svc.Wait(context.Background(), c.user.ID); err != nil {
		t.Fatal(err)
	}
	w = c.get("/import")
	var st importer.Status
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.State != importer.StateDone || len(st.Created) != 1 || st.Created[0].Title != "ghi chú" {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
	if w := other.get("/import"); w.Code != http.StatusNotFound {
		t.Fatalf("other status: %d", w.Code)
	}
	if w := other.do(http.MethodPost, "/import/cancel", nil, "", true); w.Code != http.StatusNotFound {
		t.Fatalf("other cancel: %d", w.Code)
	}
	if w := c.do(http.MethodPost, "/import/cancel", nil, "", true); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d", w.Code)
	}
	body, ctype = importBody(t, "x.bin", "\x00\x01")
	if w := c.do(http.MethodPost, "/import", body, ctype, true); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "định dạng") {
		t.Fatalf("unknown format: %d %s", w.Code, w.Body.String())
	}
}

func TestImportUploadCap(t *testing.T) {
	lim := importer.DefaultLimits
	lim.Upload = 100
	e, _ := newImportEnv(t, lim)
	c := e.login(t, "a@example.com")
	body, ctype := importBody(t, "big.md", strings.Repeat("x", 200))
	if w := c.do(http.MethodPost, "/import", body, ctype, true); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d %s", w.Code, w.Body.String())
	}
}

func TestImportOffHidesButton(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "a@example.com")
	if strings.Contains(c.get("/").Body.String(), "Nhập trang từ tệp") {
		t.Fatal("import button shown while import is off")
	}
	if w := c.get("/import"); w.Code != http.StatusNotFound {
		t.Fatalf("route without service: %d", w.Code)
	}
}

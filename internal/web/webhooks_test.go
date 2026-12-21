package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/calfeed"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/notion"
	"teampages/internal/templates"
	"teampages/internal/webhooks"
)

func newHooksEnv(t *testing.T) testEnv {
	t.Helper()
	e := newTestEnv(t)
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	ls := live.NewStore(e.db, time.Now)
	liveSrv := live.NewServer(ls, e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, testKinds, time.Now)
	hooks := webhooks.New(webhooks.Deps{DB: e.db, Pages: e.ps, Live: liveSrv, Users: e.store, Sealer: sealer, Guard: ai.Guard{}, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	cal := calfeed.New(calfeed.Deps{DB: e.db, Pages: e.ps, Snapshot: ls.Snapshot, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Pages: e.ps, Notify: e.notes, Monitor: e.mon, Live: liveSrv, Webhooks: hooks, Calendar: cal})
	return e
}

var secretURL = regexp.MustCompile(`http://localhost:8080/(hooks/in|cal)/[0-9a-f]{64}(\.ics)?`)

func TestWebhookSettingsFlow(t *testing.T) {
	e := newHooksEnv(t)
	c := e.login(t, "owner@example.com")
	p, err := e.ps.Create(context.Background(), c.user, "Đơn hàng", templates.Shell(sheet.Kind.Name, "Đơn hàng", nil))
	if err != nil {
		t.Fatal(err)
	}
	w := c.get("/settings/webhooks")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Đơn hàng") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("settings: %d", w.Code)
	}
	w = c.form("/settings/webhooks/in", url.Values{"page_id": {p.ID}, "name": {"Cửa hàng"}, "columns": {"A = order.id\nB: note"}})
	hookURL := secretURL.FindString(w.Body.String())
	if w.Code != http.StatusOK || !strings.Contains(hookURL, "/hooks/in/") {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest(http.MethodPost, strings.TrimPrefix(hookURL, "http://localhost:8080"), strings.NewReader(`{"order":{"id":5},"note":"=2*2"}`))
	r.Host = "localhost:8080"
	hw := httptest.NewRecorder()
	e.srv.ServeHTTP(hw, r)
	if hw.Code != http.StatusOK {
		t.Fatalf("hook post: %d %s", hw.Code, hw.Body)
	}
	if again := c.get("/settings/webhooks").Body.String(); strings.Contains(again, hookURL) {
		t.Error("secret URL shown twice")
	}
	if w := c.form("/settings/webhooks/out", url.Values{"page_id": {p.ID}, "url": {"https://203.0.113.5/x"}, "events": {"page.created", "task.moved"}}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "whsec_") {
		t.Fatalf("out: %d %s", w.Code, w.Body)
	}
	if w := c.form("/settings/webhooks/out", url.Values{"page_id": {p.ID}, "url": {"http://203.0.113.5/x"}, "events": {"page.created"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("http out: %d", w.Code)
	}
	if w := c.get("/settings/webhooks/in/1/log"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Đã ghi") {
		t.Fatalf("log: %d %s", w.Code, w.Body)
	}
	other := e.login(t, "other@example.com")
	if w := other.get("/settings/webhooks/in/1/log"); w.Code != http.StatusNotFound {
		t.Fatalf("other log: %d", w.Code)
	}
	if w := other.form("/settings/webhooks/in/1/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Fatalf("other delete: %d", w.Code)
	}
	if w := c.form("/settings/webhooks/in/1/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := c.do(http.MethodPost, "/settings/webhooks/out/1/delete", strings.NewReader(""), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Fatalf("no csrf: %d", w.Code)
	}
}

func TestCalendarSettingsAndFeed(t *testing.T) {
	e := newHooksEnv(t)
	c := e.login(t, "owner@example.com")
	w := c.form("/settings/calendar/rotate", url.Values{})
	feed := secretURL.FindString(w.Body.String())
	if w.Code != http.StatusOK || !strings.HasSuffix(feed, ".ics") {
		t.Fatalf("rotate: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest(http.MethodGet, strings.TrimPrefix(feed, "http://localhost:8080"), nil)
	r.Host = "localhost:8080"
	fw := httptest.NewRecorder()
	e.srv.ServeHTTP(fw, r)
	if fw.Code != http.StatusOK || !strings.HasPrefix(fw.Body.String(), "BEGIN:VCALENDAR\r\n") {
		t.Fatalf("feed: %d %s", fw.Code, fw.Body)
	}
	if w := c.form("/settings/calendar/pinned", url.Values{"on": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("pinned: %d", w.Code)
	}
	if w := c.form("/settings/calendar/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", w.Code)
	}
	fw = httptest.NewRecorder()
	e.srv.ServeHTTP(fw, r)
	if fw.Code != http.StatusNotFound {
		t.Fatalf("revoked feed: %d", fw.Code)
	}
}

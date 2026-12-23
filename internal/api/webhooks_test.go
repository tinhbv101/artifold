package api

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/calfeed"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/webhooks"
)

func newHooksEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, testCfg.AdminEmail, testCfg.SessionTTL, time.Now)
	ps := pages.NewService(d, store, t.TempDir(),
		pages.Limits{MaxFileBytes: testCfg.MaxFileBytes, MaxVersionBytes: testCfg.MaxVersionBytes, MaxFiles: testCfg.MaxVersionFiles}, live.Markers(testKinds), time.Now)
	ls := live.NewStore(d, time.Now)
	liveSrv := live.NewServer(ls, live.NewHub(), liveAccess{ps}, testCfg.SigningKey, testKinds, time.Now)
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	hooks := webhooks.New(webhooks.Deps{DB: d, Pages: ps, Live: liveSrv, Users: store, Sealer: sealer, Guard: ai.Guard{}, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	cal := calfeed.New(calfeed.Deps{DB: d, Pages: ps, Snapshot: ls.Snapshot, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	h := New(Deps{Cfg: testCfg, Auth: store, Pages: ps, Live: liveSrv, Webhooks: hooks, Calendar: cal})
	return &env{t: t, h: h, store: store, ps: ps}
}

func TestWebhooksAPI(t *testing.T) {
	e := newHooksEnv(t)
	c := e.signIn("owner@x.com")
	u, _ := e.store.UserByID(t.Context(), c.id)
	p, err := e.ps.Create(t.Context(), u, "Đơn", templates.Shell(sheet.Kind.Name, "Đơn", nil))
	if err != nil {
		t.Fatal(err)
	}
	if w := (client{e: e}).do(http.MethodGet, "/api/v1/webhooks", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	in := decode[struct {
		Hook webhooks.Incoming `json:"hook"`
		URL  string            `json:"url"`
	}](t, c.do(http.MethodPost, "/api/v1/webhooks/incoming", map[string]any{"page_id": p.ID, "name": "Shop",
		"mapping": map[string]any{"columns": []map[string]string{{"col": "A", "path": "id"}}}}), http.StatusCreated)
	if !strings.HasPrefix(in.URL, testCfg.AppOrigin+"/hooks/in/") || in.Hook.Target != "sheet" {
		t.Fatalf("created = %+v", in)
	}
	rot := decode[struct{ URL string }](t, c.do(http.MethodPost, "/api/v1/webhooks/incoming/"+strconv.FormatInt(in.Hook.ID, 10)+"/rotate", nil), http.StatusOK)
	if rot.URL == in.URL {
		t.Error("rotate kept the URL")
	}
	out := decode[struct {
		Subscription webhooks.Outgoing `json:"subscription"`
		Secret       string            `json:"secret"`
	}](t, c.do(http.MethodPost, "/api/v1/webhooks/outgoing", map[string]any{"page_id": p.ID, "url": "https://203.0.113.5/hook", "events": []string{"page.versioned"}}), http.StatusCreated)
	if !strings.HasPrefix(out.Secret, "whsec_") {
		t.Fatalf("out = %+v", out)
	}
	if w := c.do(http.MethodPost, "/api/v1/webhooks/outgoing", map[string]any{"page_id": p.ID, "url": "https://127.0.0.1/hook", "events": []string{"page.versioned"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("private url: %d %s", w.Code, w.Body)
	}
	list := decode[struct {
		Incoming []webhooks.Incoming `json:"incoming"`
		Outgoing []webhooks.Outgoing `json:"outgoing"`
		Events   []string            `json:"events"`
	}](t, c.do(http.MethodGet, "/api/v1/webhooks", nil), http.StatusOK)
	if len(list.Incoming) != 1 || len(list.Outgoing) != 1 || len(list.Events) != 6 {
		t.Fatalf("list = %+v", list)
	}
	other := e.signIn("other@x.com")
	if w := other.do(http.MethodDelete, "/api/v1/webhooks/incoming/"+strconv.FormatInt(in.Hook.ID, 10), nil); w.Code != http.StatusNotFound {
		t.Errorf("other delete: %d", w.Code)
	}
	decode[[]webhooks.Delivery](t, c.do(http.MethodGet, "/api/v1/webhooks/outgoing/"+strconv.FormatInt(out.Subscription.ID, 10)+"/deliveries", nil), http.StatusOK)
	for _, path := range []string{"/api/v1/webhooks/incoming/" + strconv.FormatInt(in.Hook.ID, 10), "/api/v1/webhooks/outgoing/" + strconv.FormatInt(out.Subscription.ID, 10)} {
		if w := c.do(http.MethodDelete, path, nil); w.Code != http.StatusNoContent {
			t.Errorf("delete %s: %d", path, w.Code)
		}
	}
}

func TestCalendarAPI(t *testing.T) {
	e := newHooksEnv(t)
	c := e.signIn("owner@x.com")
	if f := decode[calfeed.Feed](t, c.do(http.MethodGet, "/api/v1/calendar", nil), http.StatusOK); f.On {
		t.Fatal("on by default")
	}
	got := decode[struct{ URL string }](t, c.do(http.MethodPost, "/api/v1/calendar/rotate", nil), http.StatusOK)
	if !strings.HasPrefix(got.URL, testCfg.AppOrigin+"/cal/") || !strings.HasSuffix(got.URL, ".ics") {
		t.Fatalf("url = %s", got.URL)
	}
	if f := decode[calfeed.Feed](t, c.do(http.MethodPut, "/api/v1/calendar", map[string]bool{"pinned_boards": true}), http.StatusOK); !f.On || !f.PinnedBoards {
		t.Fatalf("feed = %+v", f)
	}
	if w := c.do(http.MethodDelete, "/api/v1/calendar", nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
}

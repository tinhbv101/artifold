package api

import (
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func newAutomationsEnv(t *testing.T) *env {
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
	autos := automations.New(automations.Deps{DB: d, Pages: ps, Live: liveSrv, Users: store, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	h := New(Deps{Cfg: testCfg, Auth: store, Pages: ps, Live: liveSrv, Automations: autos})
	return &env{t: t, h: h, store: store, ps: ps}
}

func TestAutomationsAPI(t *testing.T) {
	e := newAutomationsEnv(t)
	c := e.signIn("owner@x.com")
	other := e.signIn("other@x.com")
	u, _ := e.store.UserByID(t.Context(), c.id)
	p, err := e.ps.Create(t.Context(), u, "Bảng", templates.Shell(tasks.Kind.Name, "Bảng", nil))
	if err != nil {
		t.Fatal(err)
	}
	if w := (client{e: e}).do(http.MethodGet, "/api/v1/automations", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	rule := map[string]any{"name": "Xong thì báo", "page_id": p.ID, "trigger": map[string]any{"type": "task.moved"},
		"conditions": []map[string]string{{"field": "to_column_title", "op": "equals", "value": "Xong"}},
		"actions":    []map[string]any{{"type": "move_card", "column": "Đang làm"}}}
	created := decode[automations.Rule](t, c.do(http.MethodPost, "/api/v1/automations", rule), http.StatusCreated)
	if created.ID == 0 || !created.Enabled {
		t.Fatalf("created = %+v", created)
	}
	if w := c.do(http.MethodPost, "/api/v1/automations", map[string]any{"name": "x", "page_id": p.ID, "trigger": map[string]any{"type": "nope"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad rule: %d %s", w.Code, w.Body)
	}
	path := "/api/v1/automations/" + strconv.FormatInt(created.ID, 10)
	if w := other.do(http.MethodGet, path, nil); w.Code != http.StatusNotFound {
		t.Fatalf("other reads: %d", w.Code)
	}
	rule["name"] = "Đổi"
	if got := decode[automations.Rule](t, c.do(http.MethodPut, path, rule), http.StatusOK); got.Name != "Đổi" {
		t.Fatalf("put = %+v", got)
	}
	if w := c.do(http.MethodPost, path+"/disable", nil); w.Code != http.StatusNoContent {
		t.Fatalf("disable: %d %s", w.Code, w.Body)
	}
	list := decode[struct {
		Rules    []automations.Rule   `json:"rules"`
		Triggers []automations.Option `json:"triggers"`
	}](t, c.do(http.MethodGet, "/api/v1/automations", nil), http.StatusOK)
	if len(list.Rules) != 1 || list.Rules[0].Enabled || len(list.Triggers) == 0 {
		t.Fatalf("list = %+v", list)
	}
	runs := decode[struct {
		Runs []automations.Run `json:"runs"`
	}](t, c.do(http.MethodGet, path+"/runs", nil), http.StatusOK)
	if runs.Runs == nil {
		t.Fatal("runs is null")
	}
	if w := c.do(http.MethodDelete, path, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
}

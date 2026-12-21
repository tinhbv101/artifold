package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/forges"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestForgeSettingsFlow(t *testing.T) {
	e := newTestEnv(t)
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	kinds := append(slices.Clone(testKinds), tasks.Kind)
	e.ps = pages.NewService(e.db, e.store, t.TempDir(),
		pages.Limits{MaxFileBytes: testCfg.MaxFileBytes, MaxVersionBytes: testCfg.MaxVersionBytes, MaxFiles: testCfg.MaxVersionFiles}, live.Markers(kinds), time.Now)
	ls := live.NewStore(e.db, time.Now)
	liveSrv := live.NewServer(ls, e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, kinds, time.Now)
	fg := forges.New(forges.Deps{DB: e.db, Pages: e.ps, Live: liveSrv, Snapshot: ls.Snapshot, Sealer: sealer, Guard: ai.Guard{}, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Pages: e.ps, Notify: e.notes, Monitor: e.mon, Live: liveSrv, Forges: fg})
	c := e.login(t, "owner@example.com")
	p, err := e.ps.Create(context.Background(), c.user, "Sprint", templates.Shell(tasks.Kind.Name, "Sprint", nil))
	if err != nil {
		t.Fatal(err)
	}
	if w := c.get("/settings/forges"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Sprint") {
		t.Fatalf("settings: %d", w.Code)
	}
	if w := c.form("/settings/forges/token", url.Values{"provider": {"github"}, "token": {"ghp_abcdefgh12345678"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	body := c.get("/settings/forges").Body.String()
	if strings.Contains(body, "ghp_abcdefgh") || !strings.Contains(body, "…5678") {
		t.Fatal("token shown or hint missing")
	}
	if w := c.form("/settings/forges/token", url.Values{"provider": {"gitlab"}, "token": {"glpat-12345678"}, "base_url": {"https://127.0.0.1"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("private gitlab base: %d", w.Code)
	}
	w := c.form("/settings/forges/hooks", url.Values{"page_id": {p.ID}, "column": {"Xong"}})
	hookURL := regexp.MustCompile(`http://localhost:8080/hooks/forge/[0-9a-f]{64}`).FindString(w.Body.String())
	if w.Code != http.StatusOK || hookURL == "" || !strings.Contains(w.Body.String(), "fhsec_") {
		t.Fatalf("hook: %d", w.Code)
	}
	secret := regexp.MustCompile(`fhsec_[0-9a-f]{64}`).FindString(w.Body.String())
	r := httptest.NewRequest(http.MethodPost, strings.TrimPrefix(hookURL, "http://localhost:8080"),
		strings.NewReader(`{"object_kind":"merge_request","object_attributes":{"action":"merge","url":"https://gitlab.com/g/p/-/merge_requests/1"}}`))
	r.Host = "localhost:8080"
	r.Header.Set("X-Gitlab-Token", secret)
	hw := httptest.NewRecorder()
	e.srv.ServeHTTP(hw, r)
	if hw.Code != http.StatusOK {
		t.Fatalf("hook post: %d %s", hw.Code, hw.Body)
	}
	if strings.Contains(c.get("/settings/forges").Body.String(), hookURL) {
		t.Error("hook URL shown twice")
	}
	if w := c.form("/settings/forges/token/github/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete token: %d", w.Code)
	}
}

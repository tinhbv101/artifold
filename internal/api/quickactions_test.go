package api

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func newQuickEnv(t *testing.T) (*env, *live.Server) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	kinds := append(append([]live.Kind{}, testKinds...), tasks.Kind)
	store := auth.NewStore(d, testCfg.AdminEmail, testCfg.SessionTTL, time.Now)
	ps := pages.NewService(d, store, t.TempDir(),
		pages.Limits{MaxFileBytes: testCfg.MaxFileBytes, MaxVersionBytes: testCfg.MaxVersionBytes, MaxFiles: testCfg.MaxVersionFiles}, live.Markers(kinds), time.Now)
	liveSrv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps}, testCfg.SigningKey, kinds, time.Now)
	h := New(Deps{Cfg: testCfg, Auth: store, Pages: ps, Live: liveSrv})
	return &env{t: t, h: h, store: store, ps: ps}, liveSrv
}

func TestQuickReviewDecision(t *testing.T) {
	e, _ := newQuickEnv(t)
	owner, rev, other := e.signIn("owner@example.test"), e.signIn("rev@example.test"), e.signIn("other@example.test")
	p := owner.createPage("Đề án")
	ownerUser := auth.User{ID: owner.id, Email: "owner@example.test"}
	for _, email := range []string{"rev@example.test", "other@example.test"} {
		if err := e.ps.SetShare(t.Context(), ownerUser, p.ID, email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	if w := owner.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/review", map[string]any{"reviewers": []string{"rev@example.test"}}); w.Code != http.StatusCreated {
		t.Fatalf("request: %d %s", w.Code, w.Body)
	}
	round := func(n string) string { return "/api/v1/pages/" + p.ID + "/review/rounds/" + n + "/decide" }

	if w := (client{e: e}).do(http.MethodPost, round("1"), map[string]any{"decision": "approved"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := other.do(http.MethodPost, round("1"), map[string]any{"decision": "approved"}); w.Code != http.StatusForbidden {
		t.Fatalf("not a reviewer: %d %s", w.Code, w.Body)
	}
	if w := rev.do(http.MethodPost, round("x"), map[string]any{"decision": "approved"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad round: %d", w.Code)
	}
	if w := rev.do(http.MethodPost, round("2"), map[string]any{"decision": "approved"}); w.Code != http.StatusConflict {
		t.Fatalf("future round: %d %s", w.Code, w.Body)
	}
	if w := rev.do(http.MethodPost, round("1"), map[string]any{"decision": "changes"}); w.Code != http.StatusOK {
		t.Fatalf("changes without note: %d %s", w.Code, w.Body)
	}
	got := decode[struct {
		Status string
		Rounds []struct {
			Round     int
			Reviewers []struct{ Decision, Note string }
		}
	}](t, rev.do(http.MethodPost, round("1"), map[string]any{"decision": "changes", "note": "Sửa tiêu đề"}), http.StatusOK)
	if got.Status != "changes" || got.Rounds[0].Reviewers[0].Note != "Sửa tiêu đề" {
		t.Fatalf("changes = %+v", got)
	}

	if w := owner.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/review", map[string]any{"reviewers": []string{"rev@example.test"}}); w.Code != http.StatusCreated {
		t.Fatalf("second request: %d %s", w.Code, w.Body)
	}
	if w := rev.do(http.MethodPost, round("1"), map[string]any{"decision": "approved"}); w.Code != http.StatusConflict {
		t.Fatalf("stale round: %d %s", w.Code, w.Body)
	}
	if w := rev.do(http.MethodPost, round("2"), map[string]any{"decision": "approved"}); w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
}

func cardColumn(t *testing.T, ls *live.Server, uid int64, pageID, card string) string {
	t.Helper()
	v, err := ls.View(t.Context(), uid, pageID, tasks.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	b := tasks.Load(v.Records)
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			if c.ID == card {
				return col.ID
			}
		}
	}
	return ""
}

func TestQuickTaskDone(t *testing.T) {
	e, ls := newQuickEnv(t)
	owner, viewer := e.signIn("owner@example.test"), e.signIn("viewer@example.test")
	u, _ := e.store.UserByID(t.Context(), owner.id)
	seed := []byte(`{"columns":[{"title":"Cần làm"},{"title":"Hoàn tất","done":1},{"title":"Lưu"}],"cards":[{"column":0,"title":"Viết"},{"column":2,"title":"Cũ"}]}`)
	p, err := e.ps.Create(t.Context(), u, "Bảng", templates.Shell(tasks.Kind.Name, "Bảng", seed))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(t.Context(), u, p.ID, "viewer@example.test", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	done := func(card string) string { return "/api/v1/pages/" + p.ID + "/tasks/cards/" + card + "/done" }

	if w := viewer.do(http.MethodPost, done("card1"), nil); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", w.Code, w.Body)
	}
	if w := owner.do(http.MethodPost, done("nope"), nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown card: %d %s", w.Code, w.Body)
	}
	for range 2 {
		if w := owner.do(http.MethodPost, done("card1"), nil); w.Code != http.StatusNoContent {
			t.Fatalf("done: %d %s", w.Code, w.Body)
		}
		if col := cardColumn(t, ls, owner.id, p.ID, "card1"); col != "col2" {
			t.Fatalf("card1 in %q", col)
		}
	}

	noDone := []byte(`{"columns":[{"title":"A"},{"title":"Xong","done":0}],"cards":[{"column":0,"title":"Viết"}]}`)
	p2, err := e.ps.Create(t.Context(), u, "Bảng 2", templates.Shell(tasks.Kind.Name, "Bảng 2", noDone))
	if err != nil {
		t.Fatal(err)
	}
	if w := owner.do(http.MethodPost, "/api/v1/pages/"+p2.ID+"/tasks/cards/card1/done", nil); w.Code != http.StatusConflict {
		t.Fatalf("no done column: %d %s", w.Code, w.Body)
	}
	if col := cardColumn(t, ls, owner.id, p2.ID, "card1"); col != "col1" {
		t.Fatalf("card moved to %q", col)
	}

	plain := owner.createPage("Trang")
	if w := owner.do(http.MethodPost, "/api/v1/pages/"+plain.ID+"/tasks/cards/card1/done", nil); w.Code != http.StatusNotFound {
		t.Fatalf("not a board: %d %s", w.Code, w.Body)
	}
}

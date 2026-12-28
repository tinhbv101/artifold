package calfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
)

type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Email, err
}

type env struct {
	svc   *Service
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	meets *teamevents.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{tasks.Kind, doc.Kind}
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), time.Now)
	ls := live.NewStore(d, time.Now)
	srv := live.NewServer(ls, live.NewHub(), liveAccess{ps, users}, []byte("test signing key"), kinds, time.Now)
	now := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	svc := New(Deps{DB: d, Pages: ps, Snapshot: ls.Snapshot, AppOrigin: "https://app.example.test", Now: func() time.Time { return now }})
	e := &env{svc: svc, users: users, ps: ps, live: srv}
	e.meets = newMeets(e, svc.d.Now)
	svc.d.Events = e.meets
	return e
}

func (e *env) user(t *testing.T, email, name string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := e.users.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.users.UpsertUser(ctx, email, name, "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) get(tok, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/cal/"+tok+".ics", nil)
	r.SetPathValue("file", tok+".ics")
	r.RemoteAddr = ip + ":1000"
	w := httptest.NewRecorder()
	e.svc.ServeICS(w, r)
	return w
}

func TestFeedListsAssignedDueCardsAndRechecksAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com", "Chủ")
	an := e.user(t, "an@example.com", "An")
	seed := `{"columns":[{"title":"Cần làm"},{"title":"Xong"}],"cards":[` +
		`{"column":0,"title":"Nộp báo cáo, bản cuối","due":"2026-12-24"},{"column":0,"title":"Không hạn"},{"column":1,"title":"Đã xong","due":"2026-12-20"},{"column":0,"title":"Của người khác","due":"2026-12-25"}]}`
	p, err := e.ps.Create(ctx, owner, "Dự án Sông Hồng", templates.Shell(tasks.Kind.Name, "Dự án Sông Hồng", []byte(seed)))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	v, err := e.live.View(ctx, owner.ID, p.ID, tasks.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	b := tasks.Load(v.Records)
	var ops []live.Op
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			if c.Title != "Của người khác" {
				ops = append(ops, live.Op{Op: "patch", Coll: "cards", ID: c.ID, Fields: map[string]json.RawMessage{"assignees": json.RawMessage(fmt.Sprintf("[%d]", an.ID))}})
			}
		}
	}
	if _, err := e.live.Update(ctx, owner.ID, p.ID, tasks.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
		t.Fatal(err)
	}
	if f, _ := e.svc.Feed(ctx, an.ID); f.On {
		t.Fatal("feed on before creating it")
	}
	tok, err := e.svc.Rotate(ctx, an.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(e.svc.URL(tok), "/cal/"+tok+".ics") {
		t.Errorf("url = %s", e.svc.URL(tok))
	}
	w := e.get(tok, "198.51.100.1")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/calendar") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("get: %d %v", w.Code, w.Header())
	}
	if strings.Count(body, "BEGIN:VEVENT") != 2 || !strings.Contains(body, "SUMMARY:Nộp báo cáo\\, bản cuối") || !strings.Contains(body, "SUMMARY:✓ Đã xong") ||
		strings.Contains(body, "Không hạn") || strings.Contains(body, "Của người khác") || !strings.Contains(body, "X-WR-CALNAME:Việc của An") {
		t.Fatalf("body:\n%s", body)
	}
	first := body[strings.Index(body, "UID:"):]
	if e.get(tok, "198.51.100.1").Body.String()[strings.Index(body, "UID:"):][:60] != first[:60] {
		t.Error("UIDs not stable")
	}
	if strings.Index(body, "20261220") > strings.Index(body, "20261224") {
		t.Error("events not sorted by date")
	}
	if err := e.ps.RemoveShare(ctx, owner, p.ID, an.Email); err != nil {
		t.Fatal(err)
	}
	if body := e.get(tok, "198.51.100.1").Body.String(); strings.Contains(body, "BEGIN:VEVENT") {
		t.Fatalf("lost access but still listed:\n%s", body)
	}
	tok2, err := e.svc.Rotate(ctx, an.ID)
	if err != nil || tok2 == tok {
		t.Fatal(err)
	}
	if w := e.get(tok, "198.51.100.1"); w.Code != http.StatusNotFound {
		t.Errorf("old token: %d", w.Code)
	}
	if err := e.svc.Revoke(ctx, an.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.get(tok2, "198.51.100.1"); w.Code != http.StatusNotFound {
		t.Errorf("revoked token: %d", w.Code)
	}
}

func TestFeedPinnedBoards(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com", "Chủ")
	seed := `{"columns":[{"title":"Cần làm"}],"cards":[{"column":0,"title":"Việc chung","due":"2026-12-30"}]}`
	p, err := e.ps.Create(ctx, owner, "Bảng chung", templates.Shell(tasks.Kind.Name, "Bảng chung", []byte(seed)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.live.View(ctx, owner.ID, p.ID, tasks.Kind.Name); err != nil {
		t.Fatal(err)
	}
	tok, err := e.svc.Rotate(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.get(tok, "198.51.100.1").Body.String(), "Việc chung") {
		t.Fatal("unassigned card listed without the pinned option")
	}
	if err := e.svc.SetPinned(ctx, owner.ID, true); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.get(tok, "198.51.100.1").Body.String(), "Việc chung") {
		t.Fatal("card of an unpinned board listed")
	}
	if err := e.ps.Pin(ctx, owner, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.get(tok, "198.51.100.1").Body.String(), "Việc chung") {
		t.Fatal("pinned board card missing")
	}
	if f, _ := e.svc.Feed(ctx, owner.ID); !f.On || !f.PinnedBoards {
		t.Errorf("feed = %+v", f)
	}
}

func TestFeedRateLimitAndBadTokens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := e.user(t, "u@example.com", "U")
	tok, err := e.svc.Rotate(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w := e.get("nope", "198.51.100.1"); w.Code != http.StatusNotFound {
		t.Errorf("bad token: %d", w.Code)
	}
	e.svc.perIP = ratelimit.New(1, time.Minute, time.Now)
	if w := e.get(tok, "198.51.100.2"); w.Code != http.StatusOK {
		t.Fatalf("first: %d", w.Code)
	}
	if w := e.get(tok, "198.51.100.2"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second: %d", w.Code)
	}
}

package forges

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notion"
	"teampages/internal/pages"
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

type seen struct {
	method, path, auth, gitlab string
}

// fakeForge answers the GitHub and GitLab REST endpoints the client reads and refuses anything but GET.
type fakeForge struct {
	mu   sync.Mutex
	hits []seen
	srv  *httptest.Server
}

func newFakeForge(t *testing.T) *fakeForge {
	f := &fakeForge{}
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits = append(f.hits, seen{r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization"), r.Header.Get("PRIVATE-TOKEN")})
		f.mu.Unlock()
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.EscapedPath() {
		case "/repos/acme/app/pulls/12":
			reply(w, map[string]any{"state": "closed", "merged": true, "title": "Sửa đăng nhập", "head": map[string]any{"sha": "abc123"}})
		case "/repos/acme/app/commits/abc123/check-runs":
			reply(w, map[string]any{"check_runs": []map[string]any{{"status": "completed", "conclusion": "success"}, {"status": "completed", "conclusion": "skipped"}}})
		case "/repos/acme/app/commits/abc123/status":
			reply(w, map[string]any{"state": "success", "total_count": 1})
		case "/repos/acme/app/pulls/12/reviews":
			reply(w, []map[string]any{{"user": map[string]any{"login": "a"}, "state": "APPROVED"}, {"user": map[string]any{"login": "b"}, "state": "CHANGES_REQUESTED"},
				{"user": map[string]any{"login": "b"}, "state": "APPROVED"}, {"user": map[string]any{"login": "a"}, "state": "COMMENTED"}})
		case "/gl/api/v4/projects/grp%2Fsub%2Fsvc/merge_requests/3":
			reply(w, map[string]any{"state": "opened", "title": "Thêm API", "head_pipeline": map[string]any{"status": "failed"}})
		case "/gl/api/v4/projects/grp%2Fsub%2Fsvc/merge_requests/3/approvals":
			reply(w, map[string]any{"approved_by": []map[string]any{{"user": map[string]any{"id": 1}}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeForge) got() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.hits...)
}

func (f *fakeForge) host() string { return strings.TrimPrefix(f.srv.URL, "https://") }

type env struct {
	svc   *Service
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	store *live.Store
	forge *fakeForge
	now   time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{tasks.Kind}
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), time.Now)
	ls := live.NewStore(d, time.Now)
	srv := live.NewServer(ls, live.NewHub(), liveAccess{ps, users}, []byte("test signing key"), kinds, time.Now)
	sealer, err := notion.NewSealer([]byte("test signing key"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeForge(t)
	e := &env{users: users, ps: ps, live: srv, store: ls, forge: f, now: time.Unix(1766300000, 0)}
	e.svc = New(Deps{DB: d, Pages: ps, Live: srv, Snapshot: ls.Snapshot, Sealer: sealer, Guard: ai.Guard{AllowPrivate: true}, Client: f.srv.Client(),
		GitHubAPI: f.srv.URL, AppOrigin: "https://app.example.test", Now: func() time.Time { return e.now }})
	return e
}

func (e *env) user(t *testing.T, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := e.users.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) board(t *testing.T, u auth.User, links ...string) pages.Page {
	t.Helper()
	p, err := e.ps.Create(context.Background(), u, "Bảng", templates.Shell(tasks.Kind.Name, "Bảng", []byte(`{"cards":[{"column":0,"title":"A"},{"column":1,"title":"B"}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	var list []tasks.Link
	for _, l := range links {
		list = append(list, tasks.Link{URL: l})
	}
	raw, _ := json.Marshal(list)
	_, err = e.live.Update(context.Background(), u.ID, p.ID, tasks.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "cards", ID: "card2", Fields: map[string]json.RawMessage{"links": raw}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) cards(t *testing.T, u auth.User, pageID, column string) []tasks.Card {
	t.Helper()
	v, err := e.live.View(context.Background(), u.ID, pageID, tasks.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	return tasks.Load(v.Records).Cards(column)
}

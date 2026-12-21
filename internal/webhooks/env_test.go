package webhooks

import (
	"context"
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
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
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

type env struct {
	svc   *Service
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	store *live.Store
	now   time.Time
	mu    sync.Mutex
	waits []time.Duration
}

func newEnv(t *testing.T, client *http.Client, guard ai.Guard) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind}
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), time.Now)
	ls := live.NewStore(d, time.Now)
	srv := live.NewServer(ls, live.NewHub(), liveAccess{ps, users}, []byte("test signing key"), kinds, time.Now)
	sealer, err := notion.NewSealer([]byte("test signing key"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{users: users, ps: ps, live: srv, store: ls, now: time.Unix(1766300000, 0)}
	e.svc = New(Deps{DB: d, Pages: ps, Live: srv, Users: users, Sealer: sealer, Guard: guard, Client: client,
		AppOrigin: "https://app.example.test", Now: func() time.Time { return e.now },
		After: func(time.Duration, func()) {}})
	e.svc.d.After = func(d time.Duration, f func()) {
		e.mu.Lock()
		e.waits = append(e.waits, d)
		e.mu.Unlock()
		go f()
	}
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

func (e *env) page(t *testing.T, u auth.User, kind, title, seed string) pages.Page {
	t.Helper()
	var b []byte
	if seed != "" {
		b = []byte(seed)
	}
	p, err := e.ps.Create(context.Background(), u, title, templates.Shell(kind, title, b))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) post(token, body, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/hooks/in/"+token, strings.NewReader(body))
	r.SetPathValue("token", token)
	r.RemoteAddr = ip + ":5000"
	w := httptest.NewRecorder()
	e.svc.ServeIncoming(w, r)
	return w
}

func (e *env) records(t *testing.T, pageID string) []live.Record {
	t.Helper()
	_, recs, err := e.store.Snapshot(context.Background(), pageID)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

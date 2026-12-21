package automations

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/db"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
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

type sent struct {
	page  string
	owner int64
	users []int64
	msg   string
}

type fakes struct {
	mu       sync.Mutex
	notes    []sent
	notices  []sent
	posts    []string
	hooks    []events.Event
	channels []channels.Channel
	hookErr  error
}

func (f *fakes) Automation(_ context.Context, pageID string, owner int64, users []int64, msg string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, sent{pageID, owner, users, msg})
	return len(users), nil
}

func (f *fakes) AutomationNotice(_ context.Context, owner int64, pageID, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notices = append(f.notices, sent{page: pageID, owner: owner, msg: msg})
	return nil
}

func (f *fakes) List(context.Context) ([]channels.Channel, error) { return f.channels, nil }

func (f *fakes) Post(_ context.Context, id int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.channels {
		if c.ID == id {
			f.posts = append(f.posts, text)
			return nil
		}
	}
	return pages.ErrNotFound
}

func (f *fakes) SendAutomation(_ context.Context, owner, id int64, ev events.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.hookErr != nil {
		return f.hookErr
	}
	f.hooks = append(f.hooks, ev)
	return nil
}

type env struct {
	svc   *Service
	users *auth.Store
	ps    *pages.Service
	live  *live.Server
	store *live.Store
	f     *fakes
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
	kinds := []live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind}
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers(kinds), time.Now)
	ls := live.NewStore(d, time.Now)
	srv := live.NewServer(ls, live.NewHub(), liveAccess{ps, users}, []byte("test signing key"), kinds, time.Now)
	e := &env{users: users, ps: ps, live: srv, store: ls, f: &fakes{}, now: time.Date(2026, 12, 21, 8, 0, 0, 0, Zone)}
	e.svc = New(Deps{DB: d, Pages: ps, Live: srv, Users: users, Notify: e.f, Channels: e.f, Webhooks: e.f,
		AppOrigin: "https://app.example.test", Now: func() time.Time { return e.now }})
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

func (e *env) board(t *testing.T, u auth.User, pageID string) *tasks.Board {
	t.Helper()
	v, err := e.live.View(context.Background(), u.ID, pageID, tasks.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	return tasks.Load(v.Records)
}

// drain runs every queued job now, on the test goroutine.
func (e *env) drain(t *testing.T) int {
	t.Helper()
	n := 0
	for {
		select {
		case j := <-e.svc.queue:
			e.svc.handle(context.Background(), j)
			n++
		default:
			return n
		}
	}
}

func (e *env) runs(t *testing.T, uid, id int64) []Run {
	t.Helper()
	runs, err := e.svc.Runs(context.Background(), uid, id)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

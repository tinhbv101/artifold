package livedata

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

const testToken = "secret-tok-0123456789"

var (
	dsA   = strings.Repeat("a", 32)
	dsB   = strings.Repeat("b", 32)
	dsBad = strings.Repeat("f", 32)
)

// logs captures every log line of the package's tests so TestTokenNeverLogged can inspect them.
var logs lockedBuffer

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestMain(m *testing.M) {
	log.SetOutput(&logs)
	code := m.Run()
	if strings.Contains(logs.String(), testToken) {
		fmt.Fprintln(os.Stderr, "FAIL: a log line contains the Notion token")
		code = 1
	}
	os.Exit(code)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// fakeNotion answers the four Notion endpoints the service uses.
type fakeNotion struct {
	onResolve func()
	srv       *httptest.Server
	queries   atomic.Int32
	mu        sync.Mutex
	queryFn   http.HandlerFunc // overrides the default query answer
	deny      map[string]bool  // data source ids whose query answers 404
	lastID    string           // data source id of the latest query
	props     []string         // filter_properties of the latest query
}

func (f *fakeNotion) last() string { f.mu.Lock(); defer f.mu.Unlock(); return f.lastID }

func (f *fakeNotion) lastProps() []string { f.mu.Lock(); defer f.mu.Unlock(); return f.props }

func (f *fakeNotion) setQuery(fn http.HandlerFunc) { f.mu.Lock(); f.queryFn = fn; f.mu.Unlock() }
func (f *fakeNotion) denyID(id string)             { f.mu.Lock(); f.deny[id] = true; f.mu.Unlock() }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func newFakeNotion(t *testing.T) *fakeNotion {
	f := &fakeNotion{deny: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "Bearer secret-slow" {
			<-r.Context().Done()
			return
		}
		if !strings.HasPrefix(auth, "Bearer secret-") {
			writeJSON(w, 401, map[string]string{"code": "unauthorized", "message": "bad token " + auth})
			return
		}
		writeJSON(w, 200, map[string]any{"bot": map[string]any{"workspace_name": "Acme"}})
	})
	mux.HandleFunc("GET /v1/data_sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		if f.onResolve != nil {
			f.onResolve()
		}
		writeJSON(w, 200, map[string]any{"id": r.PathValue("id"), "title": []any{map[string]any{"plain_text": "Tasks"}}})
	})
	mux.HandleFunc("GET /v1/databases/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]string{"code": "object_not_found"})
	})
	mux.HandleFunc("POST /v1/data_sources/{id}/query", func(w http.ResponseWriter, r *http.Request) {
		f.queries.Add(1)
		f.mu.Lock()
		fn, denied := f.queryFn, f.deny[r.PathValue("id")]
		f.lastID = r.PathValue("id")
		f.props = r.URL.Query()["filter_properties"]
		f.mu.Unlock()
		switch {
		case denied:
			writeJSON(w, 404, map[string]string{"code": "object_not_found", "message": "Could not find " + testToken})
		case fn != nil:
			fn(w, r)
		default:
			writeJSON(w, 200, queryAnswer)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

var queryAnswer = map[string]any{
	"results": []any{map[string]any{
		"id": "r1", "url": "https://www.notion.so/r1", "created_time": "2026-12-01T00:00:00.000Z",
		"last_edited_time": "2026-12-02T00:00:00.000Z",
		"properties": map[string]any{
			"Name":   map[string]any{"type": "title", "title": []any{map[string]any{"plain_text": "Ship v2"}}},
			"Points": map[string]any{"type": "number", "number": 5},
		},
	}},
	"has_more": false, "next_cursor": nil,
}

type env struct {
	svc   *Service
	ps    *pages.Service
	users *auth.Store
	db    *sql.DB
	fake  *fakeNotion
	clock *clock
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)}
	users := auth.NewStore(d, "admin@example.com", time.Hour, c.now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 22, MaxFiles: 100}, nil, c.now)
	sealer, err := notion.NewSealer([]byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeNotion(t)
	svc := NewService(d, ps, &notion.Client{BaseURL: fake.srv.URL}, sealer, c.now)
	return &env{svc: svc, ps: ps, users: users, db: d, fake: fake, clock: c}
}

func (e *env) user(t *testing.T, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := e.users.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.users.UpsertUser(ctx, email, email, "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) page(t *testing.T, owner auth.User) string {
	t.Helper()
	p, err := e.ps.Create(context.Background(), owner, "Board", []pages.File{{Path: "index.html", Data: []byte("<h1>hi</h1>")}})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func (e *env) connect(t *testing.T, u auth.User) {
	t.Helper()
	if _, err := e.svc.Connect(context.Background(), u, testToken); err != nil {
		t.Fatalf("Connect: %v", err)
	}
}

func (e *env) add(t *testing.T, u auth.User, pageID, name, dsID string) {
	t.Helper()
	if _, err := e.svc.AddSource(context.Background(), u, pageID, SourceInput{Name: name, Notion: dsID}); err != nil {
		t.Fatalf("AddSource %s: %v", name, err)
	}
}

// ownerWithSource returns a connected owner's page with one source "tasks".
func (e *env) ownerWithSource(t *testing.T) (auth.User, string) {
	t.Helper()
	owner := e.user(t, "owner@example.com")
	e.connect(t, owner)
	id := e.page(t, owner)
	e.add(t, owner, id, "tasks", dsA)
	return owner, id
}

func (e *env) get(pageID, name string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.svc.ServeData(rec, httptest.NewRequest("GET", "/t/x/_data/"+name, nil), pageID, name)
	return rec
}

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body %q: %v", rec.Body.String(), err)
	}
	return body.Error
}

package web

import (
	"context"
	"database/sql"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/api"
	"teampages/internal/apikey"
	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/dailyreport"
	"teampages/internal/db"
	"teampages/internal/export"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/livedata"
	"teampages/internal/monitor"
	"teampages/internal/notify"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/pageviews"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/thumbs"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/workload"
)

const appCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https://*.googleusercontent.com http://127.0.0.1:8081; frame-src http://127.0.0.1:8081 blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://accounts.google.com artifold:"

var testCfg = config.Config{
	AppOrigin: "http://localhost:8080", ContentOrigin: "http://127.0.0.1:8081",
	GoogleClientID: "id", GoogleClientSecret: "secret", AdminEmail: "admin@example.com",
	SigningKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
	ContentTokenTTL: 15 * time.Minute, MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxVersionFiles: 20,
}

type testEnv struct {
	srv     http.Handler
	store   *auth.Store
	ps      *pages.Service
	keys    *apikey.Service
	dataDir string
	db      *sql.DB
	hub     *live.Hub
	thumb   *fakeThumbs
	notes   *notify.Store
	mon     *monitor.Monitor
	views   *pageviews.Recorder
	live    *live.Server
	deps    Deps
}

// fakeThumbs reports every version thumbnail as rendered unless has is false, and live ones only when live is true.
type fakeThumbs struct{ has, live bool }

func (f *fakeThumbs) Rev(_ string, _ int, live bool) int64 {
	if (live && f.live) || (!live && f.has) {
		return 1
	}
	return 0
}

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	return newTestEnvWith(t, &fakeCapture{})
}

// newTestEnvWith exports through fc; nil turns export off.
func newTestEnvWith(t *testing.T, fc *fakeCapture) testEnv {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cfg := testCfg
	store := auth.NewStore(d, cfg.AdminEmail, cfg.SessionTTL, time.Now)
	g, err := auth.NewGoogle(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(dir, "data")
	ps := pages.NewService(d, store, dataDir,
		pages.Limits{MaxFileBytes: cfg.MaxFileBytes, MaxVersionBytes: cfg.MaxVersionBytes, MaxFiles: cfg.MaxVersionFiles}, live.Markers(testKinds), time.Now)
	ch := content.NewHandler(cfg.SigningKey, ps.FileOnDisk, nil, nil, nil, ps.PublicGenValid, time.Now)
	keys := apikey.NewService(d, store, time.Now)
	sealer, err := notion.NewSealer(cfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	data := livedata.NewService(d, ps, &notion.Client{BaseURL: fakeNotion(t)}, sealer, time.Now)
	hub := live.NewHub()
	liveSrv := live.NewServer(live.NewStore(d, time.Now), hub, liveAccess{ps, store}, cfg.SigningKey, testKinds, time.Now)
	th := &fakeThumbs{has: true}
	var c thumbs.Capturer
	if fc != nil {
		c = fc
	}
	exp := export.New(c, export.Deps{
		Access: ps.Access,
		Design: func(ctx context.Context, uid int64, id string) ([]live.Record, error) {
			v, err := liveSrv.View(ctx, uid, id, design.Kind.Name)
			return v.Records, err
		},
		Sign: func(context.Context, pages.Page) (string, error) {
			return "http://content.example.test/t/x/index.html", nil
		},
	})
	notes := notify.NewStore(d, time.Now)
	apiH := api.New(api.Deps{Cfg: cfg, Auth: store, Keys: keys, Pages: ps, Live: liveSrv, Thumbs: th, Export: exp, Notify: notes})
	mon := monitor.New(monitor.Options{DB: d, DataDir: dir, Chrome: monitor.ChromeOK, Version: "test",
		Statfs: func(string) (uint64, uint64, error) { return 50, 100, nil }})
	al, zx := audit.New(d, time.Now), archive.NewExporter(d, archive.PageSource(ps, liveSrv), archive.MaxExportBytes, time.Now)
	ps.OnAudit(al.Record)
	store.OnAudit(al.Record)
	pv := pageviews.New(d, time.Now)
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: al.Record, Push: func([]notify.Note) {}})
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: store.AdminEmail(), Now: time.Now, Notify: notes, Audit: al.Record, Push: func([]notify.Note) {}})
	deps := Deps{Cfg: cfg, Auth: store, Google: g, Keys: keys, Pages: ps, Content: ch, API: apiH, Data: data, Hub: hub, Live: liveSrv, LiveLabels: live.Labels(testKinds), Thumbs: th, Export: exp, Notify: notes, Monitor: mon, Audit: al, ZipExport: zx, Views: pv, TeamTemplates: templates.NewTeam(d, ps, liveSrv, time.Now), Workload: workload.New(d, store, off, time.Now), TimeOff: off,
		Decisions: doc.NewDecisionIndex(d, store.AdminEmail(), liveSrv),
		Goals:     goals.New(goals.Deps{DB: d, Pages: ps, Live: liveSrv, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: al.Record, Push: func([]notify.Note) {}}),
		Agenda:    agenda.New(agenda.Deps{DB: d, Pages: ps, Live: liveSrv, Tasks: doc.NewTaskIndex(d), Notify: notes, Events: meets, TimeOff: off, Now: time.Now}), Glossary: glossary.New(d, ps, time.Now, al.Record), Events: meets}
	deps.Paths = paths.New(paths.Deps{DB: d, Events: meets, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: al.Record, Push: func([]notify.Note) {}})
	deps.Agenda = agenda.New(agenda.Deps{DB: d, Pages: ps, Live: liveSrv, Tasks: doc.NewTaskIndex(d), Notify: notes, Events: meets, TimeOff: off, Paths: deps.Paths, Now: time.Now})
	deps.Hours = timelog.New(timelog.Deps{DB: d, Live: liveSrv, People: deps.Workload.People, Now: time.Now})
	deps.Times = timechoice.New(timechoice.Deps{DB: d, Events: meets, TimeOff: off, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}})
	deps.Reports = dailyreport.New(dailyreport.Deps{DB: d, Events: meets, TimeOff: off, Pages: ps, Live: liveSrv, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}})
	return testEnv{NewServer(deps), store, ps, keys, dataDir, d, hub, th, notes, mon, pv, liveSrv, deps}
}

// liveAccess names users by email, as the app does for users without a name.
type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Email, err
}

func newTestServer(t *testing.T) (http.Handler, *auth.Store) {
	e := newTestEnv(t)
	return e.srv, e.store
}

func TestHostRouter(t *testing.T) {
	srv, _ := newTestServer(t)
	tests := []struct {
		name, host, path string
		wantCode         int
		wantLoc          string
		appHeaders       bool
	}{
		{"content host /login goes to content handler", "127.0.0.1:8081", "/login", http.StatusNotFound, "", false},
		{"content host bad token", "127.0.0.1:8081", "/t/bad/index.html", http.StatusForbidden, "", false},
		{"app root without session", "localhost:8080", "/", http.StatusFound, "/login", true},
		{"app login page", "LOCALHOST:8080", "/login", http.StatusOK, "", true},
		{"unknown host", "evil.test", "/", http.StatusMisdirectedRequest, "", false},
		{"api on app host needs a bearer", "localhost:8080", "/api/v1/me", http.StatusUnauthorized, "", true},
		{"api never served on content host", "127.0.0.1:8081", "/api/v1/me", http.StatusNotFound, "", false},
		{"mobile start checks the challenge", "localhost:8080", "/auth/mobile/start", http.StatusBadRequest, "", true},
		{"app host wrong port", "localhost:9999", "/", http.StatusMisdirectedRequest, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tt.path, nil)
			r.Host = tt.host
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, r)
			if w.Code != tt.wantCode || w.Header().Get("Location") != tt.wantLoc {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Header().Get("Location"), tt.wantCode, tt.wantLoc)
			}
			csp, xfo := w.Header().Get("Content-Security-Policy"), w.Header().Get("X-Frame-Options")
			if tt.appHeaders && (csp != appCSP || xfo != "DENY") {
				t.Fatalf("app headers: CSP %q XFO %q", csp, xfo)
			}
			if !tt.appHeaders && (csp == appCSP || xfo != "") {
				t.Fatalf("non-app response carries app headers: CSP %q XFO %q", csp, xfo)
			}
		})
	}
}

func TestLogout(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	tests := []struct {
		name       string
		goodToken  bool
		wantCode   int
		wantLogout bool
	}{
		{"wrong csrf token", false, http.StatusForbidden, false},
		{"valid", true, http.StatusSeeOther, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, store := newTestServer(t)
			ctx := context.Background()
			u, err := store.UpsertUser(ctx, "admin@example.com", "A", "")
			if err != nil {
				t.Fatal(err)
			}
			sess, err := store.CreateSession(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "/logout", nil)
			r.Host = "localhost:8080"
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
			if tt.goodToken {
				r.Header.Set("X-CSRF-Token", auth.CSRFToken(key, sess))
			} else {
				r.Header.Set("X-CSRF-Token", "bad")
			}
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, r)
			if w.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d", w.Code, tt.wantCode)
			}
			_, err = store.SessionUser(ctx, sess)
			if loggedOut := errors.Is(err, auth.ErrNoSession); loggedOut != tt.wantLogout {
				t.Fatalf("session deleted = %v, want %v (err %v)", loggedOut, tt.wantLogout, err)
			}
			if tt.wantLogout {
				c := w.Result().Cookies()
				if w.Header().Get("Location") != "/login" || len(c) != 1 || c[0].Name != auth.SessionCookie || c[0].MaxAge >= 0 {
					t.Fatalf("location %q cookies %+v", w.Header().Get("Location"), c)
				}
			}
		})
	}
}

func TestAppHardening(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	tests := []struct {
		path string
		want int
	}{
		{"/static/", http.StatusNotFound},
		{"/static/app.js", http.StatusOK},
		{"/login", http.StatusOK},
	}
	for _, tt := range tests {
		w := u.get(tt.path)
		if w.Code != tt.want || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: code %d nosniff %q", tt.path, w.Code, w.Header().Get("X-Content-Type-Options"))
		}
	}
	// A broken multipart body gets a fixed message, not the parser's detail.
	w := u.do(http.MethodPost, "/pages", strings.NewReader("--b\r\nbroken"), "multipart/form-data; boundary=b", true)
	if w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) == "" || strings.Contains(w.Body.String(), "EOF") {
		t.Fatalf("bad multipart: %d %q", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "dữ liệu tải lên không hợp lệ") {
		t.Fatalf("bad multipart body %q", w.Body)
	}
	// The upload form carries the limits app.js checks before sending.
	body := u.get("/new").Body.String()
	for _, attr := range []string{`data-max-files="20"`, `data-max-file-bytes="1048576"`, `data-max-version-bytes="2097152"`} {
		if !strings.Contains(body, attr) {
			t.Fatalf("new page lacks %s", attr)
		}
	}
}

func anonGet(srv http.Handler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = "localhost:8080"
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

// googleNext returns the next value the login page passes to /auth/google, or "" if none.
func googleNext(t *testing.T, body string) string {
	t.Helper()
	m := regexp.MustCompile(`href="(/auth/google[^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no sign-in link in %s", body)
	}
	u, err := url.Parse(html.UnescapeString(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("next")
}

func TestLoginKeepsSharedLink(t *testing.T) {
	srv, _ := newTestServer(t)
	w := anonGet(srv, "/a/abc?x=1")
	loc := w.Header().Get("Location")
	if w.Code != http.StatusFound || !strings.HasPrefix(loc, "/login?") {
		t.Fatalf("got %d %q", w.Code, loc)
	}
	if got := googleNext(t, anonGet(srv, loc).Body.String()); got != "/a/abc?x=1" {
		t.Fatalf("next = %q", got)
	}
	for _, bad := range []string{"//evil.com", "https://evil.com", `/\evil.com`} {
		if got := googleNext(t, anonGet(srv, "/login?next="+url.QueryEscape(bad)).Body.String()); got != "" {
			t.Errorf("next for %q = %q, want none", bad, got)
		}
	}
}

func TestCacheHeaders(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	if got := u.get("/static/app.js").Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("static Cache-Control %q", got)
	}
	if got := u.get("/static/").Header().Get("Cache-Control"); got != "" {
		t.Errorf("static dir Cache-Control %q", got)
	}
	if got := u.get("/keys").Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("/keys Cache-Control %q", got)
	}
	body := u.get("/").Body.String()
	for _, asset := range []string{"app.css", "htmx.min.js", "app.js", "alpine-csp.min.js"} {
		if !regexp.MustCompile(`"/static/` + regexp.QuoteMeta(asset) + `\?v=[0-9a-f]{12}"`).MatchString(body) {
			t.Errorf("layout references %s without a version", asset)
		}
	}
}

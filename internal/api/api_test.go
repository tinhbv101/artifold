package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/db"
	"teampages/internal/export"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/push"
	"teampages/internal/teamevents"
	"teampages/internal/thumbs"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/workload"
)

var testCfg = config.Config{
	AppOrigin: "http://localhost:8080", ContentOrigin: "http://127.0.0.1:8081", AdminEmail: "admin@x.com",
	SigningKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
	ContentTokenTTL: 15 * time.Minute, MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxVersionFiles: 20,
}

type env struct {
	t       *testing.T
	h       http.Handler
	store   *auth.Store
	keys    *apikey.Service
	thumb   *fakeThumbs
	ps      *pages.Service
	notes   *notify.Store
	devices *push.Store
	db      *sql.DB
}

// fakeThumbs reports every version thumbnail as rendered unless has is false, and live ones only when live is true.
type fakeThumbs struct{ has, live bool }

func (f *fakeThumbs) Rev(_ string, _ int, live bool) int64 {
	switch {
	case live && f.live:
		return 1_800_000_042
	case !live && f.has:
		return 1_800_000_041
	}
	return 0
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, &fakeCapture{})
}

// newEnvWith exports through fc; nil turns export off.
func newEnvWith(t *testing.T, fc *fakeCapture, opts ...func(*Deps)) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, testCfg.AdminEmail, testCfg.SessionTTL, time.Now)
	ps := pages.NewService(d, store, t.TempDir(),
		pages.Limits{MaxFileBytes: testCfg.MaxFileBytes, MaxVersionBytes: testCfg.MaxVersionBytes, MaxFiles: testCfg.MaxVersionFiles}, live.Markers(testKinds), time.Now)
	keys := apikey.NewService(d, store, time.Now)
	liveSrv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps}, testCfg.SigningKey, testKinds, time.Now)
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
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	devices := push.NewStore(d, time.Now)
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: store.AdminEmail(), Now: time.Now, Notify: notes, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	deps := Deps{Cfg: testCfg, Auth: store, Keys: keys, Pages: ps, Live: liveSrv, Thumbs: th, Export: exp, Notify: notes, Devices: devices, Workload: workload.New(d, store, off, time.Now), TimeOff: off,
		Decisions: doc.NewDecisionIndex(d, store.AdminEmail(), liveSrv),
		Goals:     goals.New(goals.Deps{DB: d, Pages: ps, Live: liveSrv, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}}),
		Agenda:    agenda.New(agenda.Deps{DB: d, Pages: ps, Live: liveSrv, Tasks: doc.NewTaskIndex(d), Notify: notes, Events: meets, Now: time.Now}), Glossary: glossary.New(d, ps, time.Now, audit.New(d, time.Now).Record), Events: meets}
	deps.Paths = paths.New(paths.Deps{DB: d, Events: meets, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	deps.Agenda = agenda.New(agenda.Deps{DB: d, Pages: ps, Live: liveSrv, Tasks: doc.NewTaskIndex(d), Notify: notes, Events: meets, Paths: deps.Paths, Now: time.Now})
	deps.Hours = timelog.New(timelog.Deps{DB: d, Live: liveSrv, People: deps.Workload.People, Now: time.Now})
	deps.Times = timechoice.New(timechoice.Deps{DB: d, Events: meets, TimeOff: off, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}})
	deps.Reports = reportService(d, ps, meets, off, notes, store)
	for _, o := range opts {
		o(&deps)
	}
	return &env{t, New(deps), store, keys, th, ps, notes, devices, d}
}

type client struct {
	e   *env
	id  int64
	tok string
}

// signIn whitelists the email and returns a client holding a fresh session token.
func (e *env) signIn(email string) client {
	e.t.Helper()
	ctx := context.Background()
	if err := e.store.AddAllowed(ctx, email); err != nil {
		e.t.Fatal(err)
	}
	u, err := e.store.UpsertUser(ctx, email, "Name "+email, "")
	if err != nil {
		e.t.Fatal(err)
	}
	tok, err := e.store.CreateSession(ctx, u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return client{e, u.ID, tok}
}

func (c client) raw(method, path string, body io.Reader, ctype string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, body)
	if c.tok != "" {
		r.Header.Set("Authorization", "Bearer "+c.tok)
	}
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	c.e.h.ServeHTTP(w, r)
	return w
}

func (c client) do(method, path string, body any) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	return c.raw(method, path, rd, "application/json")
}

// upload posts a multipart form; files maps the raw filename (with folders) to its content.
func (c client) upload(path string, fields map[string]string, field string, files map[string]string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for name, data := range files {
		fw, _ := mw.CreateFormFile(field, name)
		fw.Write([]byte(data))
	}
	mw.Close()
	return c.raw(http.MethodPost, path, &b, mw.FormDataContentType())
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder, wantCode int) T {
	t.Helper()
	var v T
	if w.Code != wantCode {
		t.Fatalf("status %d, want %d: %s", w.Code, wantCode, w.Body)
	}
	if wantCode == http.StatusNoContent {
		return v
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q", ct)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	return v
}

type errBody struct {
	Error          string `json:"error"`
	CurrentVersion int    `json:"current_version"`
}

type pageBody struct {
	ID, Title  string
	Version    int
	Owner      struct{ Email, Name string }
	Role       string
	Visibility string
	Pinned     bool
	DeletedAt  *string `json:"deleted_at"`
	UpdatedAt  string  `json:"updated_at"`
	ThumbURL   *string `json:"thumb_url"`
	ThumbRev   *int64  `json:"thumb_rev"`
	ExportURL  *string `json:"export_url"`
	Kind       string  `json:"kind"`
	FrameURL   string  `json:"frame_url"`
	RefreshMs  int64   `json:"refresh_after_ms"`
}

func (c client) createPage(title string) pageBody {
	c.e.t.Helper()
	return decode[pageBody](c.e.t, c.upload("/api/v1/pages", map[string]string{"title": title}, "files",
		map[string]string{"index.html": "<h1>hi</h1>"}), http.StatusCreated)
}

func TestBearerAuth(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	key, _, err := e.keys.Create(context.Background(), alice.id, "k")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, auth, cookie string
		want               int
	}{
		{"no credentials", "", "", http.StatusUnauthorized},
		{"session cookie only", "", alice.tok, http.StatusUnauthorized},
		{"api key as bearer", "Bearer " + key, "", http.StatusOK},
		{"revoked-looking key", "Bearer tp_00000000_x", "", http.StatusUnauthorized},
		{"wrong token", "Bearer nope", "", http.StatusUnauthorized},
		{"basic scheme", "Basic " + alice.tok, "", http.StatusUnauthorized},
		{"empty bearer", "Bearer ", "", http.StatusUnauthorized},
		{"valid", "Bearer " + alice.tok, "", http.StatusOK},
		{"lowercase scheme", "bearer " + alice.tok, "", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
			if tt.auth != "" {
				r.Header.Set("Authorization", tt.auth)
			}
			if tt.cookie != "" {
				r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: tt.cookie})
			}
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", w.Header().Get("Cache-Control"))
			}
			if tt.want != http.StatusOK {
				if b := decode[errBody](t, w, tt.want); b.Error != "unauthorized" {
					t.Fatalf("error = %q", b.Error)
				}
				return
			}
			me := decode[struct {
				ID                     int64
				Email, Name, AvatarURL string
				IsAdmin                bool `json:"is_admin"`
			}](t, w, http.StatusOK)
			if me.ID != alice.id || me.Email != "alice@x.com" || me.IsAdmin {
				t.Fatalf("me = %+v", me)
			}
		})
	}
}

func TestUnknownRouteIsJSON(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	if b := decode[errBody](t, alice.do(http.MethodGet, "/api/v1/nope", nil), http.StatusNotFound); b.Error == "" {
		t.Fatal("empty error")
	}
}

func s256(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestTokenExchangeAndLogout(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	verifier := strings.Repeat("v", 43)
	ctx := context.Background()
	anon := client{e: e}
	code, err := e.store.CreateMobileCode(ctx, alice.id, s256(verifier))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		body any
		want int
	}{
		{"bad json", "not an object", http.StatusBadRequest},
		{"wrong verifier burns the code", map[string]string{"code": code, "code_verifier": strings.Repeat("w", 43)}, http.StatusBadRequest},
		{"right verifier after a wrong one", map[string]string{"code": code, "code_verifier": verifier}, http.StatusBadRequest},
		{"unknown code", map[string]string{"code": "nope", "code_verifier": verifier}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if b := decode[errBody](t, anon.do(http.MethodPost, "/api/v1/auth/token", tt.body), tt.want); b.Error == "" {
				t.Fatal("empty error")
			}
		})
	}

	code, err = e.store.CreateMobileCode(ctx, alice.id, s256(verifier))
	if err != nil {
		t.Fatal(err)
	}
	got := decode[struct {
		Token string
		User  struct{ Email string }
	}](t, anon.do(http.MethodPost, "/api/v1/auth/token", map[string]string{"code": code, "code_verifier": verifier}), http.StatusOK)
	if got.Token == "" || got.User.Email != "alice@x.com" {
		t.Fatalf("token response = %+v", got)
	}
	decode[errBody](t, anon.do(http.MethodPost, "/api/v1/auth/token", map[string]string{"code": code, "code_verifier": verifier}), http.StatusBadRequest)

	phone := client{e, alice.id, got.Token}
	decode[struct{}](t, phone.do(http.MethodGet, "/api/v1/me", nil), http.StatusOK)
	decode[struct{}](t, phone.do(http.MethodDelete, "/api/v1/auth/session", nil), http.StatusNoContent)
	decode[errBody](t, phone.do(http.MethodGet, "/api/v1/me", nil), http.StatusUnauthorized)
	// Logging out the phone leaves the other session alone.
	decode[struct{}](t, alice.do(http.MethodGet, "/api/v1/me", nil), http.StatusOK)
}

func TestPageLifecycle(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")

	p := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Report"}, "files[]",
		map[string]string{"index.html": `<link href="css/a.css">`, "css/a.css": "h1{}"}), http.StatusCreated)
	if p.Title != "Report" || p.Version != 1 || p.Role != "owner" || p.Visibility != "private" || p.Owner.Email != "alice@x.com" ||
		p.Owner.Name != "Name alice@x.com" || p.ThumbURL == nil || !strings.HasPrefix(*p.ThumbURL, testCfg.ContentOrigin+"/t/") ||
		p.DeletedAt != nil || !strings.HasSuffix(p.UpdatedAt, "Z") {
		t.Fatalf("created page = %+v", p)
	}
	if _, err := time.Parse(time.RFC3339, p.UpdatedAt); err != nil {
		t.Fatalf("updated_at %q: %v", p.UpdatedAt, err)
	}

	detail := decode[pageBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil), http.StatusOK)
	if detail.ID != p.ID || !strings.HasPrefix(detail.FrameURL, testCfg.ContentOrigin+"/t/") || detail.RefreshMs != (14*time.Minute).Milliseconds() {
		t.Fatalf("detail = %+v", detail)
	}
	fu := decode[struct {
		URL       string
		RefreshMs int64 `json:"refresh_after_ms"`
	}](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/frame-url", nil), http.StatusOK)
	if !strings.HasPrefix(fu.URL, testCfg.ContentOrigin+"/t/") || fu.RefreshMs == 0 {
		t.Fatalf("frame-url = %+v", fu)
	}

	renamed := decode[pageBody](t, alice.do(http.MethodPatch, "/api/v1/pages/"+p.ID, map[string]string{"title": "Renamed"}), http.StatusOK)
	if renamed.Title != "Renamed" {
		t.Fatalf("rename = %+v", renamed)
	}
	decode[errBody](t, alice.do(http.MethodPatch, "/api/v1/pages/"+p.ID, map[string]string{"title": " "}), http.StatusBadRequest)

	v2 := decode[pageBody](t, alice.upload("/api/v1/pages/"+p.ID+"/versions", map[string]string{"base_version": "1", "title": "V2"}, "files",
		map[string]string{"index.html": "two"}), http.StatusOK)
	if v2.Version != 2 || v2.Title != "V2" {
		t.Fatalf("new version = %+v", v2)
	}
	conflict := decode[errBody](t, alice.upload("/api/v1/pages/"+p.ID+"/versions", map[string]string{"base_version": "1"}, "files",
		map[string]string{"index.html": "x"}), http.StatusConflict)
	if conflict.CurrentVersion != 2 {
		t.Fatalf("conflict = %+v", conflict)
	}
	decode[errBody](t, alice.upload("/api/v1/pages/"+p.ID+"/versions", nil, "files", map[string]string{"index.html": "x"}), http.StatusBadRequest)

	versions := decode[struct {
		Versions []struct {
			Version   int
			CreatedAt string `json:"created_at"`
			CreatedBy string `json:"created_by"`
			FrameURL  string `json:"frame_url"`
		}
	}](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/versions", nil), http.StatusOK)
	if len(versions.Versions) != 2 || versions.Versions[0].Version != 2 || versions.Versions[1].CreatedBy != "alice@x.com" ||
		versions.Versions[1].FrameURL == "" || versions.Versions[1].CreatedAt == "" {
		t.Fatalf("versions = %+v", versions)
	}
	if v3 := decode[pageBody](t, alice.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/versions/1/restore", nil), http.StatusOK); v3.Version != 3 {
		t.Fatalf("restore version = %+v", v3)
	}
	decode[errBody](t, alice.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/versions/x/restore", nil), http.StatusNotFound)

	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/pin", nil), http.StatusNoContent)
	second := alice.createPage("Second")
	list := decode[struct{ Pages []pageBody }](t, alice.do(http.MethodGet, "/api/v1/pages?tab=mine", nil), http.StatusOK)
	if len(list.Pages) != 2 || list.Pages[0].ID != p.ID || !list.Pages[0].Pinned || list.Pages[1].ID != second.ID {
		t.Fatalf("pinned first: %+v", list.Pages)
	}
	if q := decode[struct{ Pages []pageBody }](t, alice.do(http.MethodGet, "/api/v1/pages?q=SECOND", nil), http.StatusOK); len(q.Pages) != 1 {
		t.Fatalf("search = %+v", q.Pages)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+p.ID+"/pin", nil), http.StatusNoContent)

	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+p.ID, nil), http.StatusNoContent)
	trash := decode[struct{ Pages []pageBody }](t, alice.do(http.MethodGet, "/api/v1/pages?tab=trash", nil), http.StatusOK)
	if len(trash.Pages) != 1 || trash.Pages[0].DeletedAt == nil || trash.Pages[0].ThumbURL != nil {
		t.Fatalf("trash = %+v", trash.Pages)
	}
	if back := decode[pageBody](t, alice.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/restore", nil), http.StatusOK); back.DeletedAt != nil {
		t.Fatalf("restored = %+v", back)
	}

	if empty := alice.do(http.MethodGet, "/api/v1/pages?tab=shared", nil); !strings.Contains(empty.Body.String(), `"pages":[]`) {
		t.Fatalf("empty list must be [], got %s", empty.Body)
	}
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages?tab=bogus", nil), http.StatusBadRequest)
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages/missing", nil), http.StatusNotFound)
}

func TestUploadLimits(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	big := strings.Repeat("a", int(testCfg.MaxVersionBytes)+2<<20)
	decode[errBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Big"}, "files", map[string]string{"index.html": big}),
		http.StatusRequestEntityTooLarge)
	decode[errBody](t, alice.raw(http.MethodPatch, "/api/v1/pages/x", strings.NewReader(`{"title":"`+strings.Repeat("a", 70<<10)+`"}`),
		"application/json"), http.StatusRequestEntityTooLarge)
}

type sharingBody struct {
	Shares    []struct{ Email, Role string }
	TeamRole  string  `json:"team_role"`
	PublicURL *string `json:"public_url"`
}

func TestSharing(t *testing.T) {
	e := newEnv(t)
	alice, bob, carol := e.signIn("alice@x.com"), e.signIn("bob@x.com"), e.signIn("carol@x.com")
	p := alice.createPage("Doc")
	base := "/api/v1/pages/" + p.ID

	tests := []struct {
		name   string
		method string
		path   string
		body   any
		want   int
	}{
		{"internal role name rejected", http.MethodPut, "/shares", map[string]string{"email": "bob@x.com", "role": "edit"}, http.StatusBadRequest},
		{"owner role rejected", http.MethodPut, "/shares", map[string]string{"email": "bob@x.com", "role": "owner"}, http.StatusBadRequest},
		{"not whitelisted", http.MethodPut, "/shares", map[string]string{"email": "zed@x.com", "role": "viewer"}, http.StatusBadRequest},
		{"share as editor", http.MethodPut, "/shares", map[string]string{"email": "Bob@X.com", "role": "editor"}, http.StatusNoContent},
		{"team bogus", http.MethodPut, "/team-access", map[string]string{"role": "off"}, http.StatusBadRequest},
		{"team viewer", http.MethodPut, "/team-access", map[string]string{"role": "viewer"}, http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w := alice.do(tt.method, base+tt.path, tt.body); w.Code != tt.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tt.want, w.Body)
			}
		})
	}

	got := decode[sharingBody](t, alice.do(http.MethodGet, base+"/sharing", nil), http.StatusOK)
	if len(got.Shares) != 1 || got.Shares[0].Email != "bob@x.com" || got.Shares[0].Role != "editor" || got.TeamRole != "viewer" || got.PublicURL != nil {
		t.Fatalf("sharing = %+v", got)
	}
	if bp := decode[pageBody](t, bob.do(http.MethodGet, base, nil), http.StatusOK); bp.Role != "editor" || bp.Visibility != "team" {
		t.Fatalf("bob sees %+v", bp)
	}
	if cp := decode[pageBody](t, carol.do(http.MethodGet, base, nil), http.StatusOK); cp.Role != "viewer" {
		t.Fatalf("carol sees %+v", cp)
	}
	// Same statuses as the web: an editor is refused, a stranger to the page sees nothing.
	decode[errBody](t, bob.do(http.MethodGet, base+"/sharing", nil), http.StatusForbidden)
	decode[errBody](t, carol.do(http.MethodPut, base+"/shares", map[string]string{"email": "carol@x.com", "role": "editor"}), http.StatusForbidden)

	pub := decode[struct {
		PublicURL string `json:"public_url"`
	}](t, alice.do(http.MethodPut, base+"/public-link", nil), http.StatusOK)
	if !strings.HasPrefix(pub.PublicURL, testCfg.AppOrigin+"/p/") {
		t.Fatalf("public_url = %q", pub.PublicURL)
	}
	if got := decode[sharingBody](t, alice.do(http.MethodGet, base+"/sharing", nil), http.StatusOK); got.PublicURL == nil || *got.PublicURL != pub.PublicURL {
		t.Fatalf("sharing public_url = %v", got.PublicURL)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, base+"/public-link", nil), http.StatusNoContent)
	decode[struct{}](t, alice.do(http.MethodPut, base+"/team-access", map[string]string{"role": "none"}), http.StatusNoContent)
	if ap := decode[pageBody](t, alice.do(http.MethodGet, base, nil), http.StatusOK); ap.Visibility != "shared" {
		t.Fatalf("visibility = %q", ap.Visibility)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, base+"/shares/"+url.PathEscape("bob@x.com"), nil), http.StatusNoContent)
	decode[errBody](t, bob.do(http.MethodGet, base, nil), http.StatusNotFound)
	if ap := decode[pageBody](t, alice.do(http.MethodGet, base, nil), http.StatusOK); ap.Visibility != "private" {
		t.Fatalf("visibility = %q", ap.Visibility)
	}

	emails := decode[struct{ Emails []string }](t, alice.do(http.MethodGet, "/api/v1/emails?q=bo", nil), http.StatusOK)
	if strings.Join(emails.Emails, ",") != "bob@x.com" {
		t.Fatalf("emails = %v", emails.Emails)
	}
}

func TestComments(t *testing.T) {
	e := newEnv(t)
	alice, bob, carol := e.signIn("alice@x.com"), e.signIn("bob@x.com"), e.signIn("carol@x.com")
	p := alice.createPage("Doc")
	base := "/api/v1/pages/" + p.ID
	decode[struct{}](t, alice.do(http.MethodPut, base+"/shares", map[string]string{"email": "bob@x.com", "role": "viewer"}), http.StatusNoContent)

	type commentBody struct {
		ID        int64
		Body      string
		CreatedAt string `json:"created_at"`
		Author    struct{ Email, Name string }
		CanDelete bool `json:"can_delete"`
	}
	c := decode[commentBody](t, bob.do(http.MethodPost, base+"/comments", map[string]string{"body": "  hello  "}), http.StatusCreated)
	if c.ID == 0 || c.Body != "hello" || c.Author.Email != "bob@x.com" || c.Author.Name != "Name bob@x.com" || !c.CanDelete || c.CreatedAt == "" {
		t.Fatalf("comment = %+v", c)
	}
	decode[errBody](t, bob.do(http.MethodPost, base+"/comments", map[string]string{"body": ""}), http.StatusBadRequest)
	decode[errBody](t, carol.do(http.MethodPost, base+"/comments", map[string]string{"body": "x"}), http.StatusNotFound)

	list := decode[struct{ Comments []commentBody }](t, alice.do(http.MethodGet, base+"/comments", nil), http.StatusOK)
	if len(list.Comments) != 1 || !list.Comments[0].CanDelete {
		t.Fatalf("owner list = %+v", list)
	}
	cid := "/comments/" + jsonID(c.ID)
	decode[errBody](t, carol.do(http.MethodDelete, base+cid, nil), http.StatusNotFound)
	decode[errBody](t, bob.do(http.MethodDelete, base+"/comments/abc", nil), http.StatusNotFound)
	decode[struct{}](t, alice.do(http.MethodDelete, base+cid, nil), http.StatusNoContent)
}

func jsonID(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestKeys(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	type keyItem struct {
		ID         int64
		Name       string
		Prefix     string
		CreatedAt  string  `json:"created_at"`
		LastUsedAt *string `json:"last_used_at"`
		RevokedAt  *string `json:"revoked_at"`
	}
	created := decode[struct {
		Key  string
		Item keyItem
	}](t, alice.do(http.MethodPost, "/api/v1/keys", map[string]string{"name": "laptop"}), http.StatusCreated)
	if !strings.HasPrefix(created.Key, "tp_"+created.Item.Prefix) || created.Item.Name != "laptop" || created.Item.RevokedAt != nil {
		t.Fatalf("created = %+v", created)
	}
	decode[errBody](t, alice.do(http.MethodPost, "/api/v1/keys", map[string]string{"name": ""}), http.StatusBadRequest)
	list := decode[struct{ Keys []keyItem }](t, alice.do(http.MethodGet, "/api/v1/keys", nil), http.StatusOK)
	if len(list.Keys) != 1 || list.Keys[0].ID != created.Item.ID {
		t.Fatalf("keys = %+v", list)
	}
	path := "/api/v1/keys/" + jsonID(created.Item.ID)
	decode[errBody](t, bob.do(http.MethodDelete, path, nil), http.StatusNotFound)
	decode[struct{}](t, alice.do(http.MethodDelete, path, nil), http.StatusNoContent)
	if list := decode[struct{ Keys []keyItem }](t, alice.do(http.MethodGet, "/api/v1/keys", nil), http.StatusOK); list.Keys[0].RevokedAt == nil {
		t.Fatalf("not revoked: %+v", list)
	}
}

func TestWhitelist(t *testing.T) {
	e := newEnv(t)
	admin, alice := e.signIn("admin@x.com"), e.signIn("alice@x.com")
	type listBody struct {
		Allowed []struct {
			Email   string
			AddedAt string `json:"added_at"`
		}
		AdminEmail string `json:"admin_email"`
	}
	for _, path := range []string{"/api/v1/admin/whitelist"} {
		decode[errBody](t, alice.do(http.MethodGet, path, nil), http.StatusNotFound)
		decode[errBody](t, alice.do(http.MethodPost, path, map[string]string{"email": "x@x.com"}), http.StatusNotFound)
		decode[errBody](t, alice.do(http.MethodDelete, path+"/bob@x.com", nil), http.StatusNotFound)
	}
	decode[errBody](t, admin.do(http.MethodPost, "/api/v1/admin/whitelist", map[string]string{"email": "nope"}), http.StatusBadRequest)
	decode[struct{}](t, admin.do(http.MethodPost, "/api/v1/admin/whitelist", map[string]string{"email": " Dan@X.com "}), http.StatusNoContent)
	got := decode[listBody](t, admin.do(http.MethodGet, "/api/v1/admin/whitelist", nil), http.StatusOK)
	if got.AdminEmail != "admin@x.com" || len(got.Allowed) != 3 || got.Allowed[2].Email != "dan@x.com" || !strings.HasSuffix(got.Allowed[2].AddedAt, "Z") {
		t.Fatalf("whitelist = %+v", got)
	}
	decode[errBody](t, admin.do(http.MethodDelete, "/api/v1/admin/whitelist/admin@x.com", nil), http.StatusBadRequest)
	decode[struct{}](t, admin.do(http.MethodDelete, "/api/v1/admin/whitelist/alice@x.com", nil), http.StatusNoContent)
	// Removal revokes the user's sessions.
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/me", nil), http.StatusUnauthorized)
}

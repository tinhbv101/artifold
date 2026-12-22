package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/db"
)

func (e *env) scopedKey(email, scope string) client {
	e.t.Helper()
	c := e.signIn(email)
	key, _, err := e.keys.CreateScoped(context.Background(), c.id, scope, scope)
	if err != nil {
		e.t.Fatal(err)
	}
	return client{e, c.id, key}
}

func TestAPIKeyScopesOnBearerRoutes(t *testing.T) {
	e := newEnv(t)
	full := e.scopedKey("full@x.com", apikey.ScopeFull)
	read := e.scopedKey("read@x.com", apikey.ScopeRead)
	clips := e.scopedKey("clips@x.com", apikey.ScopeClips)
	folder := map[string]string{"name": "Thư mục"}
	tests := []struct {
		name   string
		c      client
		method string
		path   string
		body   any
		want   int
	}{
		{"full reads", full, http.MethodGet, "/api/v1/me", nil, http.StatusOK},
		{"full writes", full, http.MethodPost, "/api/v1/folders", folder, http.StatusCreated},
		{"read reads", read, http.MethodGet, "/api/v1/pages", nil, http.StatusOK},
		{"read cannot write", read, http.MethodPost, "/api/v1/folders", folder, http.StatusForbidden},
		{"read cannot delete", read, http.MethodDelete, "/api/v1/pages/x", nil, http.StatusForbidden},
		{"clips cannot read", clips, http.MethodGet, "/api/v1/me", nil, http.StatusForbidden},
		{"clips cannot write", clips, http.MethodPost, "/api/v1/folders", folder, http.StatusForbidden},
		{"keys cannot list keys", full, http.MethodGet, "/api/v1/keys", nil, http.StatusForbidden},
		{"keys cannot mint keys", full, http.MethodPost, "/api/v1/keys", map[string]string{"name": "x"}, http.StatusForbidden},
		{"bad key", client{e, 0, "tp_00000000_nope"}, http.MethodGet, "/api/v1/me", nil, http.StatusUnauthorized},
	}
	for _, tt := range tests {
		w := tt.c.do(tt.method, tt.path, tt.body)
		if w.Code != tt.want {
			t.Errorf("%s: %s %s = %d, want %d: %s", tt.name, tt.method, tt.path, w.Code, tt.want, w.Body)
		}
	}
	me := decode[map[string]any](t, read.do(http.MethodGet, "/api/v1/me", nil), http.StatusOK)
	if me["email"] != "read@x.com" {
		t.Fatalf("me = %v", me)
	}
}

func TestAPIKeyScopesOnClipRoutes(t *testing.T) {
	e := newClipEnv(t)
	read := e.scopedKey("read@x.com", apikey.ScopeRead)
	full := e.scopedKey("full@x.com", apikey.ScopeFull)
	clips := e.keyClient("clips@x.com")
	body := map[string]any{"title": "T", "markdown": "chào"}
	for name, tt := range map[string]struct {
		c      client
		method string
		want   int
	}{
		"read whoami":  {read, http.MethodGet, http.StatusOK},
		"read clip":    {read, http.MethodPost, http.StatusForbidden},
		"full clip":    {full, http.MethodPost, http.StatusCreated},
		"clips clip":   {clips, http.MethodPost, http.StatusCreated},
		"clips whoami": {clips, http.MethodGet, http.StatusOK},
	} {
		path, b := "/api/v1/clips", any(body)
		if tt.method == http.MethodGet {
			path, b = "/api/v1/clips/whoami", nil
		}
		if w := tt.c.do(tt.method, path, b); w.Code != tt.want {
			t.Errorf("%s = %d, want %d: %s", name, w.Code, tt.want, w.Body)
		}
	}
}

func TestCreateKeyScopeOverAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn("u@x.com")
	got := decode[struct {
		Key  string
		Item struct{ Scope string }
	}](t, c.do(http.MethodPost, "/api/v1/keys", map[string]string{"name": "ci", "scope": "read"}), http.StatusCreated)
	if got.Item.Scope != apikey.ScopeRead {
		t.Fatalf("item = %+v", got.Item)
	}
	def := decode[struct{ Item struct{ Scope string } }](t, c.do(http.MethodPost, "/api/v1/keys", map[string]string{"name": "x"}), http.StatusCreated)
	if def.Item.Scope != apikey.ScopeFull {
		t.Fatalf("default scope = %q", def.Item.Scope)
	}
	if w := c.do(http.MethodPost, "/api/v1/keys", map[string]string{"name": "x", "scope": "admin"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad scope = %d", w.Code)
	}
	list := decode[struct{ Keys []struct{ Scope string } }](t, c.do(http.MethodGet, "/api/v1/keys", nil), http.StatusOK)
	if len(list.Keys) != 2 || list.Keys[0].Scope != apikey.ScopeFull {
		t.Fatalf("list = %+v", list)
	}
}

func TestSessionTokenThatLooksLikeAKeyStillWorks(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, testCfg.AdminEmail, testCfg.SessionTTL, time.Now)
	ctx := context.Background()
	if err := store.AddAllowed(ctx, "u@x.com"); err != nil {
		t.Fatal(err)
	}
	u, err := store.UpsertUser(ctx, "u@x.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := store.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	lookalike := "tp_" + tok[3:]
	sum := sha256.Sum256([]byte(lookalike))
	if _, err := d.Exec(`UPDATE sessions SET token_hash = ? WHERE user_id = ?`, hex.EncodeToString(sum[:]), u.ID); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Cfg: testCfg, Auth: store, Keys: apikey.NewService(d, store, time.Now)})
	r := httptest.NewRequest(http.MethodGet, "/api/v1/templates", nil)
	r.Header.Set("Authorization", "Bearer "+lookalike)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"templates"`) {
		t.Fatalf("session token starting with tp_ = %d: %s", w.Code, w.Body)
	}
}

func TestSessionOnlyRoutesMatchTheSpec(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(Spec, &spec); err != nil {
		t.Fatal(err)
	}
	only := map[string]bool{}
	for path, ops := range spec.Paths {
		for method, raw := range ops {
			var op struct {
				Scopes   *[]string `json:"x-scopes"`
				Security *[]any    `json:"security"`
			}
			if json.Unmarshal(raw, &op) != nil || op.Scopes == nil || op.Security != nil {
				continue
			}
			r := httptest.NewRequest(strings.ToUpper(method), strings.NewReplacer("{", "", "}", "").Replace(path), nil)
			for _, scope := range apikey.Scopes {
				if got, want := scopeAllows(scope, r), slices.Contains(*op.Scopes, scope); got != want {
					t.Errorf("%s key on %s %s: allowed %v, the spec says %v", scope, method, path, got, want)
				}
			}
			if len(*op.Scopes) == 0 {
				only[strings.ToUpper(method)+" "+strings.TrimPrefix(path, "/api/v1")] = true
			}
		}
	}
	for _, route := range []string{"GET /admin/whitelist", "POST /admin/whitelist", "DELETE /admin/whitelist/{email}", "POST /push/devices", "POST /calendar/rotate",
		"POST /webhooks/incoming", "POST /webhooks/incoming/{hid}/rotate", "POST /webhooks/outgoing", "GET /keys", "POST /keys", "DELETE /keys/{id}"} {
		if !only[route] {
			t.Errorf("%s is not session-only in the spec", route)
		}
	}
}

func TestAdminKeyCannotManageTheTeam(t *testing.T) {
	e := newEnv(t)
	key := e.scopedKey(testCfg.AdminEmail, apikey.ScopeFull)
	if w := key.do(http.MethodGet, "/api/v1/admin/whitelist", nil); w.Code != http.StatusForbidden {
		t.Errorf("admin's key lists the whitelist: %d", w.Code)
	}
	if w := key.do(http.MethodPost, "/api/v1/admin/whitelist", map[string]string{"email": "new@x.com"}); w.Code != http.StatusForbidden {
		t.Errorf("admin's key adds a member: %d", w.Code)
	}
	if w := key.do(http.MethodPost, "/api/v1/push/devices", map[string]string{"platform": "fcm", "token": "x"}); w.Code != http.StatusForbidden {
		t.Errorf("a key registers a device: %d", w.Code)
	}
}

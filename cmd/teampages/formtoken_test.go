package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	livedb "teampages/internal/live/db"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestFormTokenNeverCarriesTheShellClaim(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	mal, _ := e.user(t, "mal@example.com")
	vic, vicSess := e.user(t, "vic@example.com")
	clean := templates.Shell(livedb.Kind.Name, "Dữ liệu", nil)
	secret := e.page(t, vic, "Lương", clean...)
	trap := e.page(t, mal, "Bẫy", scripted(templates.Shell("form", "Bẫy", nil))...)
	if err := e.a.pages.SetShare(ctx, mal, trap.ID, vic.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	link, err := e.a.pages.EnablePublicLink(ctx, mal, trap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.pages.NewVersion(ctx, mal, trap.ID, 1, templates.Shell("form", "Bẫy", nil), nil); err != nil {
		t.Fatal(err)
	}
	ask := func(path string) (string, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = appHost
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: vicSess})
		w := httptest.NewRecorder()
		e.a.handler.ServeHTTP(w, r)
		out := map[string]any{}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
		return tokenIn(t, out["url"].(string)), out
	}
	member, public := "/a/"+trap.ID+"/frame-url", "/p/"+link+"/frame-url"
	for _, tc := range []struct {
		path    string
		version int
	}{{member + "?v=1", 1}, {member + "?v=2", 2}, {member, 2}, {public, 2}} {
		raw, out := ask(tc.path)
		tok, err := content.Verify(e.key, raw, time.Now())
		if err != nil || tok.Shell || tok.Version != tc.version {
			t.Errorf("%s gave %+v %v, want version %s without the claim", tc.path, tok, err, strconv.Itoa(tc.version))
		}
		if _, ok := out["shell"]; ok {
			t.Errorf("%s tells the app to judge its shell", tc.path)
		}
		if status, _ := e.call(t, contentHost, "GET", "/t/"+raw+"/_live/refs?page="+secret.ID, "", ""); status != http.StatusForbidden {
			t.Errorf("%s token read the viewer's database: %d", tc.path, status)
		}
	}
	raw, out := ask(member + "?own=1")
	if tok, err := content.Verify(e.key, raw, time.Now()); err != nil || !tok.Shell || out["version"] != float64(2) || out["shell"] != true {
		t.Errorf("the app's own frame = %+v %v %v", tok, out, err)
	}
	if raw, _ := ask(member + "?own=1&v=1"); raw != "" {
		if tok, err := content.Verify(e.key, raw, time.Now()); err != nil || tok.Shell {
			t.Errorf("the scripted version = %+v %v", tok, err)
		}
	}
}

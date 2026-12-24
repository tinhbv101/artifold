package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func (e testEnv) loginGuest(t *testing.T, email string) client {
	t.Helper()
	ctx := context.Background()
	u, err := e.store.UpsertUser(ctx, email, "Khách Ngoài", "")
	if err != nil {
		t.Fatal(err)
	}
	if u, err = e.store.UserByID(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	sess, err := e.store.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return client{t, e.srv, e.ps, u, sess}
}

func TestGuestSeesOnlyInvitedPages(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	e.login(t, "colleague@x.com")
	invited, team := owner.create("Trang mời khách"), owner.create("Trang cả nhóm")
	if err := e.ps.SetTeamAccess(ctx, owner.user, team.ID, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetTeamAccess(ctx, owner.user, invited.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner.user, invited.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.AddComment(ctx, owner.user, invited.ID, "ghi chú của chủ trang"); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")

	home := g.get("/")
	body := home.Body.String()
	if home.Code != http.StatusOK || !strings.Contains(body, "Trang mời khách") || strings.Contains(body, "Trang cả nhóm") {
		t.Fatalf("guest list: %d %s", home.Code, body)
	}
	for _, leak := range []string{"owner@x.com", "colleague@x.com", `href="/new"`, `href="/keys"`, `href="/sites"`, "data-import-open"} {
		if strings.Contains(body, leak) {
			t.Errorf("guest list shows %q", leak)
		}
	}
	if w := g.get("/?owner=owner@x.com&tag=x&folder=999"); !strings.Contains(w.Body.String(), "Trang mời khách") {
		t.Error("guest list honours member filters")
	}
	view := g.get("/a/" + invited.ID)
	if view.Code != http.StatusOK || strings.Contains(view.Body.String(), "owner@x.com") || !strings.Contains(view.Body.String(), "ghi chú của chủ trang") {
		t.Fatalf("guest view: %d", view.Code)
	}
	if w := g.get("/a/" + team.ID); w.Code != http.StatusNotFound {
		t.Errorf("guest opens team page: %d", w.Code)
	}
	if w := g.form("/a/"+invited.ID+"/comments", url.Values{"body": {"chào"}}); w.Code != http.StatusForbidden {
		t.Errorf("view guest comments: %d", w.Code)
	}

	w := g.get("/a/" + invited.ID + "/people")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "@x.com") {
		t.Errorf("guest people: %d %s", w.Code, w.Body)
	}
	var out struct{ People []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.People) < 2 {
		t.Errorf("guest people = %s, %v", w.Body, err)
	}
	for _, leak := range []string{"@owner", "@colleague", "owner@", "colleague@", `"owner"`, `"colleague"`} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("guest people shows %q: %s", leak, w.Body)
		}
	}
	for _, p := range out.People {
		if tok, _ := p["token"].(string); !strings.HasPrefix(tok, "@~") {
			t.Errorf("guest people token = %v", p)
		}
	}
	if w := owner.get("/a/" + invited.ID + "/people"); !strings.Contains(w.Body.String(), "guest@out.test") {
		t.Errorf("member people misses the guest: %s", w.Body)
	}

	blocked := []*httptest.ResponseRecorder{
		g.get("/new"), g.get("/quick"), g.get("/keys"), g.get("/sites"), g.get("/emails?q=x"),
		g.get("/a/" + invited.ID + "/share"), g.get("/a/" + invited.ID + "/versions"), g.get("/a/" + invited.ID + "/guests"),
		g.get("/admin/whitelist"), g.get("/admin/guests"), g.get("/settings/ai"),
		g.form("/pages/template", url.Values{"template": {"blank"}}),
		g.form("/keys", url.Values{"name": {"k"}}),
		g.form("/a/"+invited.ID+"/guests", url.Values{"email": {"x@out.test"}, "role": {"view"}, "expires": {"2099-01-01"}}),
		g.form("/folders", url.Values{"name": {"f"}}),
		g.form("/views", url.Values{"name": {"v"}}),
		g.form("/export/pages.zip", url.Values{}),
	}
	for i, w := range blocked {
		if w.Code != http.StatusNotFound {
			t.Errorf("blocked route %d: %d", i, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	r.Host = "localhost:8080"
	r.Header.Set("Authorization", "Bearer "+g.sess)
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("guest session as API bearer: %d", rec.Code)
	}
	if w := g.form("/logout", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("guest logout: %d", w.Code)
	}
}

func TestGuestInviteDialog(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor, viewer := e.login(t, "owner@x.com"), e.login(t, "editor@x.com"), e.login(t, "viewer@x.com")
	p := owner.create("Trang")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/a/" + p.ID + "/guests"
	if w := viewer.get(base); w.Code != http.StatusForbidden {
		t.Errorf("viewer dialog: %d", w.Code)
	}
	if !strings.Contains(editor.get("/a/"+p.ID).Body.String(), `hx-get="`+base+`"`) {
		t.Error("editor view has no guest invite button")
	}
	exp := time.Now().Add(72 * time.Hour).Format("2006-01-02")
	expShown := time.Now().Add(72 * time.Hour).Format("02/01/2006")
	w := editor.form(base, url.Values{"email": {"Khach@Out.test"}, "role": {"comment"}, "expires": {exp}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "khach@out.test") || !strings.Contains(w.Body.String(), expShown) {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	if w := editor.form(base, url.Values{"email": {"viewer@x.com"}, "role": {"view"}, "expires": {exp}}); w.Code != http.StatusBadRequest {
		t.Errorf("invite member: %d", w.Code)
	}
	if w := editor.form(base, url.Values{"email": {"a@out.test"}, "role": {"view"}, "expires": {"hôm qua"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad date: %d", w.Code)
	}
	if w := owner.form(base+"/delete", url.Values{"email": {"khach@out.test"}}); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "khach@out.test") {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
}

func TestAdminGuestsPage(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, owner := e.login(t, "admin@example.com"), e.login(t, "owner@x.com")
	p := owner.create("Trang khách")
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	if w := owner.get("/admin/guests"); w.Code != http.StatusNotFound {
		t.Errorf("non-admin guests page: %d", w.Code)
	}
	body := admin.get("/admin/guests").Body.String()
	if !strings.Contains(body, "guest@out.test") || !strings.Contains(body, "Trang khách") || !strings.Contains(body, "owner@x.com") {
		t.Fatalf("admin guests page: %s", body)
	}
	if !strings.Contains(admin.get("/admin/whitelist").Body.String(), `href="/admin/guests"`) {
		t.Error("admin menu has no guests link")
	}
	if w := admin.form("/admin/guests/delete", url.Values{"email": {"guest@out.test"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("revoke all: %d %s", w.Code, w.Body)
	}
	if w := g.get("/"); w.Code != http.StatusFound {
		t.Errorf("revoked guest still signed in: %d", w.Code)
	}
}

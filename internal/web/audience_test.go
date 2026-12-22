package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/pages"
)

var confirmField = regexp.MustCompile(`name="confirm" value="([0-9a-f]{16})"`)

func TestWideningActionsShowAConfirmForm(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, owner, other := e.login(t, "admin@example.com"), e.login(t, "owner@example.com"), e.login(t, "other@example.com")
	w, err := e.ps.CreateWorkspace(ctx, admin.user, "Kín")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, w.ID, owner.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	p := owner.create("Trang")
	if err := e.ps.MoveToWorkspace(ctx, owner.user, p.ID, w.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetTeamAccess(ctx, owner.user, p.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	ask := owner.do(http.MethodPost, "/a/"+p.ID+"/workspace", strings.NewReader("workspace="), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	m := confirmField.FindStringSubmatch(ask.Body.String())
	if ask.Code != http.StatusOK || m == nil || !strings.Contains(ask.Body.String(), `hx-target="#share-body"`) || !strings.Contains(ask.Body.String(), `name="workspace"`) {
		t.Fatalf("leaving the workspace = %d %s", ask.Code, ask.Body)
	}
	if w := other.get("/a/" + p.ID); w.Code != http.StatusNotFound {
		t.Fatalf("the page opened before the confirm: %d", w.Code)
	}
	if w := owner.form("/a/"+p.ID+"/workspace", url.Values{"workspace": {""}, "confirm": {m[1]}}); w.Code != http.StatusOK {
		t.Fatalf("confirmed move = %d %s", w.Code, w.Body)
	}
	if w := other.get("/a/" + p.ID); w.Code != http.StatusOK {
		t.Fatalf("after the confirm = %d", w.Code)
	}

	child := owner.create("Con")
	if err := e.ps.SetInherit(ctx, owner.user, child.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.Delete(ctx, owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.Restore(ctx, owner.user, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	r := owner.fetchForm("/a/"+child.ID+"/parent", url.Values{"parent": {p.ID}})
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("nesting = %d", r.StatusCode)
	}
	page := owner.form("/a/"+child.ID+"/parent", url.Values{"parent": {p.ID}})
	m = confirmField.FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusConflict || m == nil {
		t.Fatalf("nesting without scripts = %d %s", page.Code, page.Body)
	}
	if w := owner.form("/a/"+child.ID+"/parent", url.Values{"parent": {p.ID}, "confirm": {m[1]}}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmed nesting = %d", w.Code)
	}
	if w := owner.form("/a/"+p.ID+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	restore := owner.form("/a/"+p.ID+"/restore", url.Values{})
	m = confirmField.FindStringSubmatch(restore.Body.String())
	if restore.Code != http.StatusConflict || m == nil || !strings.Contains(restore.Body.String(), "người quyền mở") {
		t.Fatalf("restoring a parent = %d %s", restore.Code, restore.Body)
	}
	if w := owner.form("/a/"+p.ID+"/restore", url.Values{"confirm": {m[1]}}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmed restore = %d", w.Code)
	}
}

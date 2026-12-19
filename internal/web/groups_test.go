package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestAdminGroupsAndWorkspaces(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, user, other := e.login(t, "admin@example.com"), e.login(t, "user@x.com"), e.login(t, "other@x.com")
	for _, w := range []interface{ Result() *http.Response }{
		user.get("/admin/groups"),
		user.form("/admin/groups", url.Values{"name": {"x"}}),
		user.get("/admin/workspaces"),
		user.form("/admin/workspaces", url.Values{"name": {"x"}}),
	} {
		if code := w.Result().StatusCode; code != http.StatusNotFound {
			t.Fatalf("non-admin code = %d", code)
		}
	}
	if w := admin.form("/admin/groups", url.Values{"name": {"Kế toán"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("create group: %d %s", w.Code, w.Body)
	}
	gs, _ := e.ps.Groups(ctx)
	gid := strconv.FormatInt(gs[0].ID, 10)
	if w := admin.form("/admin/groups/"+gid+"/members", url.Values{"email": {"nobody@x.com"}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown member: %d", w.Code)
	}
	if w := admin.form("/admin/groups/"+gid+"/members", url.Values{"email": {"User@x.com"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add member: %d %s", w.Code, w.Body)
	}
	if body := admin.get("/admin/groups").Body.String(); !strings.Contains(body, "Kế toán") || !strings.Contains(body, "user@x.com") {
		t.Errorf("groups page: %s", body)
	}

	if w := admin.form("/admin/workspaces", url.Values{"name": {"Dự án A"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("create workspace: %d %s", w.Code, w.Body)
	}
	ws, _ := e.ps.Workspaces(ctx, admin.user)
	wid := strconv.FormatInt(ws[0].ID, 10)
	if w := admin.form("/admin/workspaces/"+wid+"/members", url.Values{"group": {gid}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add group member: %d %s", w.Code, w.Body)
	}
	if body := admin.get("/admin/workspaces").Body.String(); !strings.Contains(body, "Dự án A") || !strings.Contains(body, "Kế toán") {
		t.Errorf("workspaces page: %s", body)
	}

	p := user.create("Trang dự án")
	base := "/a/" + p.ID
	if w := user.form(base+"/workspace", url.Values{"workspace": {wid}}); w.Code != http.StatusOK {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	if w := user.form(base+"/team-access", url.Values{"role": {"view"}}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Dự án A") {
		t.Fatalf("team access: %d %s", w.Code, w.Body)
	}
	if w := other.get(base); w.Code != http.StatusNotFound {
		t.Errorf("non-member opens workspace page: %d", w.Code)
	}
	if body := user.get("/?tab=mine&workspace=" + wid).Body.String(); !strings.Contains(body, "Trang dự án") || !strings.Contains(body, "Tất cả không gian") {
		t.Errorf("workspace switcher list: %s", body)
	}
	if body := other.get("/?tab=mine").Body.String(); strings.Contains(body, "Dự án A") {
		t.Error("non-member sees the workspace in the switcher")
	}

	q := other.create("Trang riêng")
	qbase := "/a/" + q.ID
	if w := other.form(qbase+"/group-shares", url.Values{"group": {gid}, "role": {"edit"}}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Kế toán") {
		t.Fatalf("group share: %d %s", w.Code, w.Body)
	}
	if got, err := e.ps.Get(ctx, user.user, q.ID); err != nil || got.MyRole.String() != "edit" {
		t.Errorf("group member role = %v, %v", got.MyRole, err)
	}
	if w := user.form(qbase+"/group-shares", url.Values{"group": {gid}, "role": {"view"}}); w.Code != http.StatusForbidden {
		t.Errorf("editor shares with group: %d", w.Code)
	}
	if w := other.form(qbase+"/group-shares", url.Values{"group": {gid}, "role": {"off"}}); w.Code != http.StatusOK {
		t.Fatalf("group unshare: %d %s", w.Code, w.Body)
	}
	if _, err := e.ps.Get(ctx, user.user, q.ID); err == nil {
		t.Error("access kept after group unshare")
	}
	if w := admin.form("/admin/workspaces/"+wid+"/delete", url.Values{}); w.Code != http.StatusBadRequest {
		t.Errorf("delete non-empty workspace: %d", w.Code)
	}
}

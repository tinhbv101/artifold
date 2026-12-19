package api

import (
	"context"
	"net/http"
	"strconv"
	"testing"
)

func TestGroupsAndWorkspacesAPI(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, alice, bob := e.signIn(testCfg.AdminEmail), e.signIn("alice@x.com"), e.signIn("bob@x.com")
	adminUser, err := e.store.UserByID(ctx, admin.id)
	if err != nil {
		t.Fatal(err)
	}
	g, err := e.ps.CreateGroup(ctx, adminUser, "Kế toán")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddGroupMember(ctx, adminUser, g.ID, bob.id); err != nil {
		t.Fatal(err)
	}
	w, err := e.ps.CreateWorkspace(ctx, adminUser, "Dự án")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, adminUser, w.ID, alice.id, 0); err != nil {
		t.Fatal(err)
	}

	groups := decode[struct {
		Groups []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Members int    `json:"members"`
		} `json:"groups"`
	}](t, alice.do(http.MethodGet, "/api/v1/groups", nil), http.StatusOK)
	if len(groups.Groups) != 1 || groups.Groups[0].Name != "Kế toán" || groups.Groups[0].Members != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	spaces := decode[struct {
		Workspaces []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"workspaces"`
	}](t, alice.do(http.MethodGet, "/api/v1/workspaces", nil), http.StatusOK)
	if len(spaces.Workspaces) != 1 || spaces.Workspaces[0].ID != w.ID {
		t.Fatalf("workspaces = %+v", spaces)
	}
	if got := decode[struct {
		Workspaces []any `json:"workspaces"`
	}](t, bob.do(http.MethodGet, "/api/v1/workspaces", nil), http.StatusOK); len(got.Workspaces) != 0 {
		t.Fatalf("bob workspaces = %+v", got)
	}

	p := alice.createPage("Trang")
	base := "/api/v1/pages/" + p.ID
	decode[errBody](t, bob.do(http.MethodPut, base+"/group-shares", map[string]any{"group_id": g.ID, "role": "viewer"}), http.StatusNotFound)
	decode[struct{}](t, alice.do(http.MethodPut, base+"/group-shares", map[string]any{"group_id": g.ID, "role": "editor"}), http.StatusNoContent)
	if got := decode[pageBody](t, bob.do(http.MethodGet, base, nil), http.StatusOK); got.Role != "editor" {
		t.Fatalf("bob role = %q", got.Role)
	}
	sharing := decode[struct {
		GroupShares []struct {
			GroupID int64  `json:"group_id"`
			Name    string `json:"name"`
			Role    string `json:"role"`
		} `json:"group_shares"`
		WorkspaceID *int64 `json:"workspace_id"`
	}](t, alice.do(http.MethodGet, base+"/sharing", nil), http.StatusOK)
	if len(sharing.GroupShares) != 1 || sharing.GroupShares[0].Role != "editor" || sharing.WorkspaceID != nil {
		t.Fatalf("sharing = %+v", sharing)
	}
	decode[struct{}](t, alice.do(http.MethodPut, base+"/group-shares", map[string]any{"group_id": g.ID, "role": "none"}), http.StatusNoContent)
	decode[errBody](t, bob.do(http.MethodGet, base, nil), http.StatusNotFound)

	decode[errBody](t, bob.do(http.MethodPut, base+"/workspace", map[string]any{"workspace_id": w.ID}), http.StatusNotFound)
	decode[struct{}](t, alice.do(http.MethodPut, base+"/workspace", map[string]any{"workspace_id": w.ID}), http.StatusNoContent)
	got := decode[struct {
		WorkspaceID *int64 `json:"workspace_id"`
	}](t, alice.do(http.MethodGet, base, nil), http.StatusOK)
	if got.WorkspaceID == nil || *got.WorkspaceID != w.ID {
		t.Fatalf("workspace_id = %v", got.WorkspaceID)
	}
	list := decode[struct {
		Pages []struct{ ID string } `json:"pages"`
	}](t, alice.do(http.MethodGet, "/api/v1/pages?tab=mine&workspace="+strconv.FormatInt(w.ID, 10), nil), http.StatusOK)
	if len(list.Pages) != 1 {
		t.Fatalf("filtered list = %+v", list)
	}
}

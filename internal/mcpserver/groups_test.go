package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestMCP_GroupsAndWorkspaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, _ := e.user(t, "admin@example.com")
	alice, aKey := e.user(t, "a@example.com")
	bob, bKey := e.user(t, "b@example.com")
	g, err := e.pages.CreateGroup(ctx, admin, "Kế toán")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.pages.AddGroupMember(ctx, admin, g.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	w, err := e.pages.CreateWorkspace(ctx, admin, "Dự án")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.pages.AddWorkspaceMember(ctx, admin, w.ID, alice.ID, 0); err != nil {
		t.Fatal(err)
	}
	cs, bs := e.session(t, aKey), e.session(t, bKey)

	var groups GroupsOut
	mustCall(t, cs, "groups", struct{}{}, &groups)
	if len(groups.Groups) != 1 || groups.Groups[0].ID != g.ID || groups.Groups[0].Members != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	var spaces WorkspacesOut
	mustCall(t, cs, "workspaces", struct{}{}, &spaces)
	if len(spaces.Workspaces) != 1 || spaces.Workspaces[0].ID != w.ID {
		t.Fatalf("workspaces = %+v", spaces)
	}

	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	mustCall(t, cs, "share", ShareIn{ID: pub.ID, Group: g.ID, Role: "edit"}, nil)
	var s SharingOut
	mustCall(t, cs, "sharing", IDIn{ID: pub.ID}, &s)
	if len(s.GroupShares) != 1 || s.GroupShares[0].Role != "edit" || s.GroupShares[0].Name != "Kế toán" {
		t.Fatalf("sharing = %+v", s)
	}
	var list ListOut
	mustCall(t, bs, "list", ListIn{}, &list)
	if len(list.Pages) != 1 || list.Pages[0].Role != "edit" {
		t.Fatalf("bob list = %+v", list)
	}
	mustCall(t, cs, "share", ShareIn{ID: pub.ID, Group: g.ID, Role: "none"}, nil)
	if msg := call(t, cs, "share", ShareIn{ID: pub.ID, Group: g.ID, Email: "b@example.com", Role: "view"}, nil); msg == "" {
		t.Error("share accepted both email and group")
	}

	if msg := call(t, bs, "move_workspace", MoveWorkspaceIn{ID: pub.ID, Workspace: w.ID}, nil); msg == "" {
		t.Error("non-owner moved the page")
	}
	mustCall(t, cs, "move_workspace", MoveWorkspaceIn{ID: pub.ID, Workspace: w.ID}, nil)
	mustCall(t, cs, "list", ListIn{Workspace: w.ID}, &list)
	if len(list.Pages) != 1 || list.Pages[0].WorkspaceID != w.ID {
		t.Fatalf("workspace list = %+v", list)
	}
	if msg := call(t, cs, "move_workspace", MoveWorkspaceIn{ID: pub.ID, Workspace: 999}, nil); !strings.Contains(msg, "member") {
		t.Errorf("move into a foreign workspace = %q", msg)
	}
}

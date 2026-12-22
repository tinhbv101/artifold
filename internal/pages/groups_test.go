package pages

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestGroupsAdminOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, bob := e.user(t, "admin@example.com"), e.user(t, "bob@x.com")
	var actions []string
	e.svc.OnAudit(func(_ context.Context, _ int64, action, _ string, _ map[string]any) {
		actions = append(actions, action)
	})
	if _, err := e.svc.CreateGroup(ctx, bob, "G"); !errors.Is(err, ErrForbidden) {
		t.Errorf("CreateGroup by member = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.CreateWorkspace(ctx, bob, "W"); !errors.Is(err, ErrForbidden) {
		t.Errorf("CreateWorkspace by member = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.CreateGroup(ctx, admin, "  "); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank name = %v, want ErrInvalid", err)
	}
	g, err := e.svc.CreateGroup(ctx, admin, "Kế toán")
	must(t, err)
	if _, err := e.svc.CreateGroup(ctx, admin, "Kế toán"); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate = %v, want ErrInvalid", err)
	}
	if err := e.svc.AddGroupMember(ctx, bob, g.ID, bob.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("AddGroupMember by member = %v, want ErrForbidden", err)
	}
	must(t, e.svc.AddGroupMember(ctx, admin, g.ID, bob.ID))
	gs, err := e.svc.Groups(ctx)
	must(t, err)
	if len(gs) != 1 || gs[0].Name != "Kế toán" || len(gs[0].Members) != 1 || gs[0].Members[0].ID != bob.ID {
		t.Errorf("Groups = %+v", gs)
	}
	if err := e.svc.DeleteGroup(ctx, bob, g.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("DeleteGroup by member = %v", err)
	}
	must(t, e.svc.DeleteGroup(ctx, admin, g.ID))
	if gs, _ := e.svc.Groups(ctx); len(gs) != 0 {
		t.Errorf("after delete: %+v", gs)
	}
	if want := []string{"group_add", "group_member_add", "group_delete"}; !slices.Equal(actions, want) {
		t.Errorf("audit = %v, want %v", actions, want)
	}
}

func TestGroupShareLifecycle(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, bob := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "bob@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "G")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, g.ID, bob.ID))
	p := e.create(t, owner, "p")
	var changed []string
	e.svc.OnAccessChange(func(id string) { changed = append(changed, id) })
	if err := e.svc.SetGroupShare(ctx, bob, p.ID, g.ID, RoleView); !errors.Is(err, ErrNotFound) {
		t.Errorf("non-owner share = %v", err)
	}
	if err := e.svc.SetGroupShare(ctx, owner, p.ID, 999, RoleView); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown group = %v", err)
	}
	must(t, e.svc.SetGroupShare(ctx, owner, p.ID, g.ID, RoleEdit))
	got, err := e.svc.Get(ctx, bob, p.ID)
	if err != nil || got.MyRole != RoleEdit || !got.Shared {
		t.Errorf("after share: %v %v %v", got.MyRole, got.Shared, err)
	}
	gs, err := e.svc.ListGroupShares(ctx, owner, p.ID)
	must(t, err)
	if len(gs) != 1 || gs[0].GroupID != g.ID || gs[0].Name != "G" || gs[0].Role != RoleEdit {
		t.Errorf("ListGroupShares = %+v", gs)
	}
	must(t, e.svc.RemoveGroupMember(ctx, admin, g.ID, bob.ID))
	if _, err := e.svc.Get(ctx, bob, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after member removal: %v", err)
	}
	if !slices.Contains(changed, p.ID) {
		t.Errorf("member removal did not signal access change: %v", changed)
	}
	must(t, e.svc.SetGroupShare(ctx, owner, p.ID, g.ID, RoleNone))
	if gs, _ := e.svc.ListGroupShares(ctx, owner, p.ID); len(gs) != 0 {
		t.Errorf("after unshare: %+v", gs)
	}
}

func TestWorkspaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, bob, carol := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "bob@x.com"), e.user(t, "carol@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "Dự án A")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, bob.ID, 0))
	if err := e.svc.AddWorkspaceMember(ctx, admin, w.ID, 0, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty member = %v", err)
	}
	p := e.create(t, owner, "p")
	if err := e.svc.MoveToWorkspace(ctx, bob, p.ID, w.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("non-owner move = %v", err)
	}
	q := e.create(t, carol, "q")
	if err := e.svc.MoveToWorkspace(ctx, carol, q.ID, w.ID, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("move by non-member = %v, want ErrForbidden", err)
	}
	if err := e.svc.MoveToWorkspace(ctx, owner, p.ID, 999, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("move to unknown = %v", err)
	}
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	got, err := e.svc.Get(ctx, owner, p.ID)
	if err != nil || got.WorkspaceID != w.ID {
		t.Errorf("WorkspaceID = %v, %v", got.WorkspaceID, err)
	}
	ws, err := e.svc.Workspaces(ctx, bob)
	must(t, err)
	if len(ws) != 1 || ws[0].ID != w.ID || len(ws[0].Users) != 2 {
		t.Errorf("Workspaces(bob) = %+v", ws)
	}
	if ws, _ := e.svc.Workspaces(ctx, carol); len(ws) != 0 {
		t.Errorf("Workspaces(carol) = %+v", ws)
	}
	if ws, _ := e.svc.Workspaces(ctx, admin); len(ws) != 1 {
		t.Errorf("Workspaces(admin) = %+v", ws)
	}
	in, err := e.svc.List(ctx, owner, ListFilter{Tab: TabMine, Workspace: w.ID})
	must(t, err)
	if len(in) != 1 || in[0].ID != p.ID {
		t.Errorf("workspace filter = %v", ids(in))
	}
	if err := e.svc.DeleteWorkspace(ctx, admin, w.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("delete non-empty = %v, want ErrInvalid", err)
	}
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, 0, ""))
	if got, _ := e.svc.Get(ctx, owner, p.ID); got.WorkspaceID != 0 {
		t.Errorf("after move out: %v", got.WorkspaceID)
	}
	must(t, e.svc.DeleteWorkspace(ctx, admin, w.ID))
}

func TestWorkspaceFolders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, carol := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "carol@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	if _, err := e.svc.CreateWorkspaceFolder(ctx, carol, "x", 0, w.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-member folder = %v", err)
	}
	f, err := e.svc.CreateWorkspaceFolder(ctx, owner, "Riêng", 0, w.ID)
	must(t, err)
	if _, err := e.svc.CreateWorkspaceFolder(ctx, owner, "Con", f.ID, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("child outside parent's workspace = %v", err)
	}
	if fs, _ := e.svc.Folders(ctx, carol); slices.ContainsFunc(fs, func(x Folder) bool { return x.ID == f.ID }) {
		t.Error("non-member sees workspace folder")
	}
	fs, err := e.svc.Folders(ctx, owner)
	must(t, err)
	if !slices.ContainsFunc(fs, func(x Folder) bool { return x.ID == f.ID && x.WorkspaceID == w.ID }) {
		t.Errorf("member folders = %+v", fs)
	}
	p := e.create(t, owner, "p")
	if err := e.svc.MoveToFolder(ctx, owner, p.ID, f.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("page outside workspace into its folder = %v", err)
	}
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	must(t, e.svc.MoveToFolder(ctx, owner, p.ID, f.ID))
}

func TestWorkspaceFolderNeedsCurrentMembership(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	f, err := e.svc.CreateWorkspaceFolder(ctx, owner, "Riêng", 0, w.ID)
	must(t, err)
	must(t, e.svc.RemoveWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	if err := e.svc.RenameFolder(ctx, owner, f.ID, "Đổi"); !errors.Is(err, ErrForbidden) {
		t.Errorf("former member renamed a workspace folder: %v", err)
	}
	if err := e.svc.DeleteFolder(ctx, owner, f.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("former member deleted a workspace folder: %v", err)
	}
	must(t, e.svc.RenameFolder(ctx, admin, f.ID, "Đổi"))
}

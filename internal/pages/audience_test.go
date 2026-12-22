package pages

import (
	"context"
	"errors"
	"slices"
	"testing"

	"teampages/internal/auth"
)

type audienceEnv struct {
	*env
	ctx    context.Context
	audits map[string]map[string]any
	opened []string
}

func newAudienceEnv(t *testing.T) *audienceEnv {
	e := &audienceEnv{env: newEnv(t), ctx: context.Background(), audits: map[string]map[string]any{}}
	e.svc.OnAudit(func(_ context.Context, _ int64, action, _ string, details map[string]any) { e.audits[action] = details })
	e.svc.OnSubpageOpened(func(page, parent string, owner int64, actor auth.User) { e.opened = append(e.opened, page) })
	return e
}

func (e *audienceEnv) mk(t *testing.T, u auth.User, title string) string {
	t.Helper()
	p, err := e.svc.Create(e.ctx, u, title, []File{{Path: "index.html", Data: []byte("x")}})
	must(t, err)
	return p.ID
}

func (e *audienceEnv) sees(u auth.User, id string) bool {
	_, err := e.svc.Access(e.ctx, u.ID, id)
	return err == nil
}

func wantGrowth(t *testing.T, what string, err error, users, pages int) *AudienceError {
	t.Helper()
	var ae *AudienceError
	if !errors.As(err, &ae) || ae.Users != users || ae.Pages != pages || ae.Hash == "" {
		t.Fatalf("%s = %v, want growth of %d users on %d pages", what, err, users, pages)
	}
	return ae
}

func TestTrashedPageCannotMoveInTheTree(t *testing.T) {
	e := newAudienceEnv(t)
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	par, child := e.mk(t, owner, "P"), e.mk(t, owner, "C")
	must(t, e.svc.SetShare(e.ctx, owner, par, viewer.Email, RoleEdit))
	must(t, e.svc.SetInherit(e.ctx, owner, child, true, ""))
	must(t, e.svc.Delete(e.ctx, owner, child))
	if err := e.svc.SetParent(e.ctx, owner, child, par, -1, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("trashed reparent = %v", err)
	}
	if err := e.svc.SetInherit(e.ctx, owner, child, true, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("trashed inherit = %v", err)
	}
	must(t, e.svc.Restore(e.ctx, owner, child, ""))
	if e.sees(viewer, child) {
		t.Error("the parent's viewer reads the restored child")
	}
}

func TestRestoreAsksBeforeInheritedAccessComesBack(t *testing.T) {
	e := newAudienceEnv(t)
	owner, other := e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	a, b, c := e.user(t, "a@x.com"), e.user(t, "b@x.com"), e.user(t, "c@x.com")
	par, child, theirs := e.mk(t, owner, "P"), e.mk(t, owner, "C"), e.mk(t, other, "T")
	must(t, e.svc.SetShare(e.ctx, owner, par, other.Email, RoleEdit))
	must(t, e.svc.SetShare(e.ctx, owner, child, c.Email, RoleView))
	for u, id := range map[*auth.User]string{&owner: child, &other: theirs} {
		must(t, confirmed(func(h string) error { return e.svc.SetParent(e.ctx, *u, id, par, -1, h) }))
		must(t, confirmed(func(h string) error { return e.svc.SetInherit(e.ctx, *u, id, true, h) }))
	}
	must(t, e.svc.SetShare(e.ctx, owner, par, a.Email, RoleView))

	must(t, e.svc.Delete(e.ctx, owner, child))
	must(t, e.svc.SetShare(e.ctx, owner, par, b.Email, RoleView))
	ae := wantGrowth(t, "restore child", e.svc.Restore(e.ctx, owner, child, ""), 3, 1)
	if p, _ := e.svc.Get(e.ctx, owner, child); p.DeletedAt == nil || !p.InheritAccess {
		t.Fatalf("refused restore changed the page: %+v", p)
	}
	must(t, e.svc.Restore(e.ctx, owner, child, ae.Hash))
	if p, _ := e.svc.Get(e.ctx, owner, child); p.DeletedAt != nil || !p.InheritAccess || !e.sees(b, child) || !e.sees(c, child) {
		t.Fatalf("confirmed restore = %+v", p)
	}
	if d := e.audits["restore"]; d["added_users"] != 3 || d["added_pages"] != 1 {
		t.Errorf("restore audit = %v", d)
	}

	must(t, e.svc.Delete(e.ctx, owner, par))
	if e.sees(a, theirs) {
		t.Fatal("a trashed parent still grants access")
	}
	e.opened = nil
	ae = wantGrowth(t, "restore parent", e.svc.Restore(e.ctx, owner, par, ""), 4, 2)
	if len(e.opened) != 0 {
		t.Errorf("a refused restore told owners: %v", e.opened)
	}
	must(t, e.svc.Restore(e.ctx, owner, par, ae.Hash))
	if !slices.Equal(e.opened, []string{theirs}) {
		t.Errorf("opened after restoring the parent = %v, want only the other owner's subpage", e.opened)
	}

	alone := e.mk(t, owner, "A")
	must(t, e.svc.SetTeamAccess(e.ctx, owner, alone, RoleView))
	must(t, e.svc.Delete(e.ctx, owner, alone))
	if err := e.svc.Restore(e.ctx, owner, alone, ""); err != nil {
		t.Errorf("a page that inherits nothing asked before restore: %v", err)
	}
}

func TestLeavingAWorkspaceAsksBeforeTheTeamSeesThePage(t *testing.T) {
	e := newAudienceEnv(t)
	admin, owner, out := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "out@x.com")
	w, err := e.svc.CreateWorkspace(e.ctx, admin, "Kín")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(e.ctx, admin, w.ID, owner.ID, 0))
	id := e.mk(t, owner, "Trang")
	must(t, e.svc.MoveToWorkspace(e.ctx, owner, id, w.ID, ""))
	must(t, e.svc.SetTeamAccess(e.ctx, owner, id, RoleView))
	for _, trashed := range []bool{false, true} {
		if trashed {
			must(t, e.svc.MoveToWorkspace(e.ctx, owner, id, w.ID, ""))
			must(t, e.svc.Delete(e.ctx, owner, id))
		}
		err := e.svc.MoveToWorkspace(e.ctx, owner, id, 0, "")
		var ae *AudienceError
		if !errors.As(err, &ae) || ae.Users < 1 {
			t.Fatalf("trashed=%v: leaving the workspace = %v", trashed, err)
		}
		if p, _ := e.svc.Get(e.ctx, owner, id); p.WorkspaceID != w.ID || e.sees(out, id) {
			t.Fatalf("trashed=%v: refused move changed the page", trashed)
		}
		must(t, e.svc.MoveToWorkspace(e.ctx, owner, id, 0, ae.Hash))
		if d := e.audits["workspace_move"]; d["added_users"] != ae.Users {
			t.Errorf("trashed=%v: audit = %v", trashed, d)
		}
	}
}

func TestConfirmAcceptsOnlyTheAudienceThatWasShown(t *testing.T) {
	e := newAudienceEnv(t)
	owner, a, b := e.user(t, "owner@x.com"), e.user(t, "a@x.com"), e.user(t, "b@x.com")
	par, child := e.mk(t, owner, "P"), e.mk(t, owner, "C")
	must(t, e.svc.SetShare(e.ctx, owner, par, a.Email, RoleView))
	must(t, e.svc.SetInherit(e.ctx, owner, child, true, ""))
	shown := wantGrowth(t, "move", e.svc.SetParent(e.ctx, owner, child, par, -1, ""), 1, 1)
	for _, guess := range []string{"1", "true", "x"} {
		wantGrowth(t, "confirm "+guess, e.svc.SetParent(e.ctx, owner, child, par, -1, guess), 1, 1)
	}
	must(t, e.svc.SetShare(e.ctx, owner, par, b.Email, RoleView))
	now := wantGrowth(t, "move after the audience grew", e.svc.SetParent(e.ctx, owner, child, par, -1, shown.Hash), 2, 1)
	must(t, e.svc.SetShare(e.ctx, owner, par, b.Email, RoleEdit))
	edit := wantGrowth(t, "move after a role grew", e.svc.SetParent(e.ctx, owner, child, par, -1, now.Hash), 2, 1)
	must(t, e.svc.SetParent(e.ctx, owner, child, par, -1, edit.Hash))
	if d := e.audits["tree_move"]; d["added_users"] != 2 || d["added_pages"] != 1 {
		t.Errorf("audit = %v", d)
	}
}

func TestOwnersOfInheritingSubpagesAreTold(t *testing.T) {
	e := newAudienceEnv(t)
	admin, owner, other := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	a := e.user(t, "a@x.com")
	par, mine, theirs, plain := e.mk(t, owner, "P"), e.mk(t, owner, "M"), e.mk(t, other, "T"), e.mk(t, other, "N")
	must(t, e.svc.SetShare(e.ctx, owner, par, other.Email, RoleEdit))
	for id, u := range map[string]auth.User{mine: owner, theirs: other, plain: other} {
		must(t, confirmed(func(h string) error { return e.svc.SetParent(e.ctx, u, id, par, -1, h) }))
	}
	must(t, confirmed(func(h string) error { return e.svc.SetInherit(e.ctx, owner, mine, true, h) }))
	must(t, confirmed(func(h string) error { return e.svc.SetInherit(e.ctx, other, theirs, true, h) }))
	g, err := e.svc.CreateGroup(e.ctx, admin, "Nhóm")
	must(t, err)
	must(t, e.svc.AddGroupMember(e.ctx, admin, g.ID, admin.ID))
	for _, tc := range []struct {
		name string
		do   func() error
		want []string
	}{
		{"share", func() error { return e.svc.SetShare(e.ctx, owner, par, a.Email, RoleView) }, []string{theirs}},
		{"same share", func() error { return e.svc.SetShare(e.ctx, owner, par, a.Email, RoleView) }, nil},
		{"higher share", func() error { return e.svc.SetShare(e.ctx, owner, par, a.Email, RoleEdit) }, []string{theirs}},
		{"group", func() error { return e.svc.SetGroupShare(e.ctx, owner, par, g.ID, RoleView) }, []string{theirs}},
		{"group removed", func() error { return e.svc.SetGroupShare(e.ctx, owner, par, g.ID, RoleNone) }, nil},
		{"team", func() error { return e.svc.SetTeamAccess(e.ctx, owner, par, RoleView) }, []string{theirs}},
		{"public link", func() error { _, err := e.svc.EnablePublicLink(e.ctx, owner, par); return err }, nil},
		{"own subpage", func() error { return e.svc.SetTeamAccess(e.ctx, other, theirs, RoleEdit) }, nil},
	} {
		e.opened = nil
		must(t, tc.do())
		if !slices.Equal(e.opened, tc.want) {
			t.Errorf("%s told the owners of %v, want %v", tc.name, e.opened, tc.want)
		}
	}
}

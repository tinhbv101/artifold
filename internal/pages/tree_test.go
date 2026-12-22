package pages

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
)

type grant int

const (
	grNone grant = iota
	grShareView
	grShareEdit
	grGroupEdit
	grTeamView
	grWsMember
	grWsOutsider
	grParentOwner
	grGuestView
	grGuestEdit
)

func (g grant) guest() bool { return g == grGuestView || g == grGuestEdit }

func (g grant) rank() Role {
	switch g {
	case grShareView, grTeamView:
		return RoleView
	case grShareEdit, grGroupEdit, grWsMember, grParentOwner:
		return RoleEdit
	}
	return RoleNone
}

type inheritCase struct {
	grant   grant
	inherit bool
	trashed bool
}

func (c inheritCase) String() string {
	return fmt.Sprintf("grant=%d inherit=%v parentTrashed=%v", c.grant, c.inherit, c.trashed)
}

func (c inheritCase) want() Role {
	if !c.inherit || c.trashed {
		return RoleNone
	}
	return c.grant.rank()
}

func (c inheritCase) tab() Tab {
	if c.want() == RoleNone {
		return ""
	}
	if c.grant == grTeamView || c.grant == grWsMember {
		return TabTeam
	}
	return TabShared
}

func TestInheritAccessMatrix(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	admin, owner, viewer := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	guestEmail := "guest@out.test"
	grp, err := e.svc.CreateGroup(ctx, admin, "Nhóm")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, grp.ID, viewer.ID))
	in, err := e.svc.CreateWorkspace(ctx, admin, "Trong")
	must(t, err)
	out, err := e.svc.CreateWorkspace(ctx, admin, "Ngoài")
	must(t, err)
	for _, w := range []int64{in.ID, out.ID} {
		must(t, e.svc.AddWorkspaceMember(ctx, admin, w, owner.ID, 0))
		must(t, e.svc.AddWorkspaceMember(ctx, admin, w, viewer.ID, 0))
	}

	var cases []inheritCase
	for g := grNone; g <= grGuestEdit; g++ {
		for _, inh := range []bool{false, true} {
			for _, tr := range []bool{false, true} {
				cases = append(cases, inheritCase{g, inh, tr})
			}
		}
	}
	childOf := map[int]Page{}
	for i, c := range cases {
		parentOwner := owner
		if c.grant == grParentOwner {
			parentOwner = viewer
		}
		parent, err := e.svc.Create(ctx, parentOwner, fmt.Sprintf("cha%d", i), site("v1"))
		must(t, err)
		child, err := e.svc.Create(ctx, owner, fmt.Sprintf("treetok%d", i), site("v1"))
		must(t, err)
		switch c.grant {
		case grShareView:
			must(t, e.svc.SetShare(ctx, owner, parent.ID, viewer.Email, RoleView))
		case grShareEdit:
			must(t, e.svc.SetShare(ctx, owner, parent.ID, viewer.Email, RoleEdit))
		case grGroupEdit:
			must(t, e.svc.SetGroupShare(ctx, owner, parent.ID, grp.ID, RoleEdit))
		case grTeamView:
			must(t, e.svc.SetTeamAccess(ctx, owner, parent.ID, RoleView))
		case grWsMember, grWsOutsider:
			w := in.ID
			if c.grant == grWsOutsider {
				w = out.ID
			}
			must(t, e.svc.SetTeamAccess(ctx, owner, parent.ID, RoleEdit))
			must(t, e.svc.MoveToWorkspace(ctx, owner, parent.ID, w, ""))
			must(t, e.svc.MoveToWorkspace(ctx, owner, child.ID, w, ""))
		case grParentOwner:
			must(t, e.svc.SetShare(ctx, viewer, parent.ID, owner.Email, RoleEdit))
		case grGuestView:
			must(t, e.svc.InviteGuest(ctx, owner, parent.ID, guestEmail, "view", time.Now().Add(time.Hour)))
		case grGuestEdit:
			must(t, e.svc.InviteGuest(ctx, owner, parent.ID, guestEmail, "edit", time.Now().Add(time.Hour)))
		}
		must(t, confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, child.ID, parent.ID, -1, c) }))
		if c.inherit {
			must(t, confirmed(func(c string) error { return e.svc.SetInherit(ctx, owner, child.ID, true, c) }))
		}
		if c.trashed {
			must(t, e.svc.Delete(ctx, parentOwner, parent.ID))
		}
		childOf[i] = child
	}
	must(t, e.svc.RemoveWorkspaceMember(ctx, admin, out.ID, viewer.ID, 0))
	guest := e.guest(t, guestEmail)
	if !guest.External {
		t.Fatal("guest is not external")
	}

	for _, who := range []auth.User{viewer, guest} {
		idsOf := func(f ListFilter) []string {
			ps, err := e.svc.List(ctx, who, f)
			must(t, err)
			return ids(ps)
		}
		all, shared, team := idsOf(ListFilter{Tab: TabAll}), idsOf(ListFilter{Tab: TabShared}), idsOf(ListFilter{Tab: TabTeam})
		found := idsOf(ListFilter{Tab: TabAll, Query: "treetok"})
		for i, c := range cases {
			if c.grant.guest() != (who.ID == guest.ID) {
				continue
			}
			p, want := childOf[i], c.want()
			got, err := e.svc.Get(ctx, who, p.ID)
			switch {
			case want == RoleNone && !errors.Is(err, ErrNotFound):
				t.Errorf("%v: Get err = %v, want ErrNotFound", c, err)
			case want != RoleNone && (err != nil || got.MyRole != want):
				t.Errorf("%v: Get = %v, %v, want %v", c, got.MyRole, err, want)
			}
			visible := want != RoleNone
			acc, err := e.svc.Access(ctx, who.ID, p.ID)
			if visible != (err == nil) || (visible && acc.MyRole != want) {
				t.Errorf("%v: Access = %v, %v, want %v", c, acc.MyRole, err, want)
			}
			if slices.Contains(all, p.ID) != visible {
				t.Errorf("%v: List all = %v, want %v", c, !visible, visible)
			}
			if slices.Contains(found, p.ID) != visible {
				t.Errorf("%v: search = %v, want %v", c, !visible, visible)
			}
			if slices.Contains(shared, p.ID) != (c.tab() == TabShared) {
				t.Errorf("%v: List shared = %v", c, !(c.tab() == TabShared))
			}
			if slices.Contains(team, p.ID) != (c.tab() == TabTeam) {
				t.Errorf("%v: List team = %v", c, !(c.tab() == TabTeam))
			}
			vs, err := e.svc.Viewers(ctx, p.ID)
			must(t, err)
			if slices.ContainsFunc(vs, func(u auth.User) bool { return u.ID == who.ID }) != visible {
				t.Errorf("%v: Viewers has %s = %v, want %v", c, who.Email, !visible, visible)
			}
		}
	}
}

func TestInheritChainDepthTwo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	for _, tc := range []struct {
		middleInherits, middleTrashed bool
		want                          Role
	}{{false, false, RoleNone}, {true, false, RoleEdit}, {true, true, RoleNone}} {
		top, mid, leaf := e.create(t, owner, "top"), e.create(t, owner, "mid"), e.create(t, owner, "leaf")
		must(t, e.svc.SetShare(ctx, owner, top.ID, viewer.Email, RoleEdit))
		must(t, confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, mid.ID, top.ID, -1, c) }))
		must(t, confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, leaf.ID, mid.ID, -1, c) }))
		must(t, confirmed(func(c string) error { return e.svc.SetInherit(ctx, owner, leaf.ID, true, c) }))
		if tc.middleInherits {
			must(t, confirmed(func(c string) error { return e.svc.SetInherit(ctx, owner, mid.ID, true, c) }))
		}
		if tc.middleTrashed {
			must(t, e.svc.Delete(ctx, owner, mid.ID))
		}
		got, err := e.svc.Get(ctx, viewer, leaf.ID)
		if tc.want == RoleNone {
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("%+v: Get = %v, %v, want not found", tc, got.MyRole, err)
			}
			continue
		}
		if err != nil || got.MyRole != tc.want {
			t.Errorf("%+v: Get = %v, %v, want %v", tc, got.MyRole, err, tc.want)
		}
	}
}

func TestMoveNeedsConfirmWhenAudienceGrows(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a, b := e.user(t, "owner@x.com"), e.user(t, "a@x.com"), e.user(t, "b@x.com")
	open, closed, child := e.create(t, owner, "open"), e.create(t, owner, "closed"), e.create(t, owner, "child")
	must(t, e.svc.SetShare(ctx, owner, open.ID, a.Email, RoleView))
	must(t, e.svc.SetShare(ctx, owner, open.ID, b.Email, RoleEdit))
	must(t, e.svc.SetParent(ctx, owner, child.ID, closed.ID, -1, ""))
	must(t, e.svc.SetInherit(ctx, owner, child.ID, true, ""))

	err := e.svc.SetParent(ctx, owner, child.ID, open.ID, -1, "")
	var ae *AudienceError
	if !errors.As(err, &ae) || !errors.Is(err, ErrAudience) || ae.Users != 2 || ae.Pages != 1 {
		t.Fatalf("SetParent = %v, want AudienceError{2 users, 1 page}", err)
	}
	if got, _ := e.svc.Get(ctx, owner, child.ID); got.ParentID != closed.ID {
		t.Fatalf("parent changed without confirm: %q", got.ParentID)
	}
	if _, err := e.svc.Get(ctx, a, child.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a sees the child before confirm: %v", err)
	}
	must(t, confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, child.ID, open.ID, -1, c) }))
	if got, err := e.svc.Get(ctx, b, child.ID); err != nil || got.MyRole != RoleEdit {
		t.Fatalf("b after confirm = %v, %v", got.MyRole, err)
	}

	must(t, e.svc.SetParent(ctx, owner, child.ID, closed.ID, -1, ""))
	if _, err := e.svc.Get(ctx, a, child.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a still sees the child after moving away: %v", err)
	}

	must(t, e.svc.SetInherit(ctx, owner, child.ID, false, ""))
	must(t, e.svc.SetParent(ctx, owner, child.ID, open.ID, -1, ""))
	err = e.svc.SetInherit(ctx, owner, child.ID, true, "")
	if !errors.As(err, &ae) || ae.Users != 2 {
		t.Fatalf("SetInherit = %v, want AudienceError", err)
	}

	must(t, e.svc.SetShare(ctx, owner, child.ID, a.Email, RoleView))
	err = e.svc.SetInherit(ctx, owner, child.ID, true, "")
	if !errors.As(err, &ae) || ae.Users != 1 {
		t.Fatalf("SetInherit with a already a viewer = %v, want 1 user (b)", err)
	}
}

func TestMoveCountsSubtree(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a := e.user(t, "owner@x.com"), e.user(t, "a@x.com")
	open, mid, leaf, plain := e.create(t, owner, "open"), e.create(t, owner, "mid"), e.create(t, owner, "leaf"), e.create(t, owner, "plain")
	must(t, e.svc.SetShare(ctx, owner, open.ID, a.Email, RoleView))
	must(t, e.svc.SetInherit(ctx, owner, mid.ID, true, ""))
	must(t, e.svc.SetParent(ctx, owner, leaf.ID, mid.ID, -1, ""))
	must(t, e.svc.SetInherit(ctx, owner, leaf.ID, true, ""))
	must(t, e.svc.SetParent(ctx, owner, plain.ID, mid.ID, -1, ""))
	err := e.svc.SetParent(ctx, owner, mid.ID, open.ID, -1, "")
	var ae *AudienceError
	if !errors.As(err, &ae) || ae.Users != 1 || ae.Pages != 2 {
		t.Fatalf("SetParent = %v, want 1 user on 2 pages", err)
	}
}

func TestSetParentRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, other := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	a, b, c := e.create(t, owner, "a"), e.create(t, owner, "b"), e.create(t, owner, "c")
	must(t, e.svc.SetParent(ctx, owner, b.ID, a.ID, -1, ""))
	must(t, e.svc.SetParent(ctx, owner, c.ID, b.ID, -1, ""))
	for name, err := range map[string]error{
		"self":       e.svc.SetParent(ctx, owner, a.ID, a.ID, -1, ""),
		"descendant": e.svc.SetParent(ctx, owner, a.ID, c.ID, -1, ""),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	theirs := e.create(t, other, "theirs")
	if err := e.svc.SetParent(ctx, owner, a.ID, theirs.ID, -1, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unseen parent: err = %v, want ErrNotFound", err)
	}
	must(t, e.svc.SetShare(ctx, other, theirs.ID, owner.Email, RoleView))
	if err := e.svc.SetParent(ctx, owner, a.ID, theirs.ID, -1, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("view-only parent: err = %v, want ErrForbidden", err)
	}
	must(t, e.svc.SetShare(ctx, owner, a.ID, other.Email, RoleEdit))
	if err := e.svc.SetParent(ctx, other, a.ID, "", -1, ""); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor reparenting: err = %v, want ErrForbidden", err)
	}
	if err := confirmed(func(c string) error { return e.svc.SetInherit(ctx, other, a.ID, true, c) }); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor inheriting: err = %v, want ErrForbidden", err)
	}

	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	d := e.create(t, owner, "d")
	must(t, e.svc.MoveToWorkspace(ctx, owner, d.ID, w.ID, ""))
	if err := e.svc.SetParent(ctx, owner, d.ID, a.ID, -1, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("other workspace: err = %v, want ErrInvalid", err)
	}
	must(t, e.svc.MoveToWorkspace(ctx, owner, b.ID, w.ID, ""))
	gotB, _ := e.svc.Get(ctx, owner, b.ID)
	gotC, _ := e.svc.Get(ctx, owner, c.ID)
	if gotB.ParentID != "" || gotC.ParentID != "" {
		t.Errorf("workspace move kept tree links across workspaces: b.parent=%q c.parent=%q", gotB.ParentID, gotC.ParentID)
	}

	chain := e.create(t, owner, "root")
	for i := range maxTreeDepth {
		next := e.create(t, owner, fmt.Sprint("n", i))
		err := e.svc.SetParent(ctx, owner, next.ID, chain.ID, -1, "")
		if i == maxTreeDepth-1 {
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("depth %d: err = %v, want ErrInvalid", i+2, err)
			}
			break
		}
		must(t, err)
		chain = next
	}
}

func TestSiblingOrder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	root := e.create(t, owner, "root")
	var kids []Page
	for _, n := range []string{"x", "y", "z"} {
		k := e.create(t, owner, n)
		must(t, e.svc.SetParent(ctx, owner, k.ID, root.ID, -1, ""))
		kids = append(kids, k)
	}
	must(t, e.svc.SetParent(ctx, owner, kids[2].ID, root.ID, 0, ""))
	ps, err := e.svc.List(ctx, owner, ListFilter{Tab: TabAll, Parent: root.ID})
	must(t, err)
	slices.SortFunc(ps, func(a, b Page) int { return a.Position - b.Position })
	var titles []string
	for _, p := range ps {
		titles = append(titles, p.Title)
	}
	if !slices.Equal(titles, []string{"z", "x", "y"}) {
		t.Errorf("order = %v, want [z x y]", titles)
	}
}

func TestBreadcrumbHidesUnseenAncestors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	top, mid, leaf := e.create(t, owner, "Bí mật"), e.create(t, owner, "Giữa"), e.create(t, owner, "Lá")
	must(t, e.svc.SetParent(ctx, owner, mid.ID, top.ID, -1, ""))
	must(t, e.svc.SetParent(ctx, owner, leaf.ID, mid.ID, -1, ""))
	crumbs, err := e.svc.Breadcrumb(ctx, owner, leaf.ID)
	must(t, err)
	if len(crumbs) != 2 || crumbs[0].Title != "Bí mật" || crumbs[1].Title != "Giữa" || crumbs[0].Hidden {
		t.Fatalf("owner crumbs = %+v", crumbs)
	}
	must(t, e.svc.SetShare(ctx, owner, mid.ID, viewer.Email, RoleView))
	must(t, e.svc.SetShare(ctx, owner, leaf.ID, viewer.Email, RoleView))
	crumbs, err = e.svc.Breadcrumb(ctx, viewer, leaf.ID)
	must(t, err)
	if len(crumbs) != 2 || !crumbs[0].Hidden || crumbs[0].Title != "" || crumbs[0].ID != "" || crumbs[1].Title != "Giữa" {
		t.Fatalf("viewer crumbs = %+v", crumbs)
	}
}

func TestInheritFansOutAccessChange(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a := e.user(t, "owner@x.com"), e.user(t, "a@x.com")
	parent, child, other := e.create(t, owner, "p"), e.create(t, owner, "c"), e.create(t, owner, "o")
	must(t, e.svc.SetParent(ctx, owner, child.ID, parent.ID, -1, ""))
	must(t, e.svc.SetParent(ctx, owner, other.ID, parent.ID, -1, ""))
	must(t, e.svc.SetInherit(ctx, owner, child.ID, true, ""))
	var changed []string
	e.svc.OnAccessChange(func(id string) { changed = append(changed, id) })
	must(t, e.svc.SetShare(ctx, owner, parent.ID, a.Email, RoleView))
	if !slices.Contains(changed, child.ID) || slices.Contains(changed, other.ID) {
		t.Errorf("changed = %v, want parent and inheriting child only", changed)
	}
}

func TestGuestCannotChangeTree(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, q := e.create(t, owner, "p"), e.create(t, owner, "q")
	must(t, e.svc.InviteGuest(ctx, owner, p.ID, "g@out.test", "edit", time.Now().Add(time.Hour)))
	must(t, e.svc.InviteGuest(ctx, owner, q.ID, "g@out.test", "edit", time.Now().Add(time.Hour)))
	g := e.guest(t, "g@out.test")
	if err := confirmed(func(c string) error { return e.svc.SetParent(ctx, g, p.ID, q.ID, -1, c) }); !errors.Is(err, ErrForbidden) {
		t.Errorf("guest SetParent = %v, want ErrForbidden", err)
	}
}

func TestGuestInGroupDoesNotInherit(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	invite, parent, child := e.create(t, owner, "mời"), e.create(t, owner, "cha"), e.create(t, owner, "con")
	must(t, e.svc.InviteGuest(ctx, owner, invite.ID, "g@out.test", "edit", time.Now().Add(time.Hour)))
	g := e.guest(t, "g@out.test")
	grp, err := e.svc.CreateGroup(ctx, admin, "Nhóm")
	must(t, err)
	if _, err := e.svc.db.Exec(`INSERT INTO user_group_members(group_id, user_id) VALUES (?, ?)`, grp.ID, g.ID); err != nil {
		t.Fatal(err)
	}
	must(t, e.svc.SetGroupShare(ctx, owner, parent.ID, grp.ID, RoleEdit))
	must(t, e.svc.SetTeamAccess(ctx, owner, parent.ID, RoleEdit))
	must(t, confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, child.ID, parent.ID, -1, c) }))
	must(t, confirmed(func(c string) error { return e.svc.SetInherit(ctx, owner, child.ID, true, c) }))
	if _, err := e.svc.Get(ctx, g, child.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("guest in group Get child = %v, want ErrNotFound", err)
	}
}

func TestPageTreeHidesUnseenParents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	top, a, b, a1 := e.create(t, owner, "Gốc"), e.create(t, owner, "A"), e.create(t, owner, "B"), e.create(t, owner, "A1")
	must(t, e.svc.SetParent(ctx, owner, a.ID, top.ID, -1, ""))
	must(t, e.svc.SetParent(ctx, owner, b.ID, top.ID, -1, ""))
	must(t, e.svc.SetParent(ctx, owner, a1.ID, a.ID, -1, ""))
	nodes, err := e.svc.PageTree(ctx, owner, 0, "")
	must(t, err)
	var got []string
	for _, n := range nodes {
		got = append(got, fmt.Sprint(n.Depth, n.Page.Title, n.HasChildren))
	}
	if want := []string{"0Gốctrue", "1Atrue", "2A1false", "1Bfalse"}; !slices.Equal(got, want) {
		t.Errorf("owner tree = %v, want %v", got, want)
	}
	sub, err := e.svc.PageTree(ctx, owner, 0, a.ID)
	must(t, err)
	if len(sub) != 1 || sub[0].Page.ID != a1.ID || sub[0].Depth != 0 {
		t.Errorf("subtree of A = %+v", sub)
	}
	must(t, e.svc.SetShare(ctx, owner, a1.ID, viewer.Email, RoleView))
	nodes, err = e.svc.PageTree(ctx, viewer, 0, "")
	must(t, err)
	if len(nodes) != 1 || nodes[0].Page.ID != a1.ID || nodes[0].Depth != 0 || nodes[0].Page.ParentID != "" {
		t.Errorf("viewer tree = %+v, want A1 alone at the top with no parent id", nodes)
	}
	if _, err := e.svc.PageTree(ctx, viewer, 0, top.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unseen root: err = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.List(ctx, viewer, ListFilter{Tab: TabAll, Parent: a.ID}); !errors.Is(err, ErrNotFound) {
		t.Errorf("children of an unseen page: err = %v, want ErrNotFound", err)
	}
	f, err := ParseFilter(url.Values{"tab": {"all"}, "parent": {a.ID}})
	must(t, err)
	if f.Parent != a.ID || f.Values().Get("parent") != a.ID {
		t.Errorf("parent filter = %+v", f)
	}
}

func confirmed(change func(confirm string) error) error {
	err := change("")
	var ae *AudienceError
	if errors.As(err, &ae) {
		return change(ae.Hash)
	}
	return err
}

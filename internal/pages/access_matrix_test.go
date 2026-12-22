package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"teampages/internal/auth"
)

type wsMode int

const (
	wsNone wsMode = iota
	wsNotMember
	wsDirect
	wsViaGroup
)

type accessCase struct {
	owner              bool
	userShare, grShare Role
	ws                 wsMode
	team               Role
	trashed            bool
}

func (c accessCase) String() string {
	return fmt.Sprintf("owner=%v share=%v group=%v ws=%d team=%v trashed=%v", c.owner, c.userShare, c.grShare, c.ws, c.team, c.trashed)
}

func (c accessCase) want() Role {
	if c.owner {
		return RoleOwner
	}
	if c.trashed {
		return RoleNone
	}
	team := c.team
	if c.ws == wsNotMember {
		team = RoleNone
	}
	return max(c.userShare, c.grShare, team)
}

func (c accessCase) teamApplies() bool {
	return !c.owner && !c.trashed && c.team != RoleNone && c.ws != wsNotMember
}

func (c accessCase) shared() bool {
	return !c.owner && !c.trashed && (c.userShare != RoleNone || c.grShare != RoleNone)
}

func accessCases() []accessCase {
	var out []accessCase
	roles := []Role{RoleNone, RoleView, RoleEdit}
	for _, owner := range []bool{false, true} {
		for _, us := range roles {
			for _, gs := range roles {
				for _, ws := range []wsMode{wsNone, wsNotMember, wsDirect, wsViaGroup} {
					for _, team := range roles {
						for _, trashed := range []bool{false, true} {
							out = append(out, accessCase{owner, us, gs, ws, team, trashed})
						}
					}
				}
			}
		}
	}
	return out
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAccessMatrix(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "viewer@x.com")
	shareGroup, err := e.svc.CreateGroup(ctx, admin, "Chia sẻ")
	must(t, err)
	memberGroup, err := e.svc.CreateGroup(ctx, admin, "Thành viên")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, shareGroup.ID, viewer.ID))
	must(t, e.svc.AddGroupMember(ctx, admin, memberGroup.ID, viewer.ID))
	spaces := map[wsMode]int64{}
	for mode, name := range map[wsMode]string{wsNotMember: "Ngoài", wsDirect: "Trực tiếp", wsViaGroup: "Qua nhóm"} {
		w, err := e.svc.CreateWorkspace(ctx, admin, name)
		must(t, err)
		spaces[mode] = w.ID
		must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
		must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, viewer.ID, 0))
	}

	cases := accessCases()
	pageOf := map[int]Page{}
	for i, c := range cases {
		o := owner
		if c.owner {
			o = viewer
		}
		p, err := e.svc.Create(ctx, o, fmt.Sprintf("matrixtok%d", i), site("v1"))
		must(t, err)
		if c.userShare != RoleNone {
			must(t, e.svc.SetShare(ctx, o, p.ID, viewer.Email, c.userShare))
		}
		if c.grShare != RoleNone {
			must(t, e.svc.SetGroupShare(ctx, o, p.ID, shareGroup.ID, c.grShare))
		}
		if c.team != RoleNone {
			must(t, e.svc.SetTeamAccess(ctx, o, p.ID, c.team))
		}
		if c.ws != wsNone {
			must(t, e.svc.MoveToWorkspace(ctx, o, p.ID, spaces[c.ws], ""))
		}
		if c.trashed {
			must(t, e.svc.Delete(ctx, o, p.ID))
		}
		pageOf[i] = p
	}
	must(t, e.svc.RemoveWorkspaceMember(ctx, admin, spaces[wsNotMember], viewer.ID, 0))
	must(t, e.svc.RemoveWorkspaceMember(ctx, admin, spaces[wsViaGroup], viewer.ID, 0))
	must(t, e.svc.AddWorkspaceMember(ctx, admin, spaces[wsViaGroup], 0, memberGroup.ID))

	idsOf := func(f ListFilter) []string {
		ps, err := e.svc.List(ctx, viewer, f)
		must(t, err)
		return ids(ps)
	}
	all, shared, team := idsOf(ListFilter{Tab: TabAll}), idsOf(ListFilter{Tab: TabShared}), idsOf(ListFilter{Tab: TabTeam})
	found := idsOf(ListFilter{Tab: TabAll, Query: "matrixtok"})

	for i, c := range cases {
		p := pageOf[i]
		want := c.want()
		got, err := e.svc.Get(ctx, viewer, p.ID)
		switch {
		case want == RoleNone && !errors.Is(err, ErrNotFound):
			t.Errorf("%v: Get err = %v, want ErrNotFound", c, err)
		case want != RoleNone && (err != nil || got.MyRole != want):
			t.Errorf("%v: Get = %v, %v, want %v", c, got.MyRole, err, want)
		}
		visible := want != RoleNone && !c.trashed
		acc, err := e.svc.Access(ctx, viewer.ID, p.ID)
		if visible != (err == nil) || (visible && acc.MyRole != want) {
			t.Errorf("%v: Access = %v, %v, want visible=%v %v", c, acc.MyRole, err, visible, want)
		}
		if slices.Contains(all, p.ID) != visible {
			t.Errorf("%v: List all = %v, want %v", c, !visible, visible)
		}
		if slices.Contains(found, p.ID) != visible {
			t.Errorf("%v: search = %v, want %v", c, !visible, visible)
		}
		if slices.Contains(shared, p.ID) != c.shared() {
			t.Errorf("%v: List shared = %v, want %v", c, !c.shared(), c.shared())
		}
		if slices.Contains(team, p.ID) != c.teamApplies() {
			t.Errorf("%v: List team = %v, want %v", c, !c.teamApplies(), c.teamApplies())
		}
		vs, err := e.svc.Viewers(ctx, p.ID)
		must(t, err)
		inViewers := slices.ContainsFunc(vs, func(u auth.User) bool { return u.ID == viewer.ID })
		if inViewers != visible {
			t.Errorf("%v: Viewers has viewer = %v, want %v", c, inViewers, visible)
		}
	}
}

func TestGroupShareRespectsWhitelist(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, gone := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "gone@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "G")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, g.ID, gone.ID))
	p := e.create(t, owner, "p")
	must(t, e.svc.SetGroupShare(ctx, owner, p.ID, g.ID, RoleEdit))
	must(t, e.users.RemoveAllowed(ctx, gone.Email))
	vs, err := e.svc.Viewers(ctx, p.ID)
	must(t, err)
	if slices.ContainsFunc(vs, func(u auth.User) bool { return u.ID == gone.ID }) {
		t.Error("de-whitelisted group member is still a viewer")
	}
	if _, err := e.svc.Access(ctx, gone.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Access = %v, want ErrNotFound", err)
	}
}

func TestWorkspaceOwnersAndTags(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, outsider := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "out@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	p := e.create(t, owner, "p")
	must(t, e.svc.SetTeamAccess(ctx, owner, p.ID, RoleView))
	_, err = e.svc.SetTags(ctx, owner, p.ID, []string{"bimat"})
	must(t, err)
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	people, err := e.svc.Owners(ctx, outsider)
	must(t, err)
	if len(people) != 0 {
		t.Errorf("Owners = %v, want none", people)
	}
	tags, err := e.svc.TeamTags(ctx, outsider)
	must(t, err)
	if len(tags) != 0 {
		t.Errorf("TeamTags = %v, want none", tags)
	}
}

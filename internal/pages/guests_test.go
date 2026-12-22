package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
)

func (e *env) guest(t testing.TB, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	u, err := e.users.UpsertUser(ctx, email, "Khách", "")
	if err != nil {
		t.Fatal(err)
	}
	u, err = e.users.UserByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) realClock() { e.clock.t = time.Now() }

type guestCase struct {
	invite    string
	expired   bool
	team      Role
	grShare   bool
	ws        bool
	userShare bool
	trashed   bool
}

func (c guestCase) String() string {
	return fmt.Sprintf("invite=%q expired=%v team=%v group=%v ws=%v share=%v trashed=%v",
		c.invite, c.expired, c.team, c.grShare, c.ws, c.userShare, c.trashed)
}

func (c guestCase) want() Role {
	if c.invite == "" || c.expired || c.trashed {
		return RoleNone
	}
	if c.invite == "edit" {
		return RoleEdit
	}
	return RoleView
}

func guestCases() []guestCase {
	var out []guestCase
	for _, inv := range []string{"", "view", "comment", "edit"} {
		for _, expired := range []bool{false, true} {
			for _, team := range []Role{RoleNone, RoleView, RoleEdit} {
				for _, gr := range []bool{false, true} {
					for _, ws := range []bool{false, true} {
						for _, sh := range []bool{false, true} {
							for _, tr := range []bool{false, true} {
								if inv == "" && expired {
									continue
								}
								out = append(out, guestCase{inv, expired, team, gr, ws, sh, tr})
							}
						}
					}
				}
			}
		}
	}
	return out
}

func TestGuestAccessMatrix(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	owner := e.user(t, "owner@x.com")
	g := e.guest(t, "guest@out.test")
	other := e.guest(t, "other@out.test")
	grp, err := e.svc.CreateGroup(ctx, admin, "Nhóm")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, grp.ID, g.ID))
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, g.ID, 0))

	keep := e.create(t, owner, "keeps the other guest a guest")
	must(t, e.svc.InviteGuest(ctx, owner, keep.ID, other.Email, "view", time.Now().Add(time.Hour)))

	cases := guestCases()
	pageOf := map[int]Page{}
	for i, c := range cases {
		p, err := e.svc.Create(ctx, owner, fmt.Sprintf("guesttok%d", i), site("v1"))
		must(t, err)
		if c.invite != "" {
			must(t, e.svc.InviteGuest(ctx, owner, p.ID, g.Email, c.invite, time.Now().Add(time.Hour)))
			if c.expired {
				_, err := e.svc.db.Exec(`UPDATE page_guests SET expires_at = ? WHERE page_id = ?`, time.Now().Add(-time.Minute).Unix(), p.ID)
				must(t, err)
			}
		}
		if c.team != RoleNone {
			must(t, e.svc.SetTeamAccess(ctx, owner, p.ID, c.team))
		}
		if c.grShare {
			must(t, e.svc.SetGroupShare(ctx, owner, p.ID, grp.ID, RoleEdit))
		}
		if c.ws {
			must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
		}
		if c.userShare {
			_, err := e.svc.db.Exec(`INSERT INTO page_shares(page_id, email, role) VALUES (?, ?, 'edit')`, p.ID, g.Email)
			must(t, err)
		}
		if c.trashed {
			must(t, e.svc.Delete(ctx, owner, p.ID))
		}
		pageOf[i] = p
	}
	g, err = e.users.UserByID(ctx, g.ID)
	must(t, err)
	if !g.External {
		t.Fatal("invited user is not external")
	}

	idsOf := func(f ListFilter) []string {
		ps, err := e.svc.List(ctx, g, f)
		must(t, err)
		return ids(ps)
	}
	all, team, shared := idsOf(ListFilter{Tab: TabAll}), idsOf(ListFilter{Tab: TabTeam}), idsOf(ListFilter{Tab: TabShared})
	found := idsOf(ListFilter{Tab: TabAll, Query: "guesttok"})
	if len(team) != 0 {
		t.Errorf("guest team tab = %v, want none", team)
	}
	for i, c := range cases {
		p := pageOf[i]
		want := c.want()
		got, err := e.svc.Get(ctx, g, p.ID)
		switch {
		case want == RoleNone && !errors.Is(err, ErrNotFound):
			t.Errorf("%v: Get err = %v, want ErrNotFound", c, err)
		case want != RoleNone && (err != nil || got.MyRole != want || got.ViewOnly != (c.invite == "view")):
			t.Errorf("%v: Get = %v viewOnly=%v, %v, want %v", c, got.MyRole, got.ViewOnly, err, want)
		}
		if err == nil && got.OwnerEmail != "" {
			t.Errorf("%v: guest sees owner email %q", c, got.OwnerEmail)
		}
		visible := want != RoleNone
		acc, err := e.svc.Access(ctx, g.ID, p.ID)
		if visible != (err == nil) || (visible && acc.MyRole != want) {
			t.Errorf("%v: Access = %v, %v, want visible=%v %v", c, acc.MyRole, err, visible, want)
		}
		if slices.Contains(all, p.ID) != visible {
			t.Errorf("%v: List all = %v, want %v", c, !visible, visible)
		}
		if slices.Contains(found, p.ID) != visible {
			t.Errorf("%v: search = %v, want %v", c, !visible, visible)
		}
		if slices.Contains(shared, p.ID) != visible {
			t.Errorf("%v: List shared = %v, want %v", c, !visible, visible)
		}
		vs, err := e.svc.Viewers(ctx, p.ID)
		must(t, err)
		if slices.ContainsFunc(vs, func(u auth.User) bool { return u.ID == g.ID }) != visible {
			t.Errorf("%v: Viewers has guest = %v, want %v", c, !visible, visible)
		}
		if _, err := e.svc.Access(ctx, other.ID, p.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: other guest Access = %v, want ErrNotFound", c, err)
		}
	}
	owners, err := e.svc.Owners(ctx, other)
	must(t, err)
	tags, err := e.svc.TeamTags(ctx, other)
	must(t, err)
	folders, err := e.svc.Folders(ctx, other)
	must(t, err)
	if len(owners) != 1 || len(tags) != 0 || len(folders) != 0 {
		t.Errorf("other guest sees owners=%v tags=%v folders=%v", owners, tags, folders)
	}
}

func TestGuestInviteRules(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	owner, editor, viewer := e.user(t, "owner@x.com"), e.user(t, "editor@x.com"), e.user(t, "viewer@x.com")
	p := e.create(t, owner, "p")
	must(t, e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit))
	must(t, e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView))
	soon := time.Now().Add(24 * time.Hour)
	var actions []string
	e.svc.OnAudit(func(_ context.Context, _ int64, action, _ string, _ map[string]any) {
		actions = append(actions, action)
	})

	if err := e.svc.InviteGuest(ctx, viewer, p.ID, "g@out.test", "view", soon); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer invite = %v, want ErrForbidden", err)
	}
	for _, bad := range []struct{ email, role string }{
		{"viewer@x.com", "view"}, {"admin@example.com", "view"}, {"not-an-email", "view"}, {"g@out.test", "owner"}, {"g@out.test", ""},
	} {
		if err := e.svc.InviteGuest(ctx, owner, p.ID, bad.email, bad.role, soon); !errors.Is(err, ErrInvalid) {
			t.Errorf("InviteGuest(%q, %q) = %v, want ErrInvalid", bad.email, bad.role, err)
		}
	}
	for _, when := range []time.Time{time.Now().Add(-time.Hour), time.Now().Add(400 * 24 * time.Hour)} {
		if err := e.svc.InviteGuest(ctx, owner, p.ID, "g@out.test", "view", when); !errors.Is(err, ErrInvalid) {
			t.Errorf("InviteGuest expiring %v = %v, want ErrInvalid", when, err)
		}
	}
	must(t, e.svc.InviteGuest(ctx, editor, p.ID, " G@Out.test ", "comment", soon))
	must(t, e.svc.InviteGuest(ctx, owner, p.ID, "g@out.test", "edit", soon))
	list, err := e.svc.PageGuests(ctx, editor, p.ID)
	must(t, err)
	if len(list) != 1 || list[0].Email != "g@out.test" || list[0].Role != "edit" || list[0].ExpiresAt.Unix() != soon.Unix() {
		t.Fatalf("PageGuests = %+v", list)
	}
	if _, err := e.svc.PageGuests(ctx, viewer, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer PageGuests = %v, want ErrForbidden", err)
	}

	g := e.guest(t, "g@out.test")
	if err := e.svc.InviteGuest(ctx, g, p.ID, "h@out.test", "view", soon); !errors.Is(err, ErrForbidden) {
		t.Errorf("guest invite = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.Create(ctx, g, "mine", site("x")); !errors.Is(err, ErrForbidden) {
		t.Errorf("guest Create = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.PageGuests(ctx, g, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("guest PageGuests = %v, want ErrForbidden", err)
	}

	former := e.user(t, "former@x.com")
	e.create(t, former, "owned")
	must(t, e.users.RemoveAllowed(ctx, former.Email))
	if err := e.svc.InviteGuest(ctx, owner, p.ID, former.Email, "view", soon); !errors.Is(err, ErrInvalid) {
		t.Errorf("invite page owner = %v, want ErrInvalid", err)
	}

	must(t, e.svc.RevokeGuest(ctx, editor, p.ID, "G@out.test"))
	if _, err := e.svc.Access(ctx, g.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Access after revoke = %v, want ErrNotFound", err)
	}
	if !slices.Contains(actions, "guest_invite") || !slices.Contains(actions, "guest_revoke") {
		t.Errorf("audit = %v, want guest_invite and guest_revoke", actions)
	}
}

func TestGuestViewOnlyCannotComment(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	view, comment := e.create(t, owner, "v"), e.create(t, owner, "c")
	soon := time.Now().Add(time.Hour)
	must(t, e.svc.InviteGuest(ctx, owner, view.ID, "g@out.test", "view", soon))
	must(t, e.svc.InviteGuest(ctx, owner, comment.ID, "g@out.test", "comment", soon))
	g := e.guest(t, "g@out.test")
	if _, err := e.svc.AddComment(ctx, g, view.ID, "xin chào"); !errors.Is(err, ErrForbidden) {
		t.Errorf("view guest comment = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.AddComment(ctx, g, comment.ID, "xin chào"); err != nil {
		t.Errorf("comment guest comment = %v", err)
	}
	if _, err := e.svc.NewVersion(ctx, g, comment.ID, 1, site("x"), nil); !errors.Is(err, ErrForbidden) {
		t.Errorf("comment guest NewVersion = %v, want ErrForbidden", err)
	}
}

func TestAdminGuests(t *testing.T) {
	e := newEnv(t)
	e.realClock()
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	a, b := e.create(t, owner, "a"), e.create(t, owner, "b")
	soon := time.Now().Add(time.Hour)
	must(t, e.svc.InviteGuest(ctx, owner, a.ID, "g@out.test", "view", soon))
	must(t, e.svc.InviteGuest(ctx, owner, b.ID, "g@out.test", "edit", soon))
	g := e.guest(t, "g@out.test")
	tok, err := e.users.CreateSession(ctx, g.ID)
	must(t, err)

	if _, err := e.svc.AllGuests(ctx, owner); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin AllGuests = %v, want ErrForbidden", err)
	}
	all, err := e.svc.AllGuests(ctx, admin)
	must(t, err)
	if len(all) != 2 || all[0].PageTitle == "" || all[0].InvitedBy != "owner@x.com" {
		t.Fatalf("AllGuests = %+v", all)
	}
	if err := e.svc.RevokeGuestEverywhere(ctx, owner, "g@out.test"); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin RevokeGuestEverywhere = %v, want ErrForbidden", err)
	}
	must(t, e.svc.RevokeGuestEverywhere(ctx, admin, "g@out.test"))
	if all, _ := e.svc.AllGuests(ctx, admin); len(all) != 0 {
		t.Errorf("AllGuests after revoke = %+v", all)
	}
	if _, err := e.users.SessionUser(ctx, tok); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("guest session after revoke = %v, want ErrNoSession", err)
	}
}

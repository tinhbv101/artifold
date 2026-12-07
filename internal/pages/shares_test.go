package pages

import (
	"context"
	"errors"
	"testing"
)

func TestShares(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, b, c := e.user(t, "owner@x.com"), e.user(t, "b@x.com"), e.user(t, "c@x.com")
	p := e.create(t, owner, "t")

	if err := e.svc.SetShare(ctx, owner, p.ID, "B@X.com ", RoleView); err != nil {
		t.Fatal(err)
	}
	ps, err := e.svc.List(ctx, b, ListFilter{Tab: TabShared})
	if err != nil || len(ps) != 1 || ps[0].ID != p.ID || ps[0].MyRole != RoleView || ps[0].OwnerEmail != "owner@x.com" {
		t.Fatalf("b shared = %+v, %v", ps, err)
	}
	if ids := listIDs(t, e, owner, TabShared); len(ids) != 0 {
		t.Errorf("owner shared tab = %v", ids)
	}
	if err := e.svc.SetShare(ctx, owner, p.ID, "b@x.com", RoleEdit); err != nil {
		t.Fatal(err)
	}
	shares, err := e.svc.ListShares(ctx, owner, p.ID)
	if err != nil || len(shares) != 1 || shares[0] != (Share{Email: "b@x.com", Role: RoleEdit}) {
		t.Errorf("shares = %+v, %v", shares, err)
	}
	if err := e.svc.SetShare(ctx, owner, p.ID, "typo@x.com", RoleView); !errors.Is(err, ErrInvalid) {
		t.Errorf("non-whitelisted share err = %v", err)
	}
	for _, r := range []Role{RoleNone, RoleOwner} {
		if err := e.svc.SetShare(ctx, owner, p.ID, "c@x.com", r); !errors.Is(err, ErrInvalid) {
			t.Errorf("share role %v err = %v", r, err)
		}
	}
	if err := e.svc.RemoveShare(ctx, owner, p.ID, " B@x.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, b, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("b after unshare = %v", err)
	}

	if ids := listIDs(t, e, c, TabTeam); len(ids) != 0 {
		t.Errorf("team tab before = %v", ids)
	}
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleEdit); err != nil {
		t.Fatal(err)
	}
	ps, err = e.svc.List(ctx, c, ListFilter{Tab: TabTeam})
	if err != nil || len(ps) != 1 || ps[0].MyRole != RoleEdit || ps[0].TeamAccess != RoleEdit {
		t.Fatalf("c team = %+v, %v", ps, err)
	}
	if ids := listIDs(t, e, owner, TabTeam); len(ids) != 0 {
		t.Errorf("owner team tab = %v", ids)
	}
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleNone); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Get(ctx, c, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("c after team off = %v", err)
	}
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleOwner); !errors.Is(err, ErrInvalid) {
		t.Errorf("team owner err = %v", err)
	}
}

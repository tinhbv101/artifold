package pages

import (
	"context"
	"reflect"
	"testing"
)

type auditCall struct {
	actor          int64
	action, pageID string
	details        map[string]any
}

func TestAuditHooks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var calls []auditCall
	e.svc.OnAudit(func(_ context.Context, actor int64, action, pageID string, details map[string]any) {
		calls = append(calls, auditCall{actor, action, pageID, details})
	})
	owner, friend := e.user(t, "owner@x.com"), e.user(t, "friend@x.com")
	p := e.create(t, owner, "Một")
	if err := e.svc.Rename(ctx, friend, p.ID, "x"); err == nil {
		t.Fatal("friend renamed")
	}
	steps := []func() error{
		func() error { _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); return err },
		func() error { _, err := e.svc.RestoreVersion(ctx, owner, p.ID, 1); return err },
		func() error { return e.svc.Rename(ctx, owner, p.ID, "Hai") },
		func() error { return e.svc.SetShare(ctx, owner, p.ID, "friend@x.com", RoleView) },
		func() error { return e.svc.RemoveShare(ctx, owner, p.ID, "friend@x.com") },
		func() error { return e.svc.SetTeamAccess(ctx, owner, p.ID, RoleEdit) },
		func() error { _, err := e.svc.EnablePublicLink(ctx, owner, p.ID); return err },
		func() error { return e.svc.DisablePublicLink(ctx, owner, p.ID) },
		func() error { return e.svc.Delete(ctx, owner, p.ID) },
		func() error { return e.svc.Restore(ctx, owner, p.ID, "") },
	}
	for i, s := range steps {
		if err := s(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	want := []auditCall{
		{owner.ID, "create", p.ID, map[string]any{"title": "Một"}},
		{owner.ID, "publish", p.ID, map[string]any{"version": 2}},
		{owner.ID, "publish", p.ID, map[string]any{"version": 3}},
		{owner.ID, "rename", p.ID, map[string]any{"title": "Hai"}},
		{owner.ID, "share", p.ID, map[string]any{"email": "friend@x.com", "role": "view"}},
		{owner.ID, "unshare", p.ID, map[string]any{"email": "friend@x.com"}},
		{owner.ID, "team_access", p.ID, map[string]any{"role": "edit"}},
		{owner.ID, "public_link_on", p.ID, nil},
		{owner.ID, "public_link_off", p.ID, nil},
		{owner.ID, "delete", p.ID, nil},
		{owner.ID, "restore", p.ID, nil},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls:\n%v\nwant:\n%v", calls, want)
	}
}

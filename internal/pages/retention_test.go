package pages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTrashDaysSetting(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	if d, err := e.svc.TrashDays(ctx); err != nil || d != 0 {
		t.Fatalf("default TrashDays = %d, %v", d, err)
	}
	if err := e.svc.SetTrashDays(ctx, owner, 3); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin = %v", err)
	}
	for _, bad := range []int{-1, 3651} {
		if err := e.svc.SetTrashDays(ctx, admin, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("SetTrashDays(%d) = %v", bad, err)
		}
	}
	must(t, e.svc.SetTrashDays(ctx, admin, 7))
	if d, _ := e.svc.TrashDays(ctx); d != 7 {
		t.Errorf("TrashDays = %d", d)
	}
	if got := e.svc.TrashRetention(ctx, 30*24*time.Hour); got != 7*24*time.Hour {
		t.Errorf("TrashRetention = %v", got)
	}
	must(t, e.svc.SetTrashDays(ctx, admin, 0))
	if got := e.svc.TrashRetention(ctx, 30*24*time.Hour); got != 30*24*time.Hour {
		t.Errorf("TrashRetention after reset = %v", got)
	}
}

func TestWorkspaceRetention(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "Dự án")
	must(t, err)
	other, err := e.svc.CreateWorkspace(ctx, admin, "Khác")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	must(t, e.svc.AddWorkspaceMember(ctx, admin, other.ID, owner.ID, 0))
	stale, fresh, touched, outside, elsewhere := e.create(t, owner, "cũ"), e.create(t, owner, "mới"), e.create(t, owner, "sửa lại"), e.create(t, owner, "ngoài"), e.create(t, owner, "khác")
	for _, p := range []Page{stale, fresh, touched} {
		must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	}
	must(t, e.svc.MoveToWorkspace(ctx, owner, elsewhere.ID, other.ID, ""))

	if err := e.svc.SetRetention(ctx, owner, w.ID, 30, 7); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin SetRetention = %v", err)
	}
	if err := e.svc.SetRetention(ctx, admin, w.ID, 30, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("zero grace = %v", err)
	}
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 30, 7))
	if pol, err := e.svc.Retentions(ctx); err != nil || pol[w.ID] != (Retention{Days: 30, GraceDays: 7}) || len(pol) != 1 {
		t.Fatalf("Retentions = %v, %v", pol, err)
	}

	type warn struct {
		page  string
		owner int64
	}
	var warned []warn
	e.svc.OnRetentionWarning(func(pageID string, ownerID int64, _ time.Time) { warned = append(warned, warn{pageID, ownerID}) })

	e.clock.add(31 * 24 * time.Hour)
	_, err = e.svc.NewVersion(ctx, owner, fresh.ID, 1, site("v2"), nil)
	must(t, err)
	n, trashed, err := e.svc.ApplyRetention(ctx)
	must(t, err)
	if n != 2 || trashed != 0 || len(warned) != 2 {
		t.Fatalf("first run warned %d trashed %d: %v", n, trashed, warned)
	}
	if n, _, _ := e.svc.ApplyRetention(ctx); n != 0 {
		t.Errorf("second run warned again: %d", n)
	}
	e.clock.add(3 * 24 * time.Hour)
	_, err = e.svc.NewVersion(ctx, owner, touched.ID, 1, site("v2"), nil)
	must(t, err)
	e.clock.add(5 * 24 * time.Hour)
	_, trashed, err = e.svc.ApplyRetention(ctx)
	must(t, err)
	if trashed != 1 {
		t.Fatalf("trashed = %d, want 1", trashed)
	}
	for _, c := range []struct {
		p       Page
		trashed bool
	}{{stale, true}, {fresh, false}, {touched, false}, {outside, false}, {elsewhere, false}} {
		got, err := e.svc.Get(ctx, owner, c.p.ID)
		must(t, err)
		if (got.DeletedAt != nil) != c.trashed {
			t.Errorf("%s trashed = %v, want %v", c.p.Title, got.DeletedAt != nil, c.trashed)
		}
	}
	if n, _ := e.svc.PurgeTrash(ctx, e.clock.now().Add(-time.Hour)); n != 0 {
		t.Errorf("retention hard-deleted %d pages", n)
	}
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 0, 0))
	if pol, _ := e.svc.Retentions(ctx); len(pol) != 0 {
		t.Errorf("Retentions after off = %v", pol)
	}
}

func TestRetentionRestartsAfterRestore(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	p := e.create(t, owner, "p")
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 10, 2))
	e.clock.add(11 * 24 * time.Hour)
	_, _, err = e.svc.ApplyRetention(ctx)
	must(t, err)
	e.clock.add(3 * 24 * time.Hour)
	if _, n, _ := e.svc.ApplyRetention(ctx); n != 1 {
		t.Fatalf("trashed = %d", n)
	}
	must(t, e.svc.Restore(ctx, owner, p.ID, ""))
	if w, n, _ := e.svc.ApplyRetention(ctx); n != 0 || w != 1 {
		t.Errorf("after restore warned %d trashed %d, want a new warning", w, n)
	}
}

func TestRetentionWarningsResetWhenPolicyOrWorkspaceChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "W")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	a, b := e.create(t, owner, "a"), e.create(t, owner, "b")
	must(t, e.svc.MoveToWorkspace(ctx, owner, a.ID, w.ID, ""))
	must(t, e.svc.MoveToWorkspace(ctx, owner, b.ID, w.ID, ""))
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 10, 2))
	e.clock.add(11 * 24 * time.Hour)
	if n, _, _ := e.svc.ApplyRetention(ctx); n != 2 {
		t.Fatalf("warned = %d", n)
	}
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 0, 0))
	must(t, e.svc.MoveToWorkspace(ctx, owner, b.ID, 0, ""))
	e.clock.add(5 * 24 * time.Hour)
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 10, 2))
	must(t, e.svc.MoveToWorkspace(ctx, owner, b.ID, w.ID, ""))
	warned, trashed, err := e.svc.ApplyRetention(ctx)
	must(t, err)
	if warned != 2 || trashed != 0 {
		t.Errorf("after re-enabling: warned %d trashed %d, want fresh warnings and no trash", warned, trashed)
	}
}

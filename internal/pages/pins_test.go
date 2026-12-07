package pages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPins(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, other := e.user(t, "owner@x.com"), e.user(t, "v@x.com"), e.user(t, "other@x.com")
	old := e.create(t, owner, "old")
	e.clock.add(time.Minute)
	e.create(t, owner, "new")
	if err := e.svc.SetShare(ctx, owner, old.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}

	list := func() []string {
		ps, err := e.svc.List(ctx, owner, ListFilter{Tab: TabMine})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range ps {
			out = append(out, p.Title)
		}
		return out
	}
	if got := list(); got[0] != "new" {
		t.Fatalf("unpinned order = %v", got)
	}
	if err := e.svc.Pin(ctx, owner, old.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Pin(ctx, owner, old.ID, true); err != nil {
		t.Fatalf("pin twice: %v", err)
	}
	if got := list(); got[0] != "old" {
		t.Errorf("pinned order = %v", got)
	}
	if p, err := e.svc.Get(ctx, owner, old.ID); err != nil || !p.Pinned {
		t.Errorf("owner Get pinned = %+v, %v", p.Pinned, err)
	}
	// Pins are per user.
	if p, err := e.svc.Get(ctx, viewer, old.ID); err != nil || p.Pinned {
		t.Errorf("viewer sees owner's pin: %v %v", p.Pinned, err)
	}
	if err := e.svc.Pin(ctx, viewer, old.ID, true); err != nil {
		t.Errorf("viewer pin: %v", err)
	}
	if err := e.svc.Pin(ctx, other, old.ID, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger pin err = %v", err)
	}
	if err := e.svc.Pin(ctx, owner, old.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[0] != "new" {
		t.Errorf("unpinned again order = %v", got)
	}
	if p, _ := e.svc.Get(ctx, viewer, old.ID); !p.Pinned {
		t.Error("owner's unpin removed the viewer's pin")
	}
}

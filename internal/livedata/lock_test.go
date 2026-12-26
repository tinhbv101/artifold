package livedata

import (
	"context"
	"errors"
	"testing"

	"teampages/internal/pages"
)

func TestDataSourcesOfALockedPageStay(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, id := e.ownerWithSource(t)
	if err := e.ps.Lock(ctx, owner, id); err != nil {
		t.Fatal(err)
	}
	_, add := e.svc.AddSource(ctx, owner, id, SourceInput{Name: "more", Notion: dsA})
	_, set := e.svc.SetSources(ctx, owner, id, nil)
	for what, err := range map[string]error{"add": add, "set": set, "remove": e.svc.RemoveSource(ctx, owner, id, "tasks")} {
		if !errors.Is(err, pages.ErrLocked) {
			t.Errorf("%s = %v", what, err)
		}
	}
	if err := e.ps.Unlock(ctx, owner, id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveSource(ctx, owner, id, "tasks"); err != nil {
		t.Errorf("after unlocking: %v", err)
	}
}

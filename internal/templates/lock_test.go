package templates

import (
	"context"
	"testing"
)

func TestAPageMadeFromALockedOneIsOpen(t *testing.T) {
	e := newTeamEnv(t)
	ctx := context.Background()
	src := e.fromBuiltin(t, List()[0].Name)
	if err := e.ps.Lock(ctx, e.owner, src.ID); err != nil {
		t.Fatal(err)
	}
	tt, err := e.team.Save(ctx, e.owner, src.ID, "Mẫu", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.team.Create(ctx, e.owner, tt.Name, "Bản mới", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.ps.Get(ctx, e.owner, p.ID); err != nil || got.LockedAt != nil {
		t.Errorf("the new page = %+v %v", got, err)
	}
}

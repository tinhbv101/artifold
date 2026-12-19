package pages

import (
	"context"
	"errors"
	"testing"

	"teampages/internal/auth"
)

func TestAddBotComment(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, other := e.user(t, "owner@x.com"), e.user(t, "v@x.com"), e.user(t, "other@x.com")
	p := e.create(t, owner, "t")
	if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}
	fired := 0
	e.svc.OnComment(func(string, auth.User, Comment) { fired++ })
	if _, err := e.svc.AddBotComment(ctx, viewer, p.ID, "AI (v)", "Trả lời"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddBotComment(ctx, other, p.ID, "AI (o)", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
	got, err := e.svc.ListComments(ctx, owner, p.ID)
	if err != nil || len(got) != 1 || got[0].Bot != "AI (v)" || got[0].Body != "Trả lời" {
		t.Fatalf("list = %+v, %v", got, err)
	}
	if fired != 0 {
		t.Fatal("a bot reply must not fire comment hooks")
	}
}

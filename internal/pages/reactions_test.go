package pages

import (
	"context"
	"errors"
	"testing"
)

func TestCommentReactions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, other := e.user(t, "owner@x.com"), e.user(t, "v@x.com"), e.user(t, "other@x.com")
	p := e.create(t, owner, "t")
	q := e.create(t, owner, "khác")
	if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}
	c, err := e.svc.AddComment(ctx, owner, p.ID, "Xem nhé")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct {
		who   string
		uid   int64
		emoji string
	}{{"viewer", viewer.ID, "👍"}, {"owner", owner.ID, "👍"}, {"owner", owner.ID, "🎉"}} {
		who := viewer
		if u.who == "owner" {
			who = owner
		}
		if err := e.svc.ToggleReaction(ctx, who, p.ID, c.ID, u.emoji); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.ListComments(ctx, viewer, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]Reaction{}
	for _, r := range got[0].Reactions {
		counts[r.Emoji] = r
	}
	if len(got[0].Reactions) != len(Reactions) || counts["👍"].Count != 2 || !counts["👍"].Mine || counts["🎉"].Count != 1 || counts["🎉"].Mine {
		t.Fatalf("reactions = %+v", got[0].Reactions)
	}
	if err := e.svc.ToggleReaction(ctx, viewer, p.ID, c.ID, "👍"); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.ListComments(ctx, viewer, p.ID)
	if r := got[0].Reactions[0]; r.Emoji != "👍" || r.Count != 1 || r.Mine {
		t.Errorf("after toggle off = %+v", r)
	}
	if err := e.svc.ToggleReaction(ctx, viewer, p.ID, c.ID, "💩"); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown emoji err = %v", err)
	}
	if err := e.svc.ToggleReaction(ctx, other, p.ID, c.ID, "👍"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger err = %v", err)
	}
	if err := e.svc.ToggleReaction(ctx, owner, q.ID, c.ID, "👍"); !errors.Is(err, ErrNotFound) {
		t.Errorf("comment of another page err = %v", err)
	}
}

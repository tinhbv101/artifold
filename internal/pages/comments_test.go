package pages

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

func TestComments(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, other := e.user(t, "owner@x.com"), e.user(t, "v@x.com"), e.user(t, "other@x.com")
	p := e.create(t, owner, "t")
	q := e.create(t, owner, "other page")
	if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.AddComment(ctx, viewer, p.ID, "  first <b>  "); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if _, err := e.svc.AddComment(ctx, owner, p.ID, "second"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("é", maxCommentRunes+1)} {
		if _, err := e.svc.AddComment(ctx, viewer, p.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddComment(%d runes) err = %v", len([]rune(bad)), err)
		}
	}
	if _, err := e.svc.AddComment(ctx, other, p.ID, "hi"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger add err = %v", err)
	}

	got, err := e.svc.ListComments(ctx, viewer, p.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("ListComments = %+v, %v", got, err)
	}
	if got[0].Body != "first <b>" || got[0].AuthorEmail != "v@x.com" || !got[0].CanDelete || got[1].CanDelete {
		t.Errorf("viewer's list = %+v", got)
	}
	if !got[1].CreatedAt.Equal(e.clock.now()) {
		t.Errorf("created at = %v", got[1].CreatedAt)
	}
	if mine, _ := e.svc.ListComments(ctx, owner, p.ID); !mine[0].CanDelete || !mine[1].CanDelete {
		t.Errorf("owner cannot delete all: %+v", mine)
	}
	if _, err := e.svc.ListComments(ctx, other, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger list err = %v", err)
	}

	// A viewer cannot delete the owner's comment, nor reach a comment through another page.
	if err := e.svc.DeleteComment(ctx, viewer, p.ID, got[1].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("viewer deletes owner's comment: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, owner, q.ID, got[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete via another page: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, viewer, p.ID, got[0].ID); err != nil {
		t.Errorf("viewer deletes own: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, owner, p.ID, got[1].ID); err != nil {
		t.Errorf("owner deletes: %v", err)
	}
	if left, _ := e.svc.ListComments(ctx, owner, p.ID); len(left) != 0 {
		t.Errorf("left = %+v", left)
	}
}

func TestOnCommentFiresAfterInsert(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.create(t, owner, "t")
	var got []Comment
	e.svc.OnComment(func(id string, actor auth.User, c Comment) {
		if id != p.ID || actor.ID != owner.ID {
			t.Errorf("OnComment(%s, %+v)", id, actor)
		}
		got = append(got, c)
	})
	c, err := e.svc.AddComment(ctx, owner, p.ID, " hi @b ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, owner, p.ID, " "); err == nil {
		t.Fatal("blank comment accepted")
	}
	if len(got) != 1 || got[0].ID != c.ID || got[0].Body != "hi @b" {
		t.Errorf("OnComment calls = %+v", got)
	}
}

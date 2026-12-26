package pages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTurningALinkOnWithOptionsIsOneStep(t *testing.T) {
	e := newEnv(t)
	owner, other := e.user(t, "owner@x.com"), e.user(t, "b@x.com")
	at, past, asked := e.clock.now().Add(time.Hour).Format(time.RFC3339), e.clock.now().Add(-time.Hour).Format(time.RFC3339), 0
	yes := func() error { asked++; return nil }
	no := errors.New("no")
	p, err := e.svc.Create(context.Background(), owner, "P", []File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	off := func(what string) {
		t.Helper()
		if tok, err := e.svc.PublicLink(context.Background(), owner, p.ID); err != nil || tok != "" {
			t.Fatalf("%s left the link on: %q %v", what, tok, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	full := LinkPatch{Password: "mật khẩu 1", OpensAt: &at}
	if _, err := e.svc.EnablePublicLinkWith(ctx, owner, p.ID, LinkPatch{Password: "short"}, yes); !errors.Is(err, ErrInvalid) || asked != 0 {
		t.Errorf("a bad password = %v, asked %d times before the slow part", err, asked)
	}
	off("a bad password")
	if _, err := e.svc.EnablePublicLinkWith(ctx, owner, p.ID, LinkPatch{Password: "mật khẩu 1", OpensAt: &past}, yes); !errors.Is(err, ErrInvalid) {
		t.Errorf("a past time = %v", err)
	}
	off("a past time")
	if _, err := e.svc.EnablePublicLinkWith(ctx, owner, p.ID, full, func() error { return no }); !errors.Is(err, no) {
		t.Errorf("a refused question = %v", err)
	}
	off("a refused question")
	if _, err := e.svc.EnablePublicLinkWith(ctx, other, p.ID, full, yes); err == nil {
		t.Error("someone else turned the link on")
	}
	off("someone else")
	if _, err := e.svc.EnablePublicLinkWith(ctx, owner, p.ID, full, func() error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
	off("a cancelled call")
	o, err := e.svc.EnablePublicLinkWith(context.Background(), owner, p.ID, full, yes)
	if err != nil || o.Token == "" || !o.HasPassword || o.OpensAt.IsZero() {
		t.Fatalf("on = %+v, %v", o, err)
	}
	if err := e.svc.Delete(context.Background(), owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EnablePublicLinkWith(context.Background(), owner, p.ID, full, yes); !errors.Is(err, ErrNotFound) {
		t.Errorf("a page in the trash = %v", err)
	}
}

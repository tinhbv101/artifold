package pages

import (
	"context"
	"errors"
	"testing"
)

func TestPublicLink(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor := e.user(t, "owner@x.com"), e.user(t, "ed@x.com")
	p := e.create(t, owner, "Public page")
	if err := e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if tok, err := e.svc.PublicLink(ctx, owner, p.ID); err != nil || tok != "" {
		t.Fatalf("PublicLink before enable = %q, %v", tok, err)
	}
	tok, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil || len(tok) < 40 {
		t.Fatalf("EnablePublicLink = %q, %v", tok, err)
	}
	if got, err := e.svc.PublicLink(ctx, owner, p.ID); err != nil || got != tok {
		t.Errorf("PublicLink = %q, %v", got, err)
	}
	pp, err := e.svc.PublicPage(ctx, tok)
	if err != nil || pp.ID != p.ID || pp.Title != "Public page" || pp.CurrentVersion != 1 {
		t.Fatalf("PublicPage = %+v, %v", pp, err)
	}

	// Only the owner manages the link.
	if _, err := e.svc.EnablePublicLink(ctx, editor, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor enable err = %v", err)
	}
	if err := e.svc.DisablePublicLink(ctx, editor, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor disable err = %v", err)
	}
	if _, err := e.svc.PublicLink(ctx, editor, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor read err = %v", err)
	}

	// Everyone with access sees that the page is public.
	if got, err := e.svc.Get(ctx, editor, p.ID); err != nil || !got.Public {
		t.Errorf("editor Get Public = %v, %v", got.Public, err)
	}
	// Enabling again keeps the link handed out; off then on issues a new one.
	if again, err := e.svc.EnablePublicLink(ctx, owner, p.ID); err != nil || again != tok {
		t.Errorf("enable twice = %q, %v", again, err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked token err = %v", err)
	}
	if got, _ := e.svc.Get(ctx, owner, p.ID); got.Public {
		t.Error("Public after disable")
	}
	tok2, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil || tok2 == tok {
		t.Fatalf("re-enable = %q, %v", tok2, err)
	}

	tok3, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil || tok3 != tok2 {
		t.Fatalf("enable again = %q, %v", tok3, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok3); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed page err = %v", err)
	}
	// Trash revokes the link for good, and a trashed page cannot get a new one.
	if err := e.svc.Restore(ctx, owner, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok3); !errors.Is(err, ErrNotFound) {
		t.Errorf("restored page revived old link: %v", err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EnablePublicLink(ctx, owner, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("enable on trashed page err = %v", err)
	}
	if _, err := e.svc.PublicPage(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty token err = %v", err)
	}
}

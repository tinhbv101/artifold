package pages

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

func init() { linkPasswordIter = 1000 }

func TestLinkPasswordIterProduction(t *testing.T) {
	if defaultLinkPasswordIter < 600_000 {
		t.Fatalf("PBKDF2 iterations = %d, want >= 600000", defaultLinkPasswordIter)
	}
}

func enableLink(t *testing.T, e *env, owner auth.User, title string) (Page, string) {
	t.Helper()
	p := e.create(t, owner, title)
	tok, err := e.svc.EnablePublicLink(context.Background(), owner, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p, tok
}

func TestLinkOptionsOwnerOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor := e.user(t, "owner@x.com"), e.user(t, "ed@x.com")
	p, tok := enableLink(t, e, owner, "P")
	if err := e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPublicLinkOptions(ctx, editor, p.ID, LinkUpdate{GuestComments: true}); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor set = %v", err)
	}
	if _, err := e.svc.PublicLinkOptions(ctx, editor, p.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor read = %v", err)
	}
	o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID)
	if err != nil || o.Token != tok || o.HasPassword || o.GuestComments || !o.ExpiresAt.IsZero() {
		t.Fatalf("options = %+v, %v", o, err)
	}
	q := e.create(t, owner, "No link")
	if err := e.svc.SetPublicLinkOptions(ctx, owner, q.ID, LinkUpdate{GuestComments: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("options without link = %v", err)
	}
}

func TestLinkExpiry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, "P")
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{ExpiresAt: e.clock.now().Add(-time.Second)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("past expiry = %v", err)
	}
	exp := e.clock.now().Add(time.Hour)
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	pp, err := e.svc.PublicPage(ctx, tok)
	if err != nil || !pp.ExpiresAt.Equal(exp) {
		t.Fatalf("before expiry = %+v, %v", pp, err)
	}
	if k, err := e.svc.PublicLiveKind(ctx, p.ID, pp.Gen); err != nil {
		t.Errorf("live kind before expiry = %q, %v", k, err)
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.PublicPage(ctx, tok); !errors.Is(err, ErrLinkExpired) {
		t.Errorf("at expiry = %v", err)
	}
	if _, err := e.svc.PublicLiveKind(ctx, p.ID, pp.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("live kind after expiry = %v", err)
	}
	if _, err := e.svc.PublicPage(ctx, "wrong-token"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong token = %v", err)
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); err != nil {
		t.Errorf("after clearing expiry = %v", err)
	}
}

func TestLinkPassword(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, "P")
	q, tok2 := enableLink(t, e, owner, "Q")
	for _, short := range []string{"abc", "1234567"} {
		if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{Password: short}); !errors.Is(err, ErrInvalid) {
			t.Errorf("short password %q = %v", short, err)
		}
	}
	for _, id := range []string{p.ID, q.ID} {
		if err := e.svc.SetPublicLinkOptions(ctx, owner, id, LinkUpdate{Password: "mật khẩu 1"}); err != nil {
			t.Fatal(err)
		}
	}
	pp, err := e.svc.PublicPage(ctx, tok)
	pq, _ := e.svc.PublicPage(ctx, tok2)
	if err != nil || len(pp.PasswordSalt) < 16 || bytes.Equal(pp.PasswordSalt, pq.PasswordSalt) {
		t.Fatalf("salts = %x %x, %v", pp.PasswordSalt, pq.PasswordSalt, err)
	}
	var hash []byte
	var iter int
	if err := e.svc.db.QueryRow(`SELECT password_hash, password_iter FROM page_links WHERE page_id = ?`, p.ID).Scan(&hash, &iter); err != nil {
		t.Fatal(err)
	}
	if iter != linkPasswordIter || len(hash) != 32 || bytes.Contains(hash, []byte("mật khẩu")) {
		t.Errorf("stored hash %x iter %d", hash, iter)
	}
	if ok, err := e.svc.CheckLinkPassword(ctx, tok, "mật khẩu 1"); err != nil || !ok {
		t.Errorf("right password = %v, %v", ok, err)
	}
	if ok, err := e.svc.CheckLinkPassword(ctx, tok, "mật khẩu 2"); err != nil || ok {
		t.Errorf("wrong password = %v, %v", ok, err)
	}
	if o, _ := e.svc.PublicLinkOptions(ctx, owner, p.ID); !o.HasPassword {
		t.Error("HasPassword false")
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	if o, _ := e.svc.PublicLinkOptions(ctx, owner, p.ID); !o.HasPassword || !o.GuestComments {
		t.Errorf("an update without password keeps it: %+v", o)
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{ClearPassword: true}); err != nil {
		t.Fatal(err)
	}
	if pp, _ := e.svc.PublicPage(ctx, tok); pp.PasswordSalt != nil {
		t.Error("password kept after clear")
	}
	if ok, _ := e.svc.CheckLinkPassword(ctx, tok, ""); ok {
		t.Error("empty password accepted on a link without one")
	}
	if err := e.svc.DisablePublicLink(ctx, owner, q.ID); err != nil {
		t.Fatal(err)
	}
	tok3, _ := e.svc.EnablePublicLink(ctx, owner, q.ID)
	if pq, _ := e.svc.PublicPage(ctx, tok3); pq.PasswordSalt == nil {
		t.Error("a re-enabled link lost its password")
	}
}

func TestGuestComments(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, editor := e.user(t, "owner@x.com"), e.user(t, "v@x.com"), e.user(t, "ed@x.com")
	p, tok := enableLink(t, e, owner, "P")
	for u, r := range map[auth.User]Role{viewer: RoleView, editor: RoleEdit} {
		if err := e.svc.SetShare(ctx, owner, p.ID, u.Email, r); err != nil {
			t.Fatal(err)
		}
	}
	var notified []int64
	e.svc.OnGuestComment(func(pageID string, c Comment) { notified = append(notified, c.ID) })

	if _, err := e.svc.AddGuestComment(ctx, tok, "An", "xin chào"); !errors.Is(err, ErrForbidden) {
		t.Errorf("guests off = %v", err)
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"", "x"}, {strings.Repeat("a", 51), "x"}, {"An", ""}, {"An", strings.Repeat("b", 1001)}} {
		if _, err := e.svc.AddGuestComment(ctx, tok, bad[0], bad[1]); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddGuestComment(%d, %d runes) = %v", len(bad[0]), len(bad[1]), err)
		}
	}
	if _, err := e.svc.AddGuestComment(ctx, "nope", "An", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bad token = %v", err)
	}
	g, err := e.svc.AddGuestComment(ctx, tok, " An ", " xin chào @owner ")
	if err != nil || g.AuthorName != "An" || g.Body != "xin chào @owner" || !g.Guest {
		t.Fatalf("AddGuestComment = %+v, %v", g, err)
	}
	if len(notified) != 1 || notified[0] != g.ID {
		t.Errorf("notified = %v", notified)
	}
	e.clock.add(time.Second)
	if _, err := e.svc.AddComment(ctx, viewer, p.ID, "member only"); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListGuestComments(ctx, tok)
	if err != nil || len(list) != 1 || list[0].Body != "xin chào @owner" {
		t.Fatalf("guest list = %+v, %v", list, err)
	}
	all, err := e.svc.ListComments(ctx, viewer, p.ID)
	if err != nil || len(all) != 2 || !all[0].Guest || all[0].CanDelete || all[1].Guest {
		t.Fatalf("member list = %+v, %v", all, err)
	}
	if err := e.svc.HideGuestComment(ctx, viewer, p.ID, g.ID, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer hide = %v", err)
	}
	if err := e.svc.DeleteGuestComment(ctx, viewer, p.ID, g.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer delete = %v", err)
	}
	if err := e.svc.HideGuestComment(ctx, editor, p.ID, g.ID, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.ListGuestComments(ctx, tok); len(list) != 0 {
		t.Errorf("hidden comment shown to guests: %+v", list)
	}
	if all, _ := e.svc.ListComments(ctx, editor, p.ID); !all[0].Hidden || !all[0].CanDelete {
		t.Errorf("editor list = %+v", all)
	}
	other, tok2 := enableLink(t, e, owner, "Other")
	_ = e.svc.SetPublicLinkOptions(ctx, owner, other.ID, LinkUpdate{GuestComments: true})
	g2, _ := e.svc.AddGuestComment(ctx, tok2, "B", "y")
	if err := e.svc.DeleteGuestComment(ctx, editor, p.ID, g2.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete another page's comment = %v", err)
	}
	if err := e.svc.DeleteGuestComment(ctx, owner, p.ID, g.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := e.svc.ListComments(ctx, owner, p.ID); len(all) != 1 {
		t.Errorf("after delete = %+v", all)
	}

	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true, ExpiresAt: e.clock.now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if _, err := e.svc.AddGuestComment(ctx, tok, "An", "late"); !errors.Is(err, ErrLinkExpired) {
		t.Errorf("expired link = %v", err)
	}
	if _, err := e.svc.ListGuestComments(ctx, tok); !errors.Is(err, ErrLinkExpired) {
		t.Errorf("expired list = %v", err)
	}
}

func TestPublicGuestLive(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, _ := enableLink(t, e, owner, "P")
	gen, _ := e.svc.PublicLinkGen(ctx, p.ID)
	if _, err := e.svc.PublicGuestLive(ctx, p.ID, gen); !errors.Is(err, ErrForbidden) {
		t.Errorf("guests off = %v", err)
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicGuestLive(ctx, p.ID, gen); err != nil {
		t.Errorf("guests on = %v", err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicGuestLive(ctx, p.ID, gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("link off = %v", err)
	}
}

package pages

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestLinkGenRevokesOnPasswordExpiryAndDisable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, "P")
	pp, err := e.svc.PublicPage(ctx, tok)
	if err != nil || pp.Gen == 0 {
		t.Fatalf("PublicPage = %+v, %v", pp, err)
	}
	if g, err := e.svc.PublicLinkGen(ctx, p.ID); err != nil || g != pp.Gen {
		t.Fatalf("PublicLinkGen = %d, %v; want %d", g, err, pp.Gen)
	}
	seen := map[int64]bool{pp.Gen: true}
	gen := func(step string) int64 {
		t.Helper()
		g, err := e.svc.PublicLinkGen(ctx, p.ID)
		if err != nil {
			t.Fatalf("%s: PublicLinkGen = %v", step, err)
		}
		return g
	}

	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	if g := gen("guests"); g != pp.Gen {
		t.Errorf("guest toggle changed gen %d -> %d", pp.Gen, g)
	}
	if _, err := e.svc.PublicLiveKind(ctx, p.ID, pp.Gen); err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}

	steps := []struct {
		name string
		up   LinkUpdate
	}{
		{"password", LinkUpdate{GuestComments: true, Password: "mật khẩu 1"}},
		{"expiry", LinkUpdate{GuestComments: true, ExpiresAt: e.clock.now().Add(time.Hour)}},
		{"clear password", LinkUpdate{GuestComments: true, ExpiresAt: e.clock.now().Add(time.Hour), ClearPassword: true}},
	}
	prev := pp.Gen
	for _, s := range steps {
		if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, s.up); err != nil {
			t.Fatal(err)
		}
		g := gen(s.name)
		if seen[g] {
			t.Errorf("%s: gen %d reused", s.name, g)
		}
		seen[g] = true
		if _, err := e.svc.PublicGuestLive(ctx, p.ID, prev); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: guest live with old gen = %v", s.name, err)
		}
		if _, err := e.svc.PublicGuestLive(ctx, p.ID, g); err != nil {
			t.Errorf("%s: guest live with new gen = %v", s.name, err)
		}
		prev = g
	}
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: false, ExpiresAt: e.clock.now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if g := gen("same expiry"); g != prev {
		t.Errorf("unchanged expiry bumped gen")
	}

	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicLinkGen(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("gen after disable = %v", err)
	}
	if _, err := e.svc.EnablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if g := gen("re-enable"); seen[g] {
		t.Errorf("re-enabled link reuses gen %d", g)
	}
}

func TestLinkReenableKeepsOptions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, "P")
	exp := e.clock.now().Add(48 * time.Hour)
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{ExpiresAt: exp, Password: "mật khẩu 1", GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID); err != nil || o.Token != "" {
		t.Fatalf("options while off = %+v, %v", o, err)
	}
	tok2, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil || tok2 == tok {
		t.Fatalf("re-enable = %q, %v", tok2, err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); !errors.Is(err, ErrNotFound) {
		t.Errorf("old token after re-enable = %v", err)
	}
	o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID)
	if err != nil || !o.HasPassword || !o.GuestComments || !o.ExpiresAt.Equal(exp) {
		t.Fatalf("options after re-enable = %+v, %v", o, err)
	}
	if ok, err := e.svc.CheckLinkPassword(ctx, tok2, "mật khẩu 1"); err != nil || !ok {
		t.Errorf("password after re-enable = %v, %v", ok, err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	tok3, _ := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if o, _ := e.svc.PublicLinkOptions(ctx, owner, p.ID); !o.HasPassword || o.Token != tok3 {
		t.Errorf("a second disable lost the saved options: %+v", o)
	}
}

func TestLinkOptionsAudited(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	var got []map[string]any
	e.svc.OnAudit(func(_ context.Context, _ int64, action, _ string, details map[string]any) {
		if action == "public_link_options" {
			got = append(got, details)
		}
	})
	p, _ := enableLink(t, e, owner, "P")
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{Password: "mật khẩu 1", GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["password"] != "set" || got[0]["guest_comments"] != true {
		t.Fatalf("audit = %+v", got)
	}
	for _, v := range got[0] {
		if s, ok := v.(string); ok && s == "mật khẩu 1" {
			t.Fatal("audit holds the password")
		}
	}
}

func TestPatchLinkOptions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, _ := enableLink(t, e, owner, "P")
	on, day := true, e.clock.now().In(LinkZone).AddDate(0, 0, 3).Format("2006-01-02")
	o, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{Expires: &day, Password: "mật khẩu 1", GuestComments: &on})
	if err != nil || !o.HasPassword || !o.GuestComments || o.ExpiresAt.IsZero() {
		t.Fatalf("patch = %+v, %v", o, err)
	}
	if got := o.ExpiresAt.In(LinkZone).AddDate(0, 0, -1).Format("2006-01-02"); got != day {
		t.Errorf("expiry day = %s, want %s", got, day)
	}
	gen, _ := e.svc.PublicLinkGen(ctx, p.ID)
	off := false
	o, err = e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{GuestComments: &off})
	if err != nil || !o.HasPassword || o.GuestComments || o.ExpiresAt.IsZero() {
		t.Fatalf("partial patch = %+v, %v", o, err)
	}
	if g, _ := e.svc.PublicLinkGen(ctx, p.ID); g != gen {
		t.Error("guest-only patch revoked tokens")
	}
	none := ""
	o, err = e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{Expires: &none, ClearPassword: true})
	if err != nil || o.HasPassword || !o.ExpiresAt.IsZero() {
		t.Fatalf("clear patch = %+v, %v", o, err)
	}
	bad := "31/12/2030"
	if _, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{Expires: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad date = %v", err)
	}
}

func TestGuestCommentsCappedPerPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, "P")
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{GuestComments: true}); err != nil {
		t.Fatal(err)
	}
	for i := range MaxGuestCommentsPerPage {
		if _, err := e.svc.AddGuestComment(ctx, tok, "An", "x"); err != nil {
			t.Fatalf("comment %d = %v", i, err)
		}
	}
	if _, err := e.svc.AddGuestComment(ctx, tok, "An", "x"); !errors.Is(err, ErrGuestLimit) {
		t.Errorf("over the cap = %v", err)
	}
}

func TestFolderAdminOverrideAndCap(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, admin, other := e.user(t, "a@x.com"), e.user(t, "admin@example.com"), e.user(t, "o@x.com")
	f, err := e.svc.CreateFolder(ctx, a, "Của A", 0)
	if err != nil {
		t.Fatal(err)
	}
	if fs, _ := e.svc.Folders(ctx, admin); len(fs) != 1 || !fs[0].CanManage {
		t.Errorf("admin folders = %+v", fs)
	}
	if fs, _ := e.svc.Folders(ctx, other); fs[0].CanManage {
		t.Error("another member can manage")
	}
	if err := e.svc.RenameFolder(ctx, admin, f.ID, "Đổi bởi admin"); err != nil {
		t.Errorf("admin rename = %v", err)
	}
	if err := e.svc.DeleteFolder(ctx, admin, f.ID); err != nil {
		t.Errorf("admin delete = %v", err)
	}
	for i := range MaxFoldersPerUser {
		if _, err := e.svc.CreateFolder(ctx, other, fmt.Sprint("f", i), 0); err != nil {
			t.Fatalf("folder %d = %v", i, err)
		}
	}
	if _, err := e.svc.CreateFolder(ctx, other, "one too many", 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("over the cap = %v", err)
	}
	if _, err := e.svc.CreateFolder(ctx, a, "still fine", 0); err != nil {
		t.Errorf("cap is per user: %v", err)
	}
}

func TestReenableDropsPastExpiry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, _ := enableLink(t, e, owner, "P")
	if err := e.svc.SetPublicLinkOptions(ctx, owner, p.ID, LinkUpdate{ExpiresAt: e.clock.now().Add(time.Hour), Password: "mật khẩu 1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(2 * time.Hour)
	tok, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); err != nil {
		t.Errorf("re-enabled link with a past expiry = %v", err)
	}
	if o, _ := e.svc.PublicLinkOptions(ctx, owner, p.ID); !o.ExpiresAt.IsZero() || !o.HasPassword {
		t.Errorf("options = %+v", o)
	}
}

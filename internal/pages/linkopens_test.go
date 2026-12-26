package pages

import (
	"context"
	"errors"
	"testing"
	"time"
)

func (e *env) schedule(t *testing.T, title string, up LinkUpdate) (Page, string) {
	t.Helper()
	owner := e.user(t, "owner@x.com")
	p, tok := enableLink(t, e, owner, title)
	if err := e.svc.SetPublicLinkOptions(context.Background(), owner, p.ID, up); err != nil {
		t.Fatal(err)
	}
	return p, tok
}

func TestLinkOpensAtItsTime(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	opens := e.clock.now().Add(time.Hour)
	p, tok := e.schedule(t, "Bí mật", LinkUpdate{OpensAt: opens, ExpiresAt: opens.Add(time.Hour), GuestComments: true, Password: "mật khẩu 1"})
	gen, err := e.svc.PublicLinkGen(ctx, p.ID)
	if err != nil {
		t.Fatalf("a waiting link has no generation: %v", err)
	}
	checks := map[string]func() error{
		"page":          func() error { _, err := e.svc.PublicPage(ctx, tok); return err },
		"guest list":    func() error { _, err := e.svc.ListGuestComments(ctx, tok); return err },
		"guest comment": func() error { _, err := e.svc.AddGuestComment(ctx, tok, "An", "x"); return err },
		"guest live":    func() error { _, err := e.svc.PublicGuestLive(ctx, p.ID, gen); return err },
		"live kind":     func() error { _, err := e.svc.PublicLiveKind(ctx, p.ID, gen); return err },
		"content token": func() error { return e.svc.PublicGenValid(ctx, p.ID, gen) },
	}
	e.clock.add(time.Hour - time.Second)
	for name, check := range checks {
		var pending *LinkPendingError
		if err := check(); !errors.As(err, &pending) && !errors.Is(err, ErrNotFound) {
			t.Errorf("%s before the time = %v", name, err)
		} else if pending != nil && !pending.OpensAt.Equal(opens) {
			t.Errorf("%s names %v, want %v", name, pending.OpensAt, opens)
		}
	}
	if got, err := e.svc.PublicPage(ctx, tok); err == nil || got.ID != "" || got.Title != "" || got.PasswordSalt != nil {
		t.Errorf("a waiting link tells about its page: %+v", got)
	}
	if _, err := e.svc.PublicPage(ctx, tok+"x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong token = %v", err)
	}
	e.clock.add(time.Second)
	for name, check := range checks {
		if err := check(); err != nil {
			t.Errorf("%s at the time = %v", name, err)
		}
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.PublicPage(ctx, tok); !errors.Is(err, ErrLinkExpired) {
		t.Errorf("after the expiry = %v", err)
	}
}

func TestPublicEmbedTitlesWaitForTheOpening(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.schedule(t, "Đích", LinkUpdate{OpensAt: e.clock.now().Add(time.Hour)})
	from := e.create(t, e.user(t, "owner@x.com"), "Nguồn")
	if err := e.svc.SetRefs(ctx, from.ID, []string{p.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.PublicEmbedTitles(ctx, from.ID); err != nil || len(got) != 0 {
		t.Errorf("before = %v, %v", got, err)
	}
	e.clock.add(time.Hour)
	if got, err := e.svc.PublicEmbedTitles(ctx, from.ID); err != nil || got[p.ID] != "Đích" {
		t.Errorf("after = %v, %v", got, err)
	}
}

func TestSetLinkOpening(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := e.clock.now()
	opens := now.Add(time.Hour)
	p, tok := e.schedule(t, "P", LinkUpdate{})
	owner := e.user(t, "owner@x.com")
	set := func(up LinkUpdate) error { return e.svc.SetPublicLinkOptions(ctx, owner, p.ID, up) }
	for name, up := range map[string]LinkUpdate{
		"after the expiry": {OpensAt: opens, ExpiresAt: opens.Add(-time.Minute)},
		"at the expiry":    {OpensAt: opens, ExpiresAt: opens},
		"in the past":      {OpensAt: now.Add(-time.Minute)},
	} {
		if err := set(up); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s = %v", name, err)
		}
	}
	open, err := e.svc.PublicPage(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	var changed int
	e.svc.OnAccessChange(func(string) { changed++ })
	if err := set(LinkUpdate{OpensAt: opens}); err != nil || changed != 1 {
		t.Fatalf("schedule = %v, access changes %d", err, changed)
	}
	if err := e.svc.PublicGenValid(ctx, p.ID, open.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("a viewer of the open link keeps access: %v", err)
	}
	if o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID); err != nil || !o.OpensAt.Equal(opens) {
		t.Errorf("options = %+v, %v", o, err)
	}
	e.clock.add(time.Hour)
	seen, err := e.svc.PublicPage(ctx, tok)
	if err != nil || seen.Gen == open.Gen {
		t.Fatalf("opened = %+v, %v", seen, err)
	}
	if o, _ := e.svc.PublicLinkOptions(ctx, owner, p.ID); !o.OpensAt.IsZero() {
		t.Errorf("a passed time is still named: %v", o.OpensAt)
	}
	for _, up := range []LinkUpdate{{OpensAt: opens, GuestComments: true}, {}} {
		if err := set(up); err != nil {
			t.Errorf("saving %+v = %v", up, err)
		}
		if err := e.svc.PublicGenValid(ctx, p.ID, seen.Gen); err != nil {
			t.Errorf("saving %+v ended the viewers' access: %v", up, err)
		}
	}
}

func TestPatchLinkOpening(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.schedule(t, "P", LinkUpdate{})
	owner := e.user(t, "owner@x.com")
	at := e.clock.now().Add(48 * time.Hour).Truncate(time.Second)
	text, on, none := at.In(LinkZone).Format(time.RFC3339), true, ""
	if o, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{OpensAt: &text}); err != nil || !o.OpensAt.Equal(at) {
		t.Fatalf("set = %+v, %v", o, err)
	}
	if o, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{GuestComments: &on}); err != nil || !o.OpensAt.Equal(at) {
		t.Fatalf("another option dropped the time: %+v, %v", o, err)
	}
	for _, bad := range []string{"2030-01-01", "2030-01-01T10:00", "tomorrow"} {
		if _, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{OpensAt: &bad}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q = %v", bad, err)
		}
	}
	if o, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, LinkPatch{OpensAt: &none}); err != nil || !o.OpensAt.IsZero() || !o.GuestComments {
		t.Fatalf("clear = %+v, %v", o, err)
	}
}

func TestLinkReopens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := e.clock.now()
	owner := e.user(t, "owner@x.com")
	at := func(d time.Duration) *string { s := now.Add(d).Format(time.RFC3339); return &s }
	day := func(n int) *string { s := now.In(LinkZone).AddDate(0, 0, n).Format("2006-01-02"); return &s }
	none := ""
	ask := func(id string, expires, opens *string) bool {
		t.Helper()
		got, err := e.svc.LinkReopens(ctx, owner, id, expires, opens)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	waiting, _ := e.schedule(t, "chờ", LinkUpdate{OpensAt: now.Add(time.Hour)})
	expired, _ := e.schedule(t, "hết hạn", LinkUpdate{ExpiresAt: now.Add(time.Second)})
	open, _ := e.schedule(t, "mở", LinkUpdate{})
	e.clock.add(time.Minute)
	for _, c := range []struct {
		name           string
		id             string
		expires, opens *string
		want           bool
	}{
		{"waiting, untouched", waiting.ID, nil, nil, false},
		{"waiting, same time", waiting.ID, &none, at(time.Hour), false},
		{"waiting, later", waiting.ID, nil, at(2 * time.Hour), false},
		{"waiting, sooner", waiting.ID, nil, at(30 * time.Minute), true},
		{"waiting, removed", waiting.ID, nil, &none, true},
		{"expired, extended", expired.ID, day(3), nil, true},
		{"expired, extended with an opening", expired.ID, day(3), at(time.Hour), true},
		{"expired, untouched", expired.ID, nil, at(time.Hour), false},
		{"open, scheduled", open.ID, nil, at(time.Hour), false},
	} {
		if got := ask(c.id, c.expires, c.opens); got != c.want {
			t.Errorf("%s = %v, want %v", c.name, got, c.want)
		}
	}
	bad := "mai"
	if _, err := e.svc.LinkReopens(ctx, owner, waiting.ID, nil, &bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad time = %v", err)
	}
}

func TestLinkOpeningAcrossOffTrashAndRestore(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	opens := e.clock.now().Add(time.Hour)
	p, _ := e.schedule(t, "P", LinkUpdate{OpensAt: opens})
	flip := func() string {
		t.Helper()
		if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
			t.Fatal(err)
		}
		tok, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	var pending *LinkPendingError
	if _, err := e.svc.PublicPage(ctx, flip()); !errors.As(err, &pending) || !pending.OpensAt.Equal(opens) {
		t.Fatalf("off and on lost the time: %v", err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Restore(ctx, owner, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID); err != nil || o.Token != "" {
		t.Fatalf("restore turned the link on: %+v, %v", o, err)
	}
	tok, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); !errors.As(err, &pending) {
		t.Errorf("a link turned off before the trash forgot its time: %v", err)
	}
	if err := e.svc.DisablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(2 * time.Hour)
	tok, err = e.svc.EnablePublicLink(ctx, owner, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicPage(ctx, tok); err != nil {
		t.Errorf("a time that passed while the link was off = %v", err)
	}
}

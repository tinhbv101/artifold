package pages

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
)

func TestOptionChangesDuringAPasswordChangeAreKept(t *testing.T) {
	linkPasswordIter = 2_000_000
	defer func() { linkPasswordIter = 1000 }()
	ctx := context.Background()
	yes := true
	var day, at string
	patch := func(p LinkPatch) func(*env, auth.User, string) error {
		return func(e *env, u auth.User, id string) error {
			_, err := e.svc.PatchPublicLinkOptions(ctx, u, id, p)
			return err
		}
	}
	off := func(e *env, u auth.User, id string) error { return e.svc.DisablePublicLink(ctx, u, id) }
	base := newEnv(t).clock.now()
	day, at = base.In(LinkZone).AddDate(0, 0, 5).Format("2006-01-02"), base.Add(time.Hour).Format(time.RFC3339)
	for name, c := range map[string]struct {
		other     func(*env, auth.User, string) error
		mayRefuse bool
		kept      func(LinkOptions) bool
	}{
		"opening time": {patch(LinkPatch{OpensAt: &at}), false, func(o LinkOptions) bool { return o.HasPassword && !o.OpensAt.IsZero() }},
		"expiry":       {patch(LinkPatch{Expires: &day}), false, func(o LinkOptions) bool { return o.HasPassword && !o.ExpiresAt.IsZero() }},
		"guests":       {patch(LinkPatch{GuestComments: &yes}), false, func(o LinkOptions) bool { return o.HasPassword && o.GuestComments }},
		"off":          {off, true, func(o LinkOptions) bool { return o.Token == "" }},
		"scheduled, off and on": {func(e *env, u auth.User, id string) error {
			_, err := e.svc.EnablePublicLink(ctx, u, id)
			return errors.Join(patch(LinkPatch{OpensAt: &at})(e, u, id), off(e, u, id), err, second(e.svc.EnablePublicLink(ctx, u, id)))
		}, false, func(o LinkOptions) bool { return o.HasPassword && !o.OpensAt.IsZero() }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p, _ := e.schedule(t, "P", LinkUpdate{})
			owner := e.user(t, "owner@x.com")
			done := make(chan error, 1)
			go func() { done <- patch(LinkPatch{Password: "mật khẩu mới"})(e, owner, p.ID) }()
			time.Sleep(40 * time.Millisecond)
			if err := c.other(e, owner, p.ID); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil && !(c.mayRefuse && errors.Is(err, ErrInvalid)) {
				t.Fatalf("password = %v", err)
			}
			if o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID); err != nil || !c.kept(o) {
				t.Errorf("after both = %+v, %v", o, err)
			}
		})
	}
}

func second(_ string, err error) error { return err }

func TestSimultaneousOptionChangesAreAllKept(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	yes, day, at := true, e.clock.now().In(LinkZone).AddDate(0, 0, 5).Format("2006-01-02"), e.clock.now().Add(time.Hour).Format(time.RFC3339)
	for range 40 {
		p, tok := enableLink(t, e, owner, "P")
		before, err := e.svc.PublicPage(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for _, change := range []LinkPatch{{OpensAt: &at}, {Expires: &day}, {GuestComments: &yes}} {
			wg.Go(func() {
				if _, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, change); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		o, err := e.svc.PublicLinkOptions(ctx, owner, p.ID)
		if err != nil || o.OpensAt.IsZero() || o.ExpiresAt.IsZero() || !o.GuestComments {
			t.Fatalf("a change was lost: %+v, %v", o, err)
		}
		if gen, err := e.svc.PublicLinkGen(ctx, p.ID); err != nil || gen == before.Gen {
			t.Fatalf("tokens from before the change are valid again: %v", err)
		}
	}
}

func TestLinkTimesStayWithinTenYears(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.schedule(t, "P", LinkUpdate{})
	owner := e.user(t, "owner@x.com")
	set := func(up LinkPatch) error {
		_, err := e.svc.PatchPublicLinkOptions(ctx, owner, p.ID, up)
		return err
	}
	now := e.clock.now()
	day := func(d int) *string { s := now.In(LinkZone).AddDate(10, 0, d).Format("2006-01-02"); return &s }
	hour := func(d int) *string { s := now.AddDate(10, 0, d).Format(time.RFC3339); return &s }
	far, yes := "9999-12-31T23:59:59-23:59", true
	for name, c := range map[string]LinkPatch{"day": {Expires: day(2)}, "time": {OpensAt: hour(2)}, "past year 9999": {OpensAt: &far}} {
		if err := set(c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if err := set(LinkPatch{Expires: day(0), OpensAt: hour(-1)}); err != nil {
		t.Errorf("within ten years = %v", err)
	}
	old := sql.NullInt64{Int64: 400_000_000_000, Valid: true}
	for _, col := range []string{"opens_at", "expires_at"} {
		if _, err := e.svc.db.Exec(`UPDATE page_links SET opens_at = NULL, expires_at = NULL WHERE page_id = ?`, p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.db.Exec(`UPDATE page_links SET `+col+` = ? WHERE page_id = ?`, old, p.ID); err != nil {
			t.Fatal(err)
		}
		if err := set(LinkPatch{GuestComments: &yes}); err != nil {
			t.Errorf("a stored %s out of range blocks other options: %v", col, err)
		}
	}
	if _, err := e.svc.db.Exec(`UPDATE page_links SET opens_at = NULL, expires_at = 1 WHERE page_id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := set(LinkPatch{GuestComments: &yes}); err != nil {
		t.Errorf("an expired link refuses other options: %v", err)
	}
}

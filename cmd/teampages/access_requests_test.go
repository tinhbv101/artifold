package main

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestAccessRequestReachesTheOwnerAndTheAnswerReachesTheAsker(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	bob, _ := e.user(t, "bob@example.com")
	p := e.page(t, owner, "Kế hoạch", pages.File{Path: "index.html", Data: []byte("x")})
	kinds := func(u auth.User) string {
		t.Helper()
		items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, u.ID, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, n := range items {
			out += n.Kind + " " + n.ActorName + " " + n.PageTitle + ";"
		}
		return out
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []auth.User{owner, bob} {
		ok(e.a.notify.SetWatch(ctx, u.ID, p.ID, notify.WatchMute))
	}
	ok(e.a.pages.AskAccess(ctx, bob, p.ID, "bí mật của Bob"))
	if got := kinds(owner); got != "" {
		t.Fatalf("the request itself told the owner: %s", got)
	}
	sweepAccessRequests(ctx, e.a)
	sweepAccessRequests(ctx, e.a)
	if got, want := kinds(owner), fmt.Sprintf("access_request %s Kế hoạch;", cmp.Or(bob.Name, bob.Email)); got != want {
		t.Fatalf("owner's feed = %q, want %q", got, want)
	}
	rs, err := e.a.pages.AccessRequests(ctx, owner, "")
	ok(err)
	ok(e.a.pages.DecideAccess(ctx, owner, rs[0].ID, pages.RoleView))
	if got := kinds(bob); len(got) < 5 || got[:5] != "share" {
		t.Errorf("bob's feed = %q", got)
	}

	ok(e.a.pages.AskAccess(ctx, bob, "00000000-0000-4000-8000-000000000000", ""))
	d, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	ok(err)
	defer d.Close()
	_, err = d.Exec(`UPDATE access_requests SET created_at = 1, asked_at = 1 WHERE state = 'open'`)
	ok(err)
	maintain(ctx, e.a, time.Now(), time.Hour)
	var left int
	ok(d.QueryRow(`SELECT count(*) FROM access_requests WHERE state = 'open'`).Scan(&left))
	if left != 0 {
		t.Errorf("%d old requests left", left)
	}
}

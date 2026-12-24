package main

import (
	"context"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestReadRequestReachesAReaderWhoMutedThePage(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	bob, _ := e.user(t, "bob@example.com")
	p := e.page(t, owner, "Nội quy", pages.File{Path: "index.html", Data: []byte("x")})
	if err := e.a.pages.SetShare(ctx, owner, p.ID, bob.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.a.notify.SetWatch(ctx, bob.ID, p.ID, notify.WatchMute); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.pages.AskRead(ctx, owner, p.ID, pages.ReadAsk{Everyone: true}); err != nil {
		t.Fatal(err)
	}
	sweepReads(ctx, e.a)
	items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, bob.ID, 0, 10)
	if err != nil || len(items) == 0 || items[0].Kind != notify.KindReadRequest || items[0].ActorID != owner.ID {
		t.Fatalf("feed = %+v %v", items, err)
	}
	if items, _, err = e.a.notify.Feed(ctx, e.a.pages, e.a.store, owner.ID, 0, 10); err != nil || len(items) != 0 {
		t.Errorf("the asker was told: %+v %v", items, err)
	}
}

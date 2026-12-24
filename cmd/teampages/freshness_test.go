package main

import (
	"context"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestReviewDayReachesThePersonInCharge(t *testing.T) {
	if time.Now().Hour() < 8 {
		t.Skip("review days are told from 08:00")
	}
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	p := e.page(t, owner, "Quy trình", pages.File{Path: "index.html", Data: []byte("x")})
	if err := e.a.pages.SetFreshness(ctx, owner, p.ID, pages.FreshnessPlan{Person: owner.Email, Day: time.Now().Format(time.DateOnly)}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		sweepReads(ctx, e.a)
	}
	items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, owner.ID, 0, 10)
	if err != nil || len(items) != 1 || items[0].Kind != notify.KindReviewDay {
		t.Fatalf("feed = %+v %v", items, err)
	}
}

package main

import (
	"context"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestReviewNotifiesThroughApp(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	for _, e := range []string{"owner@example.com", "rev@example.com"} {
		if err := a.store.AddAllowed(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	owner, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := a.store.UpsertUser(ctx, "rev@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, owner, "P", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, rev.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.RequestReview(ctx, owner, p.ID, []string{rev.Email}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.DecideReview(ctx, rev, p.ID, pages.DecisionApproved, ""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id   int64
		kind string
	}{{rev.ID, "review_request"}, {owner.ID, "review_decision"}} {
		notes, err := a.notify.List(ctx, c.id, 0, 10)
		if err != nil || len(notes) == 0 || notes[0].Kind != c.kind || notes[0].Ref != "r1" {
			t.Fatalf("notes for %d = %+v, %v", c.id, notes, err)
		}
	}
}

func TestMaintainPurgesOldViews(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "P", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	a.views.Signed(p.ID, u.ID)
	if err := a.views.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now().Add(179*24*time.Hour), cfg.TrashRetention)
	if s, err := a.views.PageStats(ctx, p.ID); err != nil || s.Members != 1 {
		t.Fatalf("stats after 179 days = %+v, %v", s, err)
	}
	maintain(ctx, a, time.Now().Add(182*24*time.Hour), cfg.TrashRetention)
	if s, err := a.views.PageStats(ctx, p.ID); err != nil || s.Members != 0 {
		t.Fatalf("stats after 182 days = %+v, %v", s, err)
	}
}

package auth

import (
	"context"
	"testing"
)

func TestTourStateIsPerUser(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	a, err := s.UpsertUser(ctx, "a@example.test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.UpsertUser(ctx, "b@example.test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := func(uid int64, tour string) bool {
		t.Helper()
		ok, err := s.TourSeen(ctx, uid, tour)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for range 2 {
		if err := s.FinishTour(ctx, a.ID, "list"); err != nil {
			t.Fatal(err)
		}
	}
	if !seen(a.ID, "list") || seen(a.ID, "board") || seen(b.ID, "list") {
		t.Fatal("finishing a tour leaked to another tour or user")
	}
	if err := s.FinishTour(ctx, b.ID, "list"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetTours(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if seen(a.ID, "list") || !seen(b.ID, "list") {
		t.Fatal("reset is not per user")
	}
}

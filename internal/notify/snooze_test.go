package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"teampages/internal/auth"
)

func TestSnoozeUntilPresets(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	monday := time.Date(2026, 12, 21, 14, 30, 0, 0, loc)
	early := time.Date(2026, 12, 23, 2, 0, 0, 0, loc)
	sunday := time.Date(2026, 12, 27, 22, 0, 0, 0, loc)
	cases := []struct {
		preset string
		now    time.Time
		want   time.Time
	}{
		{SnoozeHour, monday, monday.Add(time.Hour)},
		{SnoozeTomorrow, monday, time.Date(2026, 12, 22, 8, 0, 0, 0, loc)},
		{SnoozeTomorrow, early, time.Date(2026, 12, 24, 8, 0, 0, 0, loc)},
		{SnoozeNextWeek, monday, time.Date(2026, 12, 28, 8, 0, 0, 0, loc)},
		{SnoozeNextWeek, early, time.Date(2026, 12, 28, 8, 0, 0, 0, loc)},
		{SnoozeNextWeek, sunday, time.Date(2026, 12, 28, 8, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		got, err := SnoozeUntil(c.preset, c.now)
		if err != nil || !got.Equal(c.want) {
			t.Errorf("SnoozeUntil(%q, %v) = %v, %v; want %v", c.preset, c.now, got, err, c.want)
		}
	}
	if _, err := SnoozeUntil("later", monday); !errors.Is(err, ErrBadSnooze) {
		t.Errorf("unknown preset err = %v", err)
	}
}

func TestSnoozeHidesAndWakesOnce(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	in, err := s.Insert(ctx, []Note{
		{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p1", Ref: "c1"},
		{UserID: 1, ActorID: 3, Kind: "mention", PageID: "p1", Ref: "c2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(ctx, 1, []int64{in[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.Snooze(ctx, 2, in[0].ID, now.Add(time.Hour)); !errors.Is(err, ErrNoNote) {
		t.Fatalf("snoozing another user's note: %v", err)
	}
	if err := s.Snooze(ctx, 1, in[0].ID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx, 1, 0, 10)
	if err != nil || len(list) != 1 || list[0].ID != in[1].ID {
		t.Fatalf("list while snoozed = %+v, %v", list, err)
	}
	if n, _ := s.Unread(ctx, 1); n != 1 {
		t.Fatalf("unread while snoozed = %d", n)
	}
	if err := s.MarkRead(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	snoozed, err := s.ListSnoozed(ctx, 1)
	if err != nil || len(snoozed) != 1 || snoozed[0].ID != in[0].ID || !snoozed[0].SnoozedUntil.Equal(now.Add(time.Hour)) {
		t.Fatalf("snoozed = %+v, %v", snoozed, err)
	}

	woke, err := s.Wake(ctx)
	if err != nil || len(woke) != 0 {
		t.Fatalf("wake before time = %+v, %v", woke, err)
	}
	newer := make([]Note, 50)
	for i := range newer {
		newer[i] = Note{UserID: 1, ActorID: 3, Kind: "share", PageID: "p1"}
	}
	if _, err := s.Insert(ctx, newer); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	woke, err = s.Wake(ctx)
	if err != nil || len(woke) != 1 || woke[0].ID != in[0].ID || woke[0].UserID != 1 || woke[0].Kind != "comment" || woke[0].Ref != "c1" || woke[0].Read {
		t.Fatalf("wake = %+v, %v", woke, err)
	}
	again, err := s.Wake(ctx)
	if err != nil || len(again) != 0 {
		t.Fatalf("second wake = %+v, %v", again, err)
	}
	list, _ = s.List(ctx, 1, 0, 50)
	if len(list) != 50 || list[0].ID != woke[0].ID || list[0].Ref != "c1" || list[0].Read || !list[0].CreatedAt.Equal(*now) {
		t.Fatalf("woken note is not on top: %+v", list[0])
	}
	pv, users := titledViewer{"p1": {ID: "p1", Title: "t"}}, namer{}
	first, _, err := s.Feed(ctx, pv, users, 1, 0, 10)
	if err != nil || len(first) != 10 {
		t.Fatalf("first page = %d %v", len(first), err)
	}
	seen := map[int64]bool{}
	for page := first; len(page) > 0; {
		for _, n := range page {
			if seen[n.ID] {
				t.Fatalf("note %d is on two pages", n.ID)
			}
			seen[n.ID] = true
		}
		if page, _, err = s.Feed(ctx, pv, users, 1, page[len(page)-1].ID, 10); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 52 {
		t.Fatalf("paging past a woken note showed %d of 52", len(seen))
	}
	if n, _ := s.Unread(ctx, 1); n != 1 {
		t.Fatalf("unread after wake = %d", n)
	}
}

func TestSnoozeOff(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	in, err := s.Insert(ctx, []Note{{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Snooze(ctx, 1, in[0].ID, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Snooze(ctx, 1, in[0].ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, 1, 0, 10); len(list) != 1 {
		t.Fatalf("unsnoozed note hidden: %+v", list)
	}
	if woke, _ := s.Wake(ctx); len(woke) != 0 {
		t.Fatalf("unsnoozed note woke: %+v", woke)
	}
}

type namer struct{}

func (namer) UserByID(_ context.Context, id int64) (auth.User, error) {
	return auth.User{ID: id, Name: "N"}, nil
}

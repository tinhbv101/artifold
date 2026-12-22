package notify

import (
	"context"
	"errors"
	"testing"
	"time"

	"teampages/internal/live"
)

func setWatch(t *testing.T, st *Store, uid int64, mode string) {
	t.Helper()
	if err := st.SetWatch(context.Background(), uid, "p1", mode); err != nil {
		t.Fatal(err)
	}
}

func TestWatchModeRoundTrip(t *testing.T) {
	_, st, _ := newTestService(t)
	ctx := context.Background()
	if m, err := st.Watch(ctx, 1, "p1"); err != nil || m != WatchDefault {
		t.Fatalf("default = %q, %v", m, err)
	}
	setWatch(t, st, 1, WatchOn)
	if m, _ := st.Watch(ctx, 1, "p1"); m != WatchOn {
		t.Fatalf("after watch = %q", m)
	}
	setWatch(t, st, 1, WatchMute)
	if m, _ := st.Watch(ctx, 1, "p1"); m != WatchMute {
		t.Fatalf("after mute = %q", m)
	}
	setWatch(t, st, 1, WatchDefault)
	if m, _ := st.Watch(ctx, 1, "p1"); m != WatchDefault {
		t.Fatalf("after reset = %q", m)
	}
	if err := st.SetWatch(ctx, 1, "p1", "loud"); !errors.Is(err, ErrBadWatch) {
		t.Fatalf("bad mode err = %v", err)
	}
}

func TestMuteKeepsOnlyMentions(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uC, uO)
	ctx := context.Background()
	setWatch(t, st, uO.ID, WatchMute)
	setWatch(t, st, uB.ID, WatchMute)
	s.PageComment(ctx, "p1", uA, 1, "chỉ bình luận")
	eq(t, kinds(t, st))
	s.PageComment(ctx, "p1", uA, 2, "@o xem giúp")
	eq(t, kinds(t, st), "4:mention:c2:1")
	s.Share(ctx, "p1", uA, "b@example.com")
	eq(t, kinds(t, st), "4:mention:c2:1")
	if n, err := s.Automation(ctx, "p1", uA.ID, []int64{uB.ID, uC.ID}, "tin"); err != nil || n != 1 {
		t.Fatalf("automation to a muted user: n = %d, %v", n, err)
	}
	if err := s.Retention(ctx, uO.ID, "p1", time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	eq(t, kinds(t, st), "3:automation:atin:1", "4:mention:c2:1", "4:retention:2027-01-05:4")
}

func TestWatchAddsCommentsAndVersions(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uB, uC, uO)
	ctx := context.Background()
	setWatch(t, st, uC.ID, WatchOn)
	setWatch(t, st, uA.ID, WatchOn)
	s.PageComment(ctx, "p1", uA, 1, "hi @b")
	eq(t, kinds(t, st), "2:mention:c1:1", "3:comment:c1:1", "4:comment:c1:1")

	root := comment("t1", 1, uB.ID, "", "thread")
	s.ReadLive(func(context.Context, string) (int64, []live.Record, error) { return 1, []live.Record{root}, nil })
	s.LiveComments(ctx, "p1", live.Author{ID: uB.ID}, []live.Record{root})
	eq(t, kinds(t, st), "1:comment:tt1:2", "2:mention:c1:1", "3:comment:c1:1", "3:comment:tt1:2", "4:comment:c1:1", "4:comment:tt1:2")

	*onNew = nil
	s.Version(ctx, "p1", uA.ID, 3)
	eq(t, kinds(t, st), "1:comment:tt1:2", "2:mention:c1:1", "3:comment:c1:1", "3:comment:tt1:2", "3:version:v3:1", "4:comment:c1:1", "4:comment:tt1:2")
	if len(*onNew) != 1 {
		t.Fatalf("version OnNew = %+v", *onNew)
	}
}

func TestWatchFanOutRespectsAccess(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	ctx := context.Background()
	setWatch(t, st, uC.ID, WatchOn)
	s.PageComment(ctx, "p1", uA, 1, "x")
	s.Version(ctx, "p1", uA.ID, 2)
	s.GuestComment(ctx, "p1", "g1")
	eq(t, kinds(t, st), "4:comment:c1:1", "4:comment:g1:0")
}

func TestWatchGuestComment(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	ctx := context.Background()
	setWatch(t, st, uA.ID, WatchOn)
	s.GuestComment(ctx, "p1", "g1")
	s.GuestComment(ctx, "p1", "g2")
	eq(t, kinds(t, st), "1:comment:g1:0", "4:comment:g1:0")
}

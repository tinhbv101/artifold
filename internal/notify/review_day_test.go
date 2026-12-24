package notify

import (
	"context"
	"testing"
)

func TestReviewDayReachesThePersonWhoMutedThePage(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	ctx := context.Background()
	if err := st.SetWatch(ctx, uA.ID, "p1", WatchMute); err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewDay(ctx, "p1", uA.ID); err != nil {
		t.Fatal(err)
	}
	notes, err := st.List(ctx, uA.ID, 0, 10)
	if err != nil || len(notes) != 1 || notes[0].Kind != KindReviewDay || notes[0].ActorID != 0 {
		t.Fatalf("notes = %+v %v", notes, err)
	}
	if got := ApprovalText(KindReviewDay, ""); got != "Đến ngày xem lại trang bạn phụ trách" {
		t.Errorf("text = %q", got)
	}
	if got := NotePath(notes[0]); got != "/a/p1#freshness" {
		t.Errorf("path = %q", got)
	}
}

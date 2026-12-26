package notify

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRetentionWarningGoesToOwner(t *testing.T) {
	s, st, onNew := newTestService(t, uO)
	ctx := context.Background()
	if err := s.Retention(ctx, uO.ID, "p1", time.Date(2027, 1, 5, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	got := kinds(t, st)
	if len(got) != 1 || got[0] != "4:retention:2027-01-05:4" || len(*onNew) != 1 {
		t.Fatalf("notes = %v", got)
	}
}

func TestTheWarningOfALockedPageSaysThatItStays(t *testing.T) {
	s, st, _ := newTestService(t, uO)
	if err := s.Retention(context.Background(), uO.ID, "p1", time.Time{}); err != nil {
		t.Fatal(err)
	}
	got := kinds(t, st)
	if len(got) != 1 || !strings.HasPrefix(got[0], "4:retention_locked:") {
		t.Fatalf("notes = %v", got)
	}
	if text := ApprovalText(KindRetentionLocked, ""); !strings.Contains(text, "đã chốt") {
		t.Errorf("text = %q", text)
	}
	if to := NotePath(Note{Kind: KindRetentionLocked, PageID: "p1"}); to != "/a/p1" {
		t.Errorf("path = %q", to)
	}
}

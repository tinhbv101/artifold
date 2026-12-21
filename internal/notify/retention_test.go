package notify

import (
	"context"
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

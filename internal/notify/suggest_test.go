package notify

import (
	"context"
	"testing"
	"time"

	"teampages/internal/live"
)

func TestSuggestedBatchedPerAuthorPerTenMinutes(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	an, bi := live.Author{ID: uA.ID, Name: "An"}, live.Author{ID: uB.ID, Name: "Bình"}
	s.Suggested(ctx, "p1", an)
	s.Suggested(ctx, "p1", an)
	s.Suggested(ctx, "p1", bi)
	eq(t, kinds(t, st), "4:suggest:s:1", "4:suggest:s:2")
	later := st.now().Add(11 * time.Minute)
	st.now = func() time.Time { return later }
	s.Suggested(ctx, "p1", an)
	if got := len(kinds(t, st)); got != 3 {
		t.Errorf("after 11 minutes: %d notes, want 3", got)
	}
	s.Suggested(ctx, "p1", live.Author{ID: uO.ID})
	if got := len(kinds(t, st)); got != 3 {
		t.Errorf("owner notified of own suggestion")
	}
}

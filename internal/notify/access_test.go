package notify

import (
	"context"
	"testing"
)

func TestAccessRequestReachesAnOwnerWhoMutedThePage(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uO)
	ctx := context.Background()
	if err := st.SetWatch(ctx, uO.ID, "p1", WatchMute); err != nil {
		t.Fatal(err)
	}
	if err := s.AccessRequest(ctx, "p1", uO.ID, uA.ID, 12); err != nil {
		t.Fatal(err)
	}
	notes, err := st.List(ctx, uO.ID, 0, 10)
	if err != nil || len(notes) != 1 || len(*onNew) != 1 {
		t.Fatalf("notes = %+v %v", notes, err)
	}
	if n := notes[0]; n.Kind != KindAccessRequest || n.ActorID != uA.ID || n.PageID != "p1" || n.Ref != "x12" {
		t.Errorf("note = %+v", n)
	}
	if others, err := st.List(ctx, uA.ID, 0, 10); err != nil || len(others) != 0 {
		t.Errorf("the asker was told: %+v %v", others, err)
	}
	if got := ApprovalText(KindAccessRequest, "x12"); got != "{0} xin quyền xem trang của bạn" {
		t.Errorf("text = %q", got)
	}
	if got := ApprovalPath("x12") + " " + ApprovalPath("q7:approved"); got != "/activity#access-12 /approvals/7" {
		t.Errorf("paths = %q", got)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.AccessRequest(gone, "p1", uO.ID, uA.ID, 13); err == nil {
		t.Error("a note that was not stored is not reported")
	}
}

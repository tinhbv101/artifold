package notify

import (
	"context"
	"testing"
)

func TestReadNotesReachPeopleWhoMutedThePageInOneBatch(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uO)
	ctx := context.Background()
	if err := st.SetWatch(ctx, uA.ID, "p1", WatchMute); err != nil {
		t.Fatal(err)
	}
	batches := 0
	s.OnNew(func(n []Note) { batches++; *onNew = append(*onNew, n) })
	if err := s.Read(ctx, KindReadRequest, "p1", uO.ID, []int64{uA.ID, uO.ID}); err != nil {
		t.Fatal(err)
	}
	if batches != 1 || len((*onNew)[0]) != 2 {
		t.Fatalf("%d batches, %d notes", batches, len(*onNew))
	}
	if err := s.Read(ctx, KindReadReminder, "p1", 0, []int64{uA.ID}); err != nil {
		t.Fatal(err)
	}
	notes, err := st.List(ctx, uA.ID, 0, 10)
	if err != nil || len(notes) != 2 || notes[1].Kind != KindReadRequest || notes[1].ActorID != uO.ID || notes[0].Kind != KindReadReminder {
		t.Fatalf("notes = %+v %v", notes, err)
	}
	for kind, want := range map[string]string{KindReadRequest: "{0} nhờ bạn xác nhận đã đọc", KindReadReminder: "Nhắc bạn xác nhận đã đọc"} {
		if got := ApprovalText(kind, ""); got != want {
			t.Errorf("%s = %q", kind, got)
		}
		if got := NotePath(Note{Kind: kind, PageID: "p1"}); got != "/a/p1#reads" {
			t.Errorf("%s goes to %q", kind, got)
		}
	}
	if got := NotePath(Note{Kind: KindApproval, PageID: "p1", Ref: "q7"}); got != "/approvals/7" {
		t.Errorf("an approval goes to %q", got)
	}
}

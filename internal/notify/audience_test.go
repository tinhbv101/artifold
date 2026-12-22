package notify

import (
	"context"
	"testing"
)

func TestSubpageOpenedTellsTheOwnerOnce(t *testing.T) {
	st, _, _ := newTestStore(t)
	ctx := context.Background()
	s := New(st, nil, nil)
	var pushed int
	s.OnNew(func(n []Note) { pushed += len(n) })
	if err := st.SetWatch(ctx, 1, "p1", WatchMute); err != nil {
		t.Fatal(err)
	}
	s.SubpageOpened(ctx, "p1", 1, 1)
	s.SubpageOpened(ctx, "p1", 1, 2)
	s.SubpageOpened(ctx, "p1", 1, 2)
	list, err := st.List(ctx, 1, 0, 10)
	if err != nil || len(list) != 1 || list[0].Kind != KindAudience || list[0].ActorID != 2 || pushed != 1 {
		t.Fatalf("notes = %+v %v, pushed %d", list, err, pushed)
	}
	if err := st.MarkRead(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	s.SubpageOpened(ctx, "p1", 1, 2)
	if list, _ := st.List(ctx, 1, 0, 10); len(list) != 2 {
		t.Fatalf("after reading = %+v", list)
	}
}

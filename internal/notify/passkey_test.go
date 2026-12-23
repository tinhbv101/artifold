package notify

import (
	"context"
	"strings"
	"testing"
)

func TestPasskeyAddedTellsOnlyItsOwnerWithoutAPage(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uO)
	ctx := context.Background()
	s.PasskeyAdded(ctx, uA.ID, "Laptop")
	if len(*onNew) != 1 || len((*onNew)[0]) != 1 || (*onNew)[0][0].UserID != uA.ID || (*onNew)[0][0].Kind != KindPasskey {
		t.Fatalf("OnNew = %+v", *onNew)
	}
	if others, err := st.List(ctx, uO.ID, 0, 10); err != nil || len(others) != 0 {
		t.Fatalf("others were told: %+v %v", others, err)
	}
	items, unread, err := st.Feed(ctx, noAccess{}, fakeNamer{}, uA.ID, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 || items[0].PageID != "" || items[0].PageTitle != "" || items[0].Ref != "Laptop" {
		t.Fatalf("feed = %+v %d %v", items, unread, err)
	}
	s.PasskeyRemoved(ctx, uA.ID, "Laptop")
	if items, unread, err = st.Feed(ctx, noAccess{}, fakeNamer{}, uA.ID, 0, 10); err != nil || unread != 2 || items[0].Kind != KindPasskeyRemoved || items[0].Ref != "Laptop" {
		t.Fatalf("feed after removal = %+v %d %v", items, unread, err)
	}
	if err := st.MarkRead(ctx, uA.ID, []int64{items[0].ID, items[1].ID}); err != nil {
		t.Fatal(err)
	}
	if _, unread, err = st.Feed(ctx, noAccess{}, fakeNamer{}, uA.ID, 0, 10); err != nil || unread != 0 {
		t.Errorf("unread = %d %v", unread, err)
	}
}

func TestPasskeyCloneTellsTheOwnerWhatToDo(t *testing.T) {
	s, st, onNew := newTestService(t, uA)
	ctx := context.Background()
	s.PasskeyCloned(ctx, uA.ID, "Laptop")
	items, _, err := st.Feed(ctx, noAccess{}, fakeNamer{}, uA.ID, 0, 10)
	if err != nil || len(items) != 1 || items[0].Kind != KindPasskeyClone || len(*onNew) != 1 {
		t.Fatalf("feed = %+v %v", items, err)
	}
	if text := PasskeyText(KindPasskeyClone); !strings.Contains(text, "Hãy gỡ passkey này") {
		t.Errorf("text = %q", text)
	}
}

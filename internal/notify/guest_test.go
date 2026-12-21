package notify

import (
	"context"
	"database/sql"
	"testing"

	"teampages/internal/auth"
)

type noUsers struct{}

func (noUsers) UserByID(context.Context, int64) (auth.User, error) { return auth.User{}, sql.ErrNoRows }

func TestGuestCommentNotifiesOwnerOnly(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.GuestComment(ctx, "p1", "g5")
	eq(t, kinds(t, st), "4:comment:g5:0")

	items, unread, err := st.Feed(ctx, fakeViewers{uO}, noUsers{}, uO.ID, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 || items[0].ActorName != GuestName {
		t.Errorf("feed = %+v, %d, %v", items, unread, err)
	}
}

func TestGuestCommentsGroupedPerPage(t *testing.T) {
	s, st, got := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.GuestComment(ctx, "p1", "g5")
	s.GuestComment(ctx, "p1", "g6")
	eq(t, kinds(t, st), "4:comment:g5:0")
	if len(*got) != 1 {
		t.Errorf("pushed %d batches, want 1", len(*got))
	}
	if err := st.MarkPageRead(ctx, uO.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	s.GuestComment(ctx, "p1", "g8")
	if n, _ := st.Unread(ctx, uO.ID); n != 1 || len(*got) != 2 {
		t.Errorf("after reading, a new guest comment gives unread %d, batches %d; want 1, 2", n, len(*got))
	}
}

type mapUsers map[int64]auth.User

func (m mapUsers) UserByID(_ context.Context, id int64) (auth.User, error) {
	if u, ok := m[id]; ok {
		return u, nil
	}
	return auth.User{}, sql.ErrNoRows
}

func TestFeedHidesActorEmailFromGuests(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.PageComment(ctx, "p1", uA, 1, "xin chào")
	guestO := uO
	guestO.External = true
	items, _, err := st.Feed(ctx, fakeViewers{uO}, mapUsers{uA.ID: uA, uO.ID: guestO}, uO.ID, 0, 10)
	if err != nil || len(items) != 1 || items[0].ActorName != "Thành viên" {
		t.Fatalf("guest feed = %+v %v", items, err)
	}
	items, _, _ = st.Feed(ctx, fakeViewers{uO}, mapUsers{uA.ID: uA, uO.ID: uO}, uO.ID, 0, 10)
	if len(items) != 1 || items[0].ActorName != uA.Email {
		t.Fatalf("member feed = %+v", items)
	}
}

package notify

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
)

func newTestStore(t *testing.T) (*Store, *sql.DB, *time.Time) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.com', 0), (2, 'b@example.com', 0), (3, 'c@example.com', 0)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 0, 0)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(1_700_000_000, 0)
	return NewStore(d, func() time.Time { return now }), d, &now
}

func TestStoreListReadPurge(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	in := []Note{
		{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p1"},
		{UserID: 1, ActorID: 3, Kind: "mention", PageID: "p1", Ref: "c1"},
		{UserID: 2, ActorID: 3, Kind: "share", PageID: "p1"},
		{UserID: 1, ActorID: 3, Kind: "reply", PageID: "p1", Ref: "c2"},
	}
	out, err := s.Insert(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 || out[0].ID == 0 || out[3].ID <= out[1].ID || !out[0].CreatedAt.Equal(*now) {
		t.Fatalf("Insert = %+v", out)
	}
	list, err := s.List(ctx, 1, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != out[3].ID || list[2].ID != out[0].ID || list[0].Kind != "reply" || list[0].Ref != "c2" || list[0].Read {
		t.Fatalf("List = %+v", list)
	}
	if page, _ := s.List(ctx, 1, out[3].ID, 1); len(page) != 1 || page[0].ID != out[1].ID {
		t.Fatalf("List before = %+v", page)
	}
	unread := func(uid int64, want int) {
		t.Helper()
		if n, err := s.Unread(ctx, uid); err != nil || n != want {
			t.Fatalf("Unread(%d) = %d, %v; want %d", uid, n, err, want)
		}
	}
	unread(1, 3)
	if err := s.MarkRead(ctx, 1, []int64{out[0].ID, out[2].ID}); err != nil { // out[2] belongs to user 2
		t.Fatal(err)
	}
	unread(1, 2)
	unread(2, 1)
	if err := s.MarkRead(ctx, 1, nil); err != nil {
		t.Fatal(err)
	}
	unread(1, 0)
	unread(2, 1)
	if list, _ := s.List(ctx, 1, 0, 10); !list[0].Read {
		t.Fatalf("not marked read: %+v", list[0])
	}

	*now = now.Add(91 * 24 * time.Hour)
	if err := s.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(ctx, 1, 0, 10); len(list) != 0 {
		t.Fatalf("after age purge: %d rows", len(list))
	}

	many := make([]Note, 502)
	for i := range many {
		many[i] = Note{UserID: 2, ActorID: 3, Kind: "comment", PageID: "p1"}
	}
	ins, err := s.Insert(ctx, many)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	list, err = s.List(ctx, 2, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 500 || list[0].ID != ins[501].ID || list[499].ID != ins[2].ID {
		t.Fatalf("cap purge: len=%d", len(list))
	}
}

func TestStoreMarkPageRead(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p2', 1, 't', 1, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Insert(ctx, []Note{
		{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p1"},
		{UserID: 1, ActorID: 3, Kind: "mention", PageID: "p1", Ref: "c1"},
		{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p2"},
		{UserID: 2, ActorID: 3, Kind: "comment", PageID: "p1"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkPageRead(ctx, 1, "p1"); err != nil {
		t.Fatal(err)
	}
	for uid, want := range map[int64]int{1: 1, 2: 1} {
		if n, err := s.Unread(ctx, uid); err != nil || n != want {
			t.Errorf("Unread(%d) = %d, %v; want %d", uid, n, err, want)
		}
	}
	if list, _ := s.List(ctx, 1, 0, 10); list[0].PageID != "p2" || list[0].Read || !list[1].Read || !list[2].Read {
		t.Fatalf("List = %+v", list)
	}
}

func TestStoreRefusesUnknownKinds(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	for _, k := range []string{"comment", "mention", "reply", "share", KindReviewRequest, KindReviewDecision, KindAssign, KindDue} {
		if _, err := s.Insert(ctx, []Note{{UserID: 1, ActorID: 3, Kind: k, PageID: "p1"}}); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
	if _, err := s.Insert(ctx, []Note{{UserID: 1, ActorID: 3, Kind: "comment", PageID: "p1"}, {UserID: 1, ActorID: 3, Kind: "bogus", PageID: "p1"}}); err == nil {
		t.Fatal("an unknown kind was stored")
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM notifications`).Scan(&n); err != nil || n != 8 {
		t.Fatalf("rows = %d, %v; a refused batch must store nothing", n, err)
	}
}

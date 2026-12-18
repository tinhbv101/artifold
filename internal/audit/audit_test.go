package audit

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
)

func newLog(t *testing.T, now *time.Time) (*Log, func(email string) int64) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	user := func(email string) int64 {
		res, err := d.Exec(`INSERT INTO users(email, name, created_at) VALUES (?, '', 0)`, email)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	return New(d, func() time.Time { return *now }), user
}

func TestRecordListFilters(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	l, user := newLog(t, &now)
	a, b := user("a@example.test"), user("b@example.test")
	l.Record(ctx, a, ActionCreate, "p1", map[string]any{"title": "Một"})
	now = now.Add(24 * time.Hour)
	l.Record(ctx, b, ActionShare, "p1", map[string]any{"email": "a@example.test", "role": "view"})
	l.Record(ctx, a, ActionWhitelistAdd, "", map[string]any{"email": "c@example.test"})

	all, err := l.List(ctx, Filter{})
	if err != nil || len(all) != 3 {
		t.Fatalf("all: %v %v", all, err)
	}
	if all[0].Action != ActionWhitelistAdd || all[0].ActorEmail != "a@example.test" || all[0].Details != `{"email":"c@example.test"}` {
		t.Fatalf("newest first: %+v", all[0])
	}
	for _, tt := range []struct {
		name string
		f    Filter
		want int
	}{
		{"by user", Filter{ActorEmail: "B@example.test"}, 1},
		{"by action", Filter{Action: ActionCreate}, 1},
		{"by page", Filter{PageID: "p1"}, 2},
		{"from", Filter{From: time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)}, 2},
		{"to", Filter{To: time.Date(2026, 3, 11, 0, 0, 0, 0, time.UTC)}, 1},
		{"unknown user", Filter{ActorEmail: "x@example.test"}, 0},
		{"limit", Filter{Limit: 1}, 1},
	} {
		got, err := l.List(ctx, tt.f)
		if err != nil || len(got) != tt.want {
			t.Errorf("%s: got %d %v", tt.name, len(got), err)
		}
	}
}

func TestPurge(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l, user := newLog(t, &now)
	a := user("a@example.test")
	l.Record(ctx, a, ActionRename, "p1", nil)
	now = now.Add(Retention + time.Hour)
	l.Record(ctx, a, ActionRename, "p1", nil)
	n, err := l.Purge(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	left, _ := l.List(ctx, Filter{})
	if len(left) != 1 || left[0].Details != "{}" {
		t.Fatalf("left: %+v", left)
	}
}

package notify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

func TestHandoverTellsWhoSeesTheLoggedHours(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	must(t, err)
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, nil, time.Now)
	store := NewStore(d, time.Now)
	nt := New(store, ps, users)
	user := func(email string) auth.User {
		must(t, users.AddAllowed(ctx, email))
		u, err := users.UpsertUser(ctx, email, "", "")
		must(t, err)
		return u
	}
	from, to, boss := user("from@example.com"), user("to@example.com"), user("boss@example.com")
	for name, c := range map[string]struct {
		actor       auth.User
		to          auth.User
		kind        string
		says, hides string
	}{
		"by the owner":                  {from, to, "tasks", "mọi giờ đã ghi", "từ lúc chuyển"},
		"by an administrator":           {boss, to, "tasks", "từ lúc chuyển", "mọi giờ đã ghi"},
		"an administrator takes it":     {boss, boss, "tasks", "từ lúc chuyển", "mọi giờ đã ghi"},
		"without a task board in there": {boss, to, "doc", "trang", "giờ"},
	} {
		_, err := d.Exec(`DELETE FROM notifications`)
		must(t, err)
		nt.Handover(ctx, pages.HandoverEvent{Actor: c.actor, From: from, To: c.to, Pages: []pages.HandoverPage{{ID: "p", Title: "T", LiveKind: c.kind}, {ID: "q", Title: "Q"}}})
		for _, u := range []auth.User{from, c.to} {
			items, _, err := store.Feed(ctx, ps, users, u.ID, 0, 10)
			must(t, err)
			if len(items) != 1 {
				t.Fatalf("%s: %d notes", name, len(items))
			}
			vi, en := OwnerText("vi", items[0].Note, "x"), OwnerText("en", items[0].Note, "x")
			if !strings.Contains(vi, c.says) || strings.Contains(vi, c.hides) || strings.Contains(en, "giờ") {
				t.Errorf("%s, %s reads %q / %q", name, u.Email, vi, en)
			}
		}
	}
}

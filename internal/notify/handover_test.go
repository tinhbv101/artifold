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

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestHandoverTellsBothPeopleOnce(t *testing.T) {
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
	p, err := ps.Create(ctx, to, "Kế hoạch", []pages.File{{Path: "index.html", Data: []byte("x")}})
	must(t, err)
	one := []pages.HandoverPage{{ID: p.ID, Title: "Kế hoạch"}}
	three := []pages.HandoverPage{{ID: p.ID, Title: "Kế hoạch"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C", Trashed: true}}
	stops := pages.HandoverStops{Links: 1, Sources: 1}
	for name, c := range map[string]struct {
		actor     auth.User
		pages     []pages.HandoverPage
		fromSays  []string
		toSays    []string
		toPage    string
		toAddress string
	}{
		"one page":                 {from, one, []string{"Kế hoạch", "to@example.com", "liên kết công khai", "Notion"}, []string{"from@example.com", "Kế hoạch", "liên kết công khai", "Notion"}, p.ID, "/a/" + p.ID},
		"by an administrator":      {boss, one, []string{"boss@example.com đã chuyển trang “Kế hoạch” của bạn cho to@example.com"}, []string{"boss@example.com đã chuyển trang “Kế hoạch” cho bạn"}, p.ID, "/a/" + p.ID},
		"many by an administrator": {boss, three, []string{"boss@example.com đã chuyển 3 trang của bạn cho to@example.com"}, []string{"boss@example.com"}, "", "/"},
		"many":                     {from, three, []string{"3 trang", "to@example.com"}, []string{"from@example.com", "3 trang"}, "", "/"},
		"taken by self":            {to, three, []string{"to@example.com đã lấy 3 trang của bạn"}, []string{"Bạn đã nhận 3 trang"}, "", "/"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := d.Exec(`DELETE FROM notifications`)
			must(t, err)
			nt.Handover(ctx, pages.HandoverEvent{Actor: c.actor, From: from, To: to, Pages: c.pages, Stops: stops, Hooks: pages.HandoverHooks{Run: 2, End: 3}})
			for _, who := range []struct {
				u    auth.User
				says []string
			}{{from, c.fromSays}, {to, c.toSays}} {
				items, unread, err := store.Feed(ctx, ps, users, who.u.ID, 0, 10)
				must(t, err)
				if len(items) != 1 || unread != 1 {
					t.Fatalf("%s has %d notes, %d unread", who.u.Email, len(items), unread)
				}
				vi, en := OwnerText("vi", items[0].Note, items[0].ActorName), OwnerText("en", items[0].Note, items[0].ActorName)
				for _, want := range append([]string{"Vẫn chạy: 2 tự động hoá hoặc webhook của from@example.com", "Dừng: 3 tự động hoá hoặc webhook của from@example.com"}, who.says...) {
					if !strings.Contains(vi, want) {
						t.Errorf("%s: %q lacks %q", who.u.Email, vi, want)
					}
				}
				if en == vi || strings.Contains(en, "{") || strings.Contains(vi, "{") {
					t.Errorf("texts: %q / %q", vi, en)
				}
				if who.u.ID == to.ID && (items[0].PageID != c.toPage || OwnerPath(items[0].Note) != c.toAddress) {
					t.Errorf("note points to %q %q", items[0].PageID, OwnerPath(items[0].Note))
				}
				if who.u.ID == from.ID && items[0].PageID != "" {
					t.Error("the old owner's note hangs on a page they cannot open")
				}
			}
		})
	}
	if OwnerText("vi", Note{Kind: "share"}, "x") != "" {
		t.Error("another kind has a handover text")
	}
}

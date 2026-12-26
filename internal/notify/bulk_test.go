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

func TestABatchTellsEachPersonOnce(t *testing.T) {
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
	an, binh, chi := user("an@example.com"), user("binh@example.com"), user("chi@example.com")
	var ids []string
	page := func(u auth.User, title string) string {
		p, err := ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		must(t, err)
		return p.ID
	}
	for _, title := range []string{"Một", "Hai", "Ba", "Bốn", "Năm"} {
		id := page(an, title)
		must(t, ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
		ids = append(ids, id)
	}
	hidden, hers, hers2 := page(an, "Bí mật"), page(chi, "Của Chi"), page(chi, "Của Chi nữa")
	feed := func(u auth.User) ([]Item, int) {
		t.Helper()
		items, unread, err := store.Feed(ctx, ps, users, u.ID, 0, 10)
		must(t, err)
		_, counted, err := store.Feed(ctx, ps, users, u.ID, 0, 0)
		must(t, err)
		if counted != unread {
			t.Errorf("the badge says %d, the list %d", counted, unread)
		}
		return items, unread
	}
	clear := func() {
		_, err := d.Exec(`DELETE FROM notifications`)
		must(t, err)
	}

	nt.Batch(ctx, pages.Batch{Actor: an, Shared: map[string][]string{binh.Email: append([]string{hidden}, ids...), "nobody@example.com": ids, an.Email: ids},
		Opened: map[int64][]string{chi.ID: {hers, hers2}}})
	items, unread := feed(binh)
	if len(items) != 1 || unread != 1 || items[0].Kind != KindBulk || items[0].PageID != "" {
		t.Fatalf("notes = %+v, %d unread", items, unread)
	}
	text := BulkText("vi", items[0].Note, "An")
	for _, want := range []string{"An đã chia sẻ 5 trang với bạn", "“Một”", "“Hai”", "“Ba”", "2 trang khác"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}
	if strings.Contains(text+items[0].Ref, "Bí mật") || strings.Contains(items[0].Ref, hidden) {
		t.Error("a page the person cannot open is named")
	}
	if en := BulkText("en", items[0].Note, "An"); en == text || strings.Contains(en, "{") || !strings.Contains(en, "5 pages") {
		t.Errorf("english = %q", en)
	}
	if got, _ := feed(chi); len(got) != 1 || !strings.Contains(BulkText("vi", got[0].Note, "An"), "2 trang của bạn") || BulkPath(got[0].Note) != "/" {
		t.Errorf("the owner of subpages gets %+v", got)
	}
	if got, _ := feed(an); len(got) != 0 {
		t.Errorf("the actor gets %+v", got)
	}

	for _, id := range ids[1:] {
		must(t, ps.RemoveShare(ctx, an, id, binh.Email))
	}
	items, _ = feed(binh)
	if text := BulkText("vi", items[0].Note, "An"); !strings.Contains(text, "“Một”") || strings.Contains(text, "Hai") || strings.Contains(text, "trang khác") {
		t.Errorf("after losing pages: %q", text)
	}
	must(t, ps.RemoveShare(ctx, an, ids[0], binh.Email))
	if items, unread := feed(binh); len(items) != 0 || unread != 0 {
		t.Errorf("a note without any page left = %+v, %d", items, unread)
	}

	clear()
	must(t, ps.SetShare(ctx, an, ids[0], binh.Email, pages.RoleView))
	must(t, ps.SetShare(ctx, an, ids[1], binh.Email, pages.RoleView))
	must(t, store.SetWatch(ctx, binh.ID, ids[1], WatchMute))
	nt.Batch(ctx, pages.Batch{Actor: an, Shared: map[string][]string{binh.Email: ids[:2]}, Opened: map[int64][]string{chi.ID: {hers}}})
	if items, _ := feed(binh); len(items) != 1 || items[0].Kind != "share" || items[0].PageID != ids[0] {
		t.Errorf("one page left after a muted one = %+v", items)
	}
	if items, _ := feed(chi); len(items) != 1 || items[0].Kind != KindAudience || items[0].PageID != hers {
		t.Errorf("one opened subpage = %+v", items)
	}
	nt.Batch(ctx, pages.Batch{Actor: an, Opened: map[int64][]string{chi.ID: {hers}}})
	if items, _ := feed(chi); len(items) != 1 {
		t.Errorf("an unread note about the same subpage is repeated: %+v", items)
	}

	clear()
	for range 2 {
		nt.Batch(ctx, pages.Batch{Actor: an, Opened: map[int64][]string{chi.ID: {hers, hers2}}})
	}
	if items, _ := feed(chi); len(items) != 1 || items[0].Kind != KindBulk {
		t.Errorf("an unread batch note about the same subpages is repeated: %+v", items)
	}
	must(t, store.MarkRead(ctx, chi.ID, nil))
	nt.Batch(ctx, pages.Batch{Actor: an, Opened: map[int64][]string{chi.ID: {hers, hers2}}})
	if items, _ := feed(chi); len(items) != 2 {
		t.Errorf("after reading the first, a new batch gives %+v", items)
	}

	clear()
	for range 5 {
		nt.Batch(ctx, pages.Batch{Actor: an, Shared: map[string][]string{binh.Email: ids[:2], chi.Email: ids}})
	}
	must(t, ps.SetShare(ctx, an, ids[2], binh.Email, pages.RoleView))
	must(t, store.SetWatch(ctx, binh.ID, ids[1], WatchDefault))
	for range 5 {
		nt.Batch(ctx, pages.Batch{Actor: an, Shared: map[string][]string{binh.Email: ids[:3]}})
	}
	counted := &countedViewer{Viewer: ps}
	items, _, err = store.Feed(ctx, counted, users, binh.ID, 0, 10)
	must(t, err)
	if len(items) < 5 || counted.titles != 1 {
		t.Errorf("%d notes, %d title queries, want one", len(items), counted.titles)
	}

	clear()
	nt.Batch(ctx, pages.Batch{Actor: an, Shared: map[string][]string{binh.Email: ids[:1], chi.Email: {}}, Opened: map[int64][]string{binh.ID: {hers}}})
	must(t, users.RemoveAllowed(ctx, binh.Email))
	if items, _ := feed(binh); len(items) != 0 {
		t.Errorf("a removed member still reads %+v", items)
	}
}

type countedViewer struct {
	Viewer
	titles int
}

func (v *countedViewer) VisibleTitles(ctx context.Context, u auth.User, ids []string) (map[string]string, error) {
	v.titles++
	return v.Viewer.VisibleTitles(ctx, u, ids)
}

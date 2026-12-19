package pageviews

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type fixture struct {
	d     *sql.DB
	rec   *Recorder
	clock *clock
	ps    *pages.Service
	alice auth.User
	bob   auth.User
	page  pages.Page
	other pages.Page
	ctx   context.Context
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)}
	store := auth.NewStore(d, "admin@example.com", time.Hour, c.now)
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxFiles: 20}, nil, c.now)
	user := func(email, name string) auth.User {
		if err := store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := store.UpsertUser(ctx, email, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f := fixture{d: d, rec: New(d, c.now), clock: c, ps: ps, alice: user("alice@example.com", "Alice"), bob: user("bob@example.com", "Bob"), ctx: ctx}
	for _, at := range []*pages.Page{&f.page, &f.other} {
		p, err := ps.Create(ctx, f.alice, "Trang", []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}})
		if err != nil {
			t.Fatal(err)
		}
		*at = p
	}
	return f
}

func (f fixture) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := f.d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSignedViewsDedupePerDay(t *testing.T) {
	f := newFixture(t)
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Signed(f.page.ID, f.alice.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.add(time.Hour)
	f.rec.Signed(f.page.ID, f.alice.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count(*) FROM page_views_user`); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
	if n := f.count(t, `SELECT at FROM page_views_user`); int64(n) != f.clock.now().Unix() {
		t.Fatalf("at = %d, want latest view", n)
	}
	f.clock.add(24 * time.Hour)
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Signed(f.page.ID, f.bob.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count(*) FROM page_views_user`); n != 3 {
		t.Fatalf("rows = %d, want 3", n)
	}
}

func TestPublicViewsCountPerDay(t *testing.T) {
	f := newFixture(t)
	for range 3 {
		f.rec.Public(f.page.ID)
	}
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.rec.Public(f.page.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count FROM page_views_public WHERE page_id = ?`, f.page.ID); n != 4 {
		t.Fatalf("count = %d, want 4", n)
	}
}

func TestPublicTableHoldsNoVisitorData(t *testing.T) {
	f := newFixture(t)
	rows, err := f.d.Query(`SELECT name FROM pragma_table_info('page_views_public')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	if strings.Join(cols, ",") != "page_id,day,count" {
		t.Fatalf("columns = %v", cols)
	}
}

func TestOverflowDropsAndCounts(t *testing.T) {
	f := newFixture(t)
	f.rec.max = 2
	drops := 0
	f.rec.OnDrop(func() { drops++ })
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Public(f.page.ID)
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Signed(f.page.ID, f.bob.ID)
	f.rec.Public(f.other.ID)
	f.rec.Public(f.page.ID)
	if drops != 2 {
		t.Fatalf("drops = %d, want 2", drops)
	}
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count(*) FROM page_views_user`); n != 1 {
		t.Fatalf("user rows = %d", n)
	}
	if n := f.count(t, `SELECT count FROM page_views_public WHERE page_id = ?`, f.page.ID); n != 2 {
		t.Fatalf("public count = %d", n)
	}
	f.rec.Signed(f.page.ID, f.bob.ID)
	if drops != 2 {
		t.Fatal("buffer not emptied by flush")
	}
}

func TestPurgeKeeps180Days(t *testing.T) {
	f := newFixture(t)
	start := f.clock.now()
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Public(f.page.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.add(24 * time.Hour)
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Public(f.page.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.rec.Purge(f.ctx, start.Add(180*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT (SELECT count(*) FROM page_views_user) + (SELECT count(*) FROM page_views_public)`); n != 4 {
		t.Fatalf("rows after day 180 purge = %d, want 4", n)
	}
	if err := f.rec.Purge(f.ctx, start.Add(181*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT (SELECT count(*) FROM page_views_user) + (SELECT count(*) FROM page_views_public)`); n != 2 {
		t.Fatalf("rows after day 181 purge = %d, want 2", n)
	}
}

func TestPageStatsAndTop(t *testing.T) {
	f := newFixture(t)
	f.rec.Signed(f.page.ID, f.alice.ID)
	f.rec.Signed(f.page.ID, f.bob.ID)
	f.rec.Public(f.page.ID)
	f.rec.Public(f.other.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.clock.add(24 * time.Hour)
	f.rec.Signed(f.page.ID, f.bob.ID)
	if err := f.rec.Flush(f.ctx); err != nil {
		t.Fatal(err)
	}
	s, err := f.rec.PageStats(f.ctx, f.page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Days) != StatsDays || s.Members != 3 || s.Public != 1 {
		t.Fatalf("stats days %d members %d public %d", len(s.Days), s.Members, s.Public)
	}
	last, prev := s.Days[len(s.Days)-1], s.Days[len(s.Days)-2]
	if last.Members != 1 || prev.Members != 2 || prev.Public != 1 {
		t.Fatalf("days = %+v %+v", prev, last)
	}
	if len(s.Visitors) != 2 || s.Visitors[0].Email != "bob@example.com" || s.Visitors[0].Days != 2 || s.Visitors[1].Days != 1 {
		t.Fatalf("visitors = %+v", s.Visitors)
	}
	top, err := f.rec.Top(f.ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 2 || top[0].ID != f.page.ID || top[0].Members != 3 || top[1].Public != 1 {
		t.Fatalf("top = %+v", top)
	}
	if err := f.ps.Delete(f.ctx, f.alice, f.page.ID); err != nil {
		t.Fatal(err)
	}
	if top, err = f.rec.Top(f.ctx, 10); err != nil || len(top) != 1 {
		t.Fatalf("top after trash = %+v, %v", top, err)
	}
}

func TestRunFlushesOnStop(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { f.rec.Run(ctx, time.Hour); close(done) }()
	f.rec.Public(f.page.ID)
	cancel()
	<-done
	if n := f.count(t, `SELECT count(*) FROM page_views_public`); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

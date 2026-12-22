package pagediff

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

type liveAccess struct{ *pages.Service }

func (liveAccess) UserName(context.Context, int64) (string, error) { return "user", nil }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type env struct {
	ps                      *pages.Service
	ls                      *live.Server
	clock                   *clock
	owner, viewer, stranger auth.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{time.Unix(1_800_000_000, 0)}
	store := auth.NewStore(d, "admin@example.com", time.Hour, c.now)
	board := live.Board
	board.Validate, board.Colls = nil, nil
	kinds := []live.Kind{board, doc.Kind}
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxFiles: 10}, live.Markers(kinds), c.now)
	ls := live.NewServer(live.NewStore(d, c.now), live.NewHub(), liveAccess{ps}, []byte("k"), kinds, c.now)
	e := &env{ps: ps, ls: ls, clock: c}
	user := func(email string) auth.User {
		must(t, store.AddAllowed(context.Background(), email))
		u, err := store.UpsertUser(context.Background(), email, email, "")
		must(t, err)
		return u
	}
	e.owner, e.viewer, e.stranger = user("owner@example.com"), user("viewer@example.com"), user("stranger@example.com")
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) page(t *testing.T, files ...pages.File) pages.Page {
	t.Helper()
	ctx := context.Background()
	p, err := e.ps.Create(ctx, e.owner, "Trang", files)
	must(t, err)
	must(t, e.ps.SetShare(ctx, e.owner, p.ID, e.viewer.Email, pages.RoleView))
	return p
}

func (e *env) tick() { e.clock.t = e.clock.t.Add(time.Second) }

func TestPlainPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := e.page(t, pages.File{Path: "index.html", Data: []byte("<h1>Xin chào</h1>\n")}, pages.File{Path: "a.css", Data: []byte("a{}")})
	_, err := e.ps.NewVersion(ctx, e.owner, p.ID, 1, []pages.File{{Path: "index.html", Data: []byte("<h1>Tạm biệt</h1>\n")}}, nil)
	must(t, err)

	got, err := Compare(ctx, e.ps, e.ls, e.viewer, p.ID, "1", "current")
	must(t, err)
	if got.Kind != "plain" || got.From != "1" || got.To != "2" || len(got.Files) != 2 ||
		got.Files[0].Path != "a.css" || got.Files[0].Status != "removed" || got.Files[1].Path != "index.html" || len(got.Files[1].Hunks) != 1 {
		t.Fatalf("got %+v", got)
	}
	e.tick()
	if _, err := Compare(ctx, e.ps, e.ls, e.stranger, p.ID, "1", "2"); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}
	for _, bad := range [][2]string{{"x", "2"}, {"1", ""}, {"0", "2"}} {
		e.tick()
		if _, err := Compare(ctx, e.ps, e.ls, e.viewer, p.ID, bad[0], bad[1]); !errors.Is(err, pages.ErrInvalid) {
			t.Fatalf("%v = %v", bad, err)
		}
	}
	e.tick()
	if _, err := Compare(ctx, e.ps, e.ls, e.viewer, p.ID, "1", "9"); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("missing version = %v", err)
	}
	e.tick()
	var rate error
	for range 5 {
		if _, rate = Compare(ctx, e.ps, e.ls, e.viewer, p.ID, "1", "2"); rate != nil {
			break
		}
	}
	if !errors.Is(rate, live.ErrRate) {
		t.Fatalf("burst = %v", rate)
	}
}

func (e *env) update(t *testing.T, pageID, kind string, ops ...live.Op) {
	t.Helper()
	_, err := e.ls.Update(context.Background(), e.owner.ID, pageID, kind, 100, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	must(t, err)
}

func set(coll, id, data string) live.Op {
	return live.Op{Op: "set", Coll: coll, ID: id, Data: []byte(data)}
}

func (e *env) firstSnapshot(t *testing.T, pageID string) string {
	t.Helper()
	snaps, err := e.ls.History(context.Background(), e.owner.ID, pageID)
	must(t, err)
	if len(snaps) == 0 {
		t.Fatal("no snapshot")
	}
	return strconv.FormatInt(snaps[len(snaps)-1].ID, 10)
}

func TestDocPage(t *testing.T) {
	e := newEnv(t)
	p := e.page(t, pages.File{Path: "index.html", Data: []byte(`<script src="_rt/doc@1.js"></script>`)})
	e.update(t, p.ID, "doc", set("blocks", "b1", `{"at":"a0","type":"paragraph","runs":[{"t":"Bản nháp"}]}`))
	e.clock.t = e.clock.t.Add(time.Minute)
	e.update(t, p.ID, "doc", set("blocks", "b1", `{"at":"a0","type":"paragraph","runs":[{"t":"Bản chính"}]}`))
	got, err := Compare(context.Background(), e.ps, e.ls, e.viewer, p.ID, e.firstSnapshot(t, p.ID), "current")
	must(t, err)
	if got.Kind != "doc" || len(got.Blocks) != 1 || got.Blocks[0].Status != "changed" || got.Records != nil || got.Files != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestBoardPage(t *testing.T) {
	e := newEnv(t)
	p := e.page(t, pages.File{Path: "index.html", Data: []byte(`<script src="_rt/whiteboard@1.js"></script>`)})
	e.update(t, p.ID, "board", set("elements", "e1", `{"type":"text","text":"Ý tưởng"}`))
	e.clock.t = e.clock.t.Add(time.Minute)
	e.update(t, p.ID, "board", set("elements", "e2", `{"type":"sticky","text":"Mới"}`))
	got, err := Compare(context.Background(), e.ps, e.ls, e.viewer, p.ID, e.firstSnapshot(t, p.ID), "current")
	must(t, err)
	if got.Kind != "board" || len(got.Records) != 1 || got.Records[0].Status != "added" || got.Records[0].Summary != "Mới" {
		t.Fatalf("got %+v", got)
	}
}

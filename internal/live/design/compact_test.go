package design

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/pages"
)

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type designEnv struct {
	srv   *live.Server
	store *live.Store
	owner auth.User
	page  string
	db    *sql.DB
}

func newDesignEnv(t *testing.T) *designEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10},
		live.Markers([]live.Kind{Kind}), time.Now)
	e := &designEnv{store: live.NewStore(d, time.Now), db: d}
	e.srv = live.NewServer(e.store, live.NewHub(), access{ps, users}, []byte("k"), []live.Kind{Kind}, time.Now)
	if err := users.AddAllowed(ctx, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if e.owner, err = users.UpsertUser(ctx, "a@example.com", "An", ""); err != nil {
		t.Fatal(err)
	}
	p, err := ps.Create(ctx, e.owner, "D", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/design@1.js" defer></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	e.page = p.ID
	if ids, err := ps.LivePageIDs(ctx, "design"); err != nil || len(ids) != 1 || ids[0] != p.ID {
		t.Fatalf("LivePageIDs = %v, %v", ids, err)
	}
	if err := e.srv.SeedIfEmpty(ctx, Kind, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *designEnv) write(t *testing.T, ops ...live.Op) error {
	t.Helper()
	_, err := e.srv.Update(context.Background(), e.owner.ID, e.page, Kind.Name, 50, func(int64, []live.Record) ([]live.Op, error) {
		return ops, nil
	})
	return err
}

func (e *designEnv) load(t *testing.T) (int64, *Design, []live.Record) {
	t.Helper()
	seq, rs, err := e.store.Snapshot(context.Background(), e.page)
	if err != nil {
		t.Fatal(err)
	}
	return seq, Load(rs), rs
}

func set(coll, id, data string) live.Op {
	return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func patch(coll, id, fields string) live.Op {
	var f map[string]json.RawMessage
	_ = json.Unmarshal([]byte(fields), &f)
	return live.Op{Op: "patch", Coll: coll, ID: id, Fields: f}
}

func TestCompactDropsGone(t *testing.T) {
	ctx := context.Background()
	e := newDesignEnv(t)
	_, d, _ := e.load(t)
	first := d.Artboards()[0].ID
	if err := e.write(t,
		set("artboards", "b2", `{"name":"Hai","kind":"web","x":2000,"y":0,"w":10,"h":10}`),
		set("html", "b2", `{"html":"<p>2</p>"}`),
		patch("meta", "design", `{"order":["`+first+`","b2"]}`),
		set("comments", "c1", `{"board":"b2","x":0.5,"y":0.5,"text":"Sửa","by":"Giả","uid":99}`),
		set("comments", "c2", `{"board":"b2","parent":"c1","text":"Ok"}`),
		set("comments", "c3", `{"board":"`+first+`","x":0,"y":0,"text":"Giữ"}`),
		set("artboards", "b3", `{"name":"Ba","kind":"web","x":4000,"y":0,"w":10,"h":10,"gone":1}`),
		// A gone thread on a live artboard goes with its live reply; a gone reply goes alone.
		set("comments", "c4", `{"board":"`+first+`","x":0,"y":0,"text":"Xoá","gone":1}`),
		set("comments", "c5", `{"board":"`+first+`","parent":"c4","text":"Trả lời"}`),
		set("comments", "c6", `{"board":"`+first+`","parent":"c3","text":"Xoá","gone":1}`),
	); err != nil {
		t.Fatal(err)
	}
	_, d, _ = e.load(t)
	th := d.Threads(false)
	if len(th) != 2 || th[0].By != "An" || th[0].UID != e.owner.ID || th[0].At == 0 {
		t.Fatalf("stamped threads = %+v", th)
	}
	// Users soft-delete; a hard delete of a comment is refused.
	if err := e.write(t, live.Op{Op: "delete", Coll: "comments", ID: "c3"}); err == nil {
		t.Fatal("user hard delete of a comment allowed")
	}
	// A thread cannot move to another board, so it never strands its replies.
	if err := e.write(t, patch("comments", "c1", `{"board":"b3"}`)); err == nil {
		t.Fatal("thread moved to another board")
	}
	if err := e.write(t, live.Op{Op: "delete", Coll: "artboards", ID: "b2"}); err == nil {
		t.Fatal("user hard delete of an artboard allowed")
	}
	if err := e.write(t, patch("artboards", "b2", `{"gone":1}`)); err != nil {
		t.Fatal(err)
	}
	seq, _, _ := e.load(t)
	if got, err := Compact(ctx, e.srv, e.page, time.Now().Add(29*24*time.Hour)); err != nil || got != seq {
		t.Fatalf("early compact: %d, %v (want %d)", got, err, seq)
	}
	got, err := Compact(ctx, e.srv, e.page, time.Now().Add(31*24*time.Hour))
	if err != nil || got != seq+1 {
		t.Fatalf("compact: %d, %v", got, err)
	}
	_, d, rs := e.load(t)
	var left []string
	for _, r := range rs {
		left = append(left, r.Coll+"/"+r.ID)
	}
	slices.Sort(left)
	want := []string{"artboards/" + first, "comments/c3", "html/" + first, "meta/design"}
	if !slices.Equal(left, want) {
		t.Fatalf("records = %v, want %v", left, want)
	}
	if d.order[0] != first || len(d.order) != 1 {
		t.Fatalf("order = %v", d.order)
	}
}

// A corrupt html record of a gone artboard must not block Compact forever.
func TestCompactDropsCorruptRecord(t *testing.T) {
	e := newDesignEnv(t)
	if err := e.write(t,
		set("artboards", "b2", `{"name":"Hai","kind":"web","x":2000,"y":0,"w":10,"h":10,"gone":1}`),
		set("html", "b2", `{"html":"<p>2</p>"}`),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE live_records SET data = '{bad' WHERE coll = 'html' AND id = 'b2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := Compact(context.Background(), e.srv, e.page, time.Now().Add(31*24*time.Hour)); err != nil {
		t.Fatalf("compact: %v", err)
	}
	_, _, rs := e.load(t)
	for _, r := range rs {
		if r.ID == "b2" {
			t.Fatalf("left %s/%s", r.Coll, r.ID)
		}
	}
}

func TestReclaimDesign(t *testing.T) {
	var rs []live.Record
	rs = append(rs, recs("meta", "design", `{"v":1,"title":"","order":["a1","g1","g2"]}`)...)
	rs = append(rs, recs("artboards", "a1", `{"name":"A","gone":0}`, "g1", `{"name":"G","gone":1}`, "g2", `{"name":"H","gone":1}`,
		"g3", `{"name":"I","gone":1}`)...)
	rs = append(rs, recs("html", "a1", `{}`, "g1", `{}`, "g2", `{}`, "g3", `{}`)...)
	rs = append(rs, recs("comments", "c1", `{"board":"g1"}`, "c2", `{"board":"a1"}`,
		"t1", `{"board":"a1","gone":1}`, "t2", `{"board":"a1","parent":"t1"}`,
		"t3", `{"board":"a1","gone":1}`, "t4", `{"board":"a1","parent":"t3"}`,
		"t5", `{"board":"a1","parent":"c2","gone":1}`)...)
	for i := range rs {
		rs[i].Updated = time.Now().Unix() // fresh: Reclaim ignores age
	}
	// The batch names g2 through a comment, g3 through meta.order and thread t3 through its reply, so they stay.
	batch := []live.Op{set("comments", "c9", `{"board":"g2","x":0,"y":0,"text":"a"}`),
		patch("meta", "design", `{"order":["g3","a1"]}`), patch("comments", "t4", `{"text":"b"}`)}
	var got []string
	for _, o := range Kind.Reclaim(rs, batch) {
		got = append(got, o.Op+" "+o.Coll+"/"+o.ID)
	}
	want := []string{"delete artboards/g1", "delete comments/c1", "delete comments/t1", "delete comments/t2",
		"delete comments/t5", "delete html/g1", "patch meta/design"}
	if !slices.Equal(got, want) {
		t.Fatalf("reclaim = %v", got)
	}
	if ops := Kind.Reclaim(rs[:2], nil); len(ops) != 0 {
		t.Fatalf("nothing gone: %v", ops)
	}
}

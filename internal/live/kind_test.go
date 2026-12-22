package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"teampages/internal/pages"
)

// fakeKind is a second live kind with tiny limits, to prove the layer is per-kind.
var fakeKind = Kind{Name: "note", Marker: "_rt/note@1.js", SeedFile: "note.json", Label: "Ghi chú",
	Limits: Limits{MaxRecords: 3, MaxBytes: 1 << 20},
	ParseSeed: func(b []byte) ([]Op, error) {
		var ops []Op
		return ops, json.Unmarshal(b, &ops)
	}}

// testKinds feeds page detection in test envs; the server registers only what each test needs.
var testKinds = []Kind{Board, fakeKind}

const noteShell = `<!DOCTYPE html><script src="/_rt/note@1.js"></script>`

func TestRegistryLiveKind(t *testing.T) {
	markers := Markers(testKinds)
	for shell, want := range map[string]string{boardShell: "board", noteShell: "note", "<p>hi</p>": ""} {
		if got := pages.LiveKind([]pages.File{{Path: "index.html", Data: []byte(shell)}}, markers); got != want {
			t.Errorf("LiveKind(%q) = %q, want %q", shell, got, want)
		}
	}
	if l := Labels(testKinds); l["board"] != "Bảng trắng" || l["note"] != "Ghi chú" {
		t.Errorf("labels = %v", l)
	}

	e := newHTTPEnv(t)
	if k, ok := e.srv.Kind("board"); !ok || k.SeedFile != "board.json" || k.MaxRecords != 2000 || k.MaxBytes != 4<<20 {
		t.Errorf("board kind = %+v, %v", k, ok)
	}
	if _, ok := e.srv.Kind("note"); ok {
		t.Error("note known before Register")
	}
	e.srv.Register(fakeKind)
	if k, ok := e.srv.Kind("note"); !ok || k.Label != "Ghi chú" {
		t.Errorf("note kind = %+v, %v", k, ok)
	}
}

func TestPerKindLimits(t *testing.T) {
	s := newEnv(t)
	ops := []Op{set("elements", "a", `{}`), set("elements", "b", `{}`), set("elements", "c", `{}`)}
	if _, err := s.s.Apply(ctx, "p1", Board.Name, me, ops, nil, fakeKind.Limits); err != nil {
		t.Fatal(err)
	}
	_, err := s.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "d", `{}`)}, nil, fakeKind.Limits)
	if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "tối đa 3 ") {
		t.Fatalf("4th record = %v, want limit of 3", err)
	}
	// Board limits on the same store still allow 2,000 records.
	for i := 3; i < MaxRecords; i += MaxOps {
		batch := []Op{}
		for j := i; j < i+MaxOps && j < MaxRecords; j++ {
			batch = append(batch, set("elements", fmt.Sprint("o", j), `{}`))
		}
		if _, err := s.s.Apply(ctx, "p1", Board.Name, me, batch, nil, Board.Limits); err != nil {
			t.Fatalf("board batch at %d: %v", i, err)
		}
	}
	if _, _, n := s.counters(t); n != MaxRecords {
		t.Fatalf("records = %d", n)
	}
}

// A second kind seeds from its own file, takes its own limits over HTTP and is refused by the board tools.
func TestFakeKindSeedLimitAndGuard(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	e.srv.Register(fakeKind)
	var err error
	e.page, err = e.ps.NewVersion(ctx, e.owner, e.page.ID, 1, []pages.File{
		{Path: "index.html", Data: []byte(noteShell)},
		{Path: "note.json", Data: []byte(`[{"op":"set","coll":"rows","id":"r1","data":{}},{"op":"set","coll":"rows","id":"r2","data":{}}]`)},
	}, nil)
	must(t, err)
	if e.page.LiveKind != "note" {
		t.Fatalf("live kind = %q", e.page.LiveKind)
	}

	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	if h.Seq != 1 || h.Snapshot == nil || len(*h.Snapshot) != 2 {
		t.Fatalf("hello = %+v", h)
	}
	tok := e.liveTok(e.page.ID, e.editor.ID)
	if status, body := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"rows","id":"r3","data":{}}]}`); status != 200 {
		t.Fatalf("3rd record = %d %s", status, body)
	}
	if status, body := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"rows","id":"r4","data":{}}]}`); status != 413 {
		t.Fatalf("4th record = %d %s", status, body)
	}

	if _, _, _, _, err := e.srv.Read(ctx, e.viewer.ID, e.page.ID); !errors.Is(err, ErrNotLive) {
		t.Errorf("board Read on a note page = %v", err)
	}
	if _, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, []Op{set("elements", "x", `{}`)}); !errors.Is(err, ErrNotLive) {
		t.Errorf("board Write on a note page = %v", err)
	}
}

// A page of a kind the server does not register is not live.
func TestUnregisteredKindNotLive(t *testing.T) {
	e := newHTTPEnv(t)
	p, err := e.ps.Create(context.Background(), e.owner, "n", []pages.File{{Path: "index.html", Data: []byte(noteShell)}})
	must(t, err)
	if status, _ := e.openStream(t, e.memberTok(p.ID, e.owner.ID), 0); status != 404 {
		t.Errorf("stream = %d", status)
	}
}

// Kind.Check runs after the batch is merged, sees stored and batch records, and its refusal rolls the batch back.
func TestKindCheckSeesMergedBatch(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	k := fakeKind
	k.Name = Board.Name
	k.Limits = Board.Limits
	k.Check = func(read func(string) ([]Record, error), ops []Op) error {
		recs, err := read("tabs")
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, r := range recs {
			var d struct{ Name string }
			if err := json.Unmarshal(r.Data, &d); err != nil {
				return err
			}
			if seen[d.Name] {
				return errors.New("tên trùng")
			}
			seen[d.Name] = true
		}
		return nil
	}
	e.srv.Register(k)
	a := Author{ID: e.owner.ID, Name: "A"}
	write := func(ops ...Op) error {
		_, err := e.srv.write(ctx, e.page.ID, Board.Name, a, ops)
		return err
	}
	must(t, write(set("tabs", "t1", `{"name":"A"}`), set("tabs", "t2", `{"name":"B"}`)))
	must(t, write(set("tabs", "t1", `{"name":"B"}`), set("tabs", "t2", `{"name":"A"}`)))
	var refused *RefusedError
	if err := write(set("tabs", "t3", `{"name":"A"}`)); !errors.As(err, &refused) || refused.Reason != "tên trùng" {
		t.Fatalf("duplicate = %v", err)
	}
	seq, recs, err := e.srv.store.Snapshot(ctx, e.page.ID)
	must(t, err)
	if seq != 2 || len(recs) != 2 {
		t.Fatalf("after refusal: seq %d, %d records", seq, len(recs))
	}
	must(t, write(Op{Op: "delete", Coll: "tabs", ID: "t2"}, set("tabs", "t3", `{"name":"A"}`)))
}

// A kind without ParseSeed opens with an empty snapshot even when its seed file exists.
func TestNilParseSeedNeverSeeds(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	k := fakeKind
	k.ParseSeed = nil
	e.srv.Register(k)
	var err error
	e.page, err = e.ps.NewVersion(ctx, e.owner, e.page.ID, 1, []pages.File{
		{Path: "index.html", Data: []byte(noteShell)},
		{Path: "note.json", Data: []byte(`[{"op":"set","coll":"rows","id":"r1","data":{}}]`)},
	}, nil)
	must(t, err)
	must(t, e.srv.SeedIfEmpty(ctx, k, e.page.ID, 2))
	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	if h.Seq != 0 || h.Snapshot == nil || len(*h.Snapshot) != 0 {
		t.Fatalf("hello = %+v", h)
	}
}

// At the record cap, Reclaim runs once per page seq: a page with nothing to free is not rescanned until it changes.
func TestReclaimMemoBySeq(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	k := fakeKind
	k.Name = Board.Name
	calls, free := 0, false
	k.Reclaim = func(recs []Record, batch []Op) []Op {
		calls++
		if free {
			return []Op{{Op: "delete", Coll: "rows", ID: "a"}}
		}
		return nil
	}
	e.srv.Register(k)
	a := Author{ID: e.owner.ID, Name: "A"}
	write := func(ops ...Op) error {
		_, err := e.srv.write(ctx, e.page.ID, Board.Name, a, ops)
		return err
	}
	must(t, write(set("rows", "a", `{}`), set("rows", "b", `{}`), set("rows", "c", `{}`)))
	for range 3 {
		if err := write(set("rows", "d", `{}`)); !errors.Is(err, ErrLimit) {
			t.Fatalf("over the cap: %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("Reclaim ran %d times at one seq, want 1", calls)
	}
	must(t, write(set("rows", "a", `{"x":1}`))) // a new seq
	free = true
	must(t, write(set("rows", "d", `{}`)))
	if calls != 2 {
		t.Fatalf("Reclaim ran %d times, want 2", calls)
	}
	_, recs, err := e.srv.store.Snapshot(ctx, e.page.ID)
	must(t, err)
	if len(recs) != 3 {
		t.Fatalf("%d records after reclaim, want 3", len(recs))
	}
}

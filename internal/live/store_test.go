package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
)

var ctx = context.Background()

type env struct {
	db    *sql.DB
	s     *Store
	clock time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := d.Exec(`INSERT INTO users (id, email, name, created_at) VALUES (1, 'a@example.com', 'A', 0)`); err != nil {
		t.Fatal(err)
	}
	e := &env{db: d, clock: time.Unix(1_000_000, 0)}
	e.s = NewStore(d, func() time.Time { return e.clock })
	e.page(t, "p1")
	return e
}

func (e *env) page(t *testing.T, id string) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO pages (id, owner_id, title, current_version, created_at, updated_at, live_kind)
		VALUES (?, 1, 't', 1, 0, 0, ?)`, id, Board.Name); err != nil {
		t.Fatal(err)
	}
}

var me = Author{ID: 1, Name: "A"}

func set(coll, id, data string) Op {
	return Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
}
func patch(id string, fields map[string]string) Op {
	f := map[string]json.RawMessage{}
	for k, v := range fields {
		f[k] = json.RawMessage(v)
	}
	return Op{Op: "patch", Coll: "elements", ID: id, Fields: f}
}
func del(id string) Op { return Op{Op: "delete", Coll: "elements", ID: id} }

func (e *env) apply(t *testing.T, ops ...Op) int64 {
	t.Helper()
	res, err := e.s.Apply(ctx, "p1", Board.Name, me, ops, nil, Board.Limits)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return res.Seq
}

func (e *env) obj(t *testing.T, id string) map[string]any {
	t.Helper()
	_, recs, err := e.s.Snapshot(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.ID == id {
			var m map[string]any
			if err := json.Unmarshal(r.Data, &m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	return nil
}

func (e *env) counters(t *testing.T) (seq, bytes, records int64) {
	t.Helper()
	err := e.db.QueryRow(`SELECT seq, bytes, records FROM live_stores WHERE page_id = 'p1'`).Scan(&seq, &bytes, &records)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return
}

func refusedIDs(t *testing.T, err error) []string {
	t.Helper()
	var re *RefusedError
	if !errors.As(err, &re) {
		t.Fatalf("want RefusedError, got %v", err)
	}
	return re.IDs
}

func TestSetThenSnapshot(t *testing.T) {
	e := newEnv(t)
	res, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "a", `{"type":"shape","x":1}`), set("board", "meta", `{"v":1}`)}, nil, Board.Limits)
	if err != nil || res.Seq != 1 || len(res.Applied) != 2 || res.Applied[0].Seq != 1 || res.Skipped == nil {
		t.Fatalf("Apply = %+v %v", res, err)
	}
	got, recs, err := e.s.Snapshot(ctx, "p1")
	if err != nil || got != 1 || len(recs) != 2 {
		t.Fatalf("Snapshot = %d %+v %v", got, recs, err)
	}
	if m := e.obj(t, "a"); m["type"] != "shape" || m["x"] != float64(1) {
		t.Fatalf("a = %v", m)
	}
	var by int64
	e.db.QueryRow(`SELECT updated_by FROM live_records WHERE id = 'a'`).Scan(&by)
	if by != 1 {
		t.Fatalf("updated_by = %d", by)
	}
	_, b, n := e.counters(t)
	if n != 2 || b != int64(len(recs[0].Data)+len(recs[1].Data)) {
		t.Fatalf("counters bytes=%d records=%d", b, n)
	}
	// Stored JSON keeps HTML characters unescaped so sizes match what clients send.
	e.apply(t, set("elements", "h", `{"t":"<b>&"}`))
	var raw string
	e.db.QueryRow(`SELECT data FROM live_records WHERE id = 'h'`).Scan(&raw)
	if raw != `{"t":"<b>&"}` {
		t.Fatalf("stored %s", raw)
	}
	// An empty page has seq 0 and no records.
	if seq, recs, err := e.s.Snapshot(ctx, "nope"); err != nil || seq != 0 || len(recs) != 0 {
		t.Fatalf("empty Snapshot = %d %v %v", seq, recs, err)
	}
}

func TestPatchFieldsMerge(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"type":"shape","x":1,"text":"hi"}`))
	e.apply(t, patch("a", map[string]string{"x": "5"}))
	e.apply(t, patch("a", map[string]string{"text": `"yo"`}))
	m := e.obj(t, "a")
	if m["x"] != float64(5) || m["text"] != "yo" || m["type"] != "shape" {
		t.Fatalf("a = %v", m)
	}
}

func TestPatchNullRemovesField(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"type":"shape","x":1}`))
	e.apply(t, patch("a", map[string]string{"x": "null", "type": "null"}))
	if m := e.obj(t, "a"); m == nil || len(m) != 0 {
		t.Fatalf("a = %v, want empty object", m)
	}
	_, b, _ := e.counters(t)
	if b != 2 {
		t.Fatalf("bytes = %d, want 2", b)
	}
}

func TestPatchAfterDeleteSkipped(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"x":1}`)) // 1
	e.apply(t, del("a"))                        // 2

	// Every op skipped: nothing written, seq not bumped.
	res, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{patch("a", map[string]string{"x": "2"}), del("a"), patch("missing", map[string]string{"x": "1"})}, nil, Board.Limits)
	if err != nil || res.Seq != 2 || len(res.Applied) != 0 || strings.Join(res.Skipped, ",") != "a,a,missing" {
		t.Fatalf("all skipped = %+v %v", res, err)
	}
	if m := e.obj(t, "a"); m != nil {
		t.Fatalf("resurrected: %v", m)
	}

	// Mixed batch: the other ops still apply.
	res, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "b", `{"y":1}`), patch("a", map[string]string{"x": "2"})}, nil, Board.Limits)
	if err != nil || res.Seq != 3 || len(res.Applied) != 1 || res.Applied[0].ID != "b" || strings.Join(res.Skipped, ",") != "a" {
		t.Fatalf("mixed = %+v %v", res, err)
	}
	var seqA int64
	e.db.QueryRow(`SELECT seq FROM live_records WHERE id = 'a'`).Scan(&seqA)
	if seqA != 2 {
		t.Fatalf("skipped record restamped: seq %d", seqA)
	}
	_, b, n := e.counters(t)
	if n != 1 || b != int64(len(`{"y":1}`)) {
		t.Fatalf("counters bytes=%d records=%d", b, n)
	}
}

func TestSameIDInOneBatch(t *testing.T) {
	e := newEnv(t)
	check := func(wantRecords, wantBytes int64) {
		t.Helper()
		if _, b, n := e.counters(t); n != wantRecords || b != wantBytes {
			t.Fatalf("counters bytes=%d records=%d, want %d %d", b, n, wantBytes, wantRecords)
		}
	}
	// set -> patch
	res, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "a", `{"x":1}`), patch("a", map[string]string{"y": "2"})}, nil, Board.Limits)
	if err != nil || len(res.Applied) != 1 || string(res.Applied[0].Data) != `{"x":1,"y":2}` {
		t.Fatalf("set->patch = %+v %v", res, err)
	}
	check(1, int64(len(`{"x":1,"y":2}`)))
	// patch -> delete
	res, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{patch("a", map[string]string{"x": "5"}), del("a")}, nil, Board.Limits)
	if err != nil || len(res.Applied) != 1 || !res.Applied[0].Deleted {
		t.Fatalf("patch->delete = %+v %v", res, err)
	}
	check(0, 0)
	// delete -> set, on a live record
	e.apply(t, set("elements", "b", `{"x":1}`))
	res, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{del("b"), set("elements", "b", `{"z":10}`)}, nil, Board.Limits)
	if err != nil || len(res.Applied) != 1 || res.Applied[0].Deleted || len(res.Skipped) != 0 {
		t.Fatalf("delete->set = %+v %v", res, err)
	}
	check(1, int64(len(`{"z":10}`)))
	if e.obj(t, "b")["z"] != float64(10) {
		t.Fatal("b not replaced")
	}
}

func TestBatchIsAtomic(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"x":1}`))
	bad := errors.New("loại không hợp lệ")
	v := func(coll, id string, data map[string]json.RawMessage) error {
		if id == "bad" {
			return bad
		}
		return nil
	}
	_, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "b", `{"y":1}`), patch("a", map[string]string{"x": "9"}), set("elements", "bad", `{}`)}, v, Board.Limits)
	if ids := refusedIDs(t, err); ids[0] != "bad" || err.Error() != bad.Error() {
		t.Fatalf("err = %v ids=%v", err, ids)
	}
	_, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "b", `{"y":1}`), set("elements", "c", `[1]`)}, nil, Board.Limits)
	refusedIDs(t, err)
	seq, recs, _ := e.s.Snapshot(ctx, "p1")
	if seq != 1 || len(recs) != 1 || e.obj(t, "a")["x"] != float64(1) {
		t.Fatalf("seq=%d recs=%+v", seq, recs)
	}
}

func TestIfSeqConflict(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"x":1}`)) // seq 1
	e.apply(t, set("elements", "b", `{"x":1}`)) // seq 2
	one := int64(1)
	ok := patch("a", map[string]string{"x": "2"})
	ok.IfSeq = &one
	if seq := e.apply(t, ok); seq != 3 {
		t.Fatalf("seq = %d", seq)
	}
	stale := patch("a", map[string]string{"x": "3"})
	stale.IfSeq = &one
	var ce *ConflictError
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{stale}, nil, Board.Limits); !errors.Is(err, ErrConflict) || !errors.As(err, &ce) || ce.ID != stale.ID {
		t.Fatalf("err = %v, want ErrConflict for %s", err, stale.ID)
	}
	if e.obj(t, "a")["x"] != float64(2) {
		t.Fatal("stale write applied")
	}
}

func TestLimits(t *testing.T) {
	e := newEnv(t)
	isLimit := func(err error) {
		t.Helper()
		if !errors.Is(err, ErrLimit) {
			t.Fatalf("err = %v, want ErrLimit", err)
		}
	}
	// Ops per batch.
	ops := make([]Op, MaxOps+1)
	for i := range ops {
		ops[i] = set("elements", fmt.Sprint("o", i), `{}`)
	}
	_, err := e.s.Apply(ctx, "p1", Board.Name, me, ops, nil, Board.Limits)
	isLimit(err)
	e.apply(t, ops[:MaxOps]...)

	// Record size.
	big := `{"s":"` + strings.Repeat("x", MaxRecordBytes) + `"}`
	_, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "big", big)}, nil, Board.Limits)
	isLimit(err)

	// Records per page: fill up to the limit, then one more fails; a delete frees a slot.
	for i := MaxOps; i < MaxRecords; i += MaxOps {
		batch := make([]Op, 0, MaxOps)
		for j := i; j < i+MaxOps && j < MaxRecords; j++ {
			batch = append(batch, set("elements", fmt.Sprint("o", j), `{}`))
		}
		e.apply(t, batch...)
	}
	_, err = e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "extra", `{}`)}, nil, Board.Limits)
	isLimit(err)
	e.apply(t, del("o0"), set("elements", "extra", `{}`))
	if _, _, n := e.counters(t); n != MaxRecords {
		t.Fatalf("records = %d", n)
	}

	// Page bytes, on a fresh page.
	e.page(t, "p2")
	chunk := `{"s":"` + strings.Repeat("x", MaxRecordBytes-20) + `"}`
	var fill []Op
	for i := 0; i*(MaxRecordBytes-12) <= MaxPageBytes; i++ {
		fill = append(fill, set("elements", fmt.Sprint("b", i), chunk))
	}
	_, err = e.s.Apply(ctx, "p2", Board.Name, me, fill, nil, Board.Limits)
	isLimit(err)
	if _, err := e.s.Apply(ctx, "p2", Board.Name, me, fill[:len(fill)-2], nil, Board.Limits); err != nil {
		t.Fatalf("under page limit: %v", err)
	}
}

func TestBadIDsAndColls(t *testing.T) {
	e := newEnv(t)
	bad := []Op{
		set("elements", "", `{}`),
		set("elements", "...", `{}`),
		set("elements", "a/b", `{}`),
		set("elements", strings.Repeat("a", 41), `{}`),
		set("Elements", "a", `{}`),
		set("1x", "a", `{}`),
		set("", "a", `{}`),
		set(strings.Repeat("a", 21), "a", `{}`),
		set("elements", "a", `null`),
		set("elements", "a", `"s"`),
		set("elements", "a", ``),
		{Op: "upsert", Coll: "elements", ID: "a", Data: json.RawMessage(`{}`)},
		patch("a", nil),
		patch("a", map[string]string{}),
	}
	for _, o := range bad {
		if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{o}, nil, Board.Limits); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	e.apply(t, set("elements", "A-z_0.9~:@+x", `{}`), set("a_1", ".a", `{}`))
}

func TestSinceIncludesTombstones(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{"x":1}`), set("elements", "b", `{"x":1}`)) // 1
	e.apply(t, del("a"))                                                         // 2
	e.apply(t, patch("b", map[string]string{"x": "2"}))                          // 3
	seq, recs, err := e.s.Since(ctx, "p1", 1)
	if err != nil || seq != 3 || len(recs) != 2 {
		t.Fatalf("Since = %d %+v %v", seq, recs, err)
	}
	if recs[0].ID != "a" || !recs[0].Deleted || recs[0].Data != nil || recs[0].Seq != 2 {
		t.Fatalf("tombstone = %+v", recs[0])
	}
	if recs[1].ID != "b" || recs[1].Seq != 3 {
		t.Fatalf("b = %+v", recs[1])
	}
	if _, recs, _ := e.s.Snapshot(ctx, "p1"); len(recs) != 1 {
		t.Fatalf("Snapshot has tombstone: %+v", recs)
	}
}

func TestSeqMonotonic(t *testing.T) {
	e := newEnv(t)
	for want := int64(1); want <= 5; want++ {
		if seq := e.apply(t, set("elements", "a", fmt.Sprintf(`{"n":%d}`, want))); seq != want {
			t.Fatalf("seq = %d, want %d", seq, want)
		}
	}
	e.page(t, "p2")
	if res, _ := e.s.Apply(ctx, "p2", Board.Name, me, []Op{set("elements", "a", `{}`)}, nil, Board.Limits); res.Seq != 1 {
		t.Fatalf("p2 seq = %d", res.Seq)
	}
}

func TestPurgeTombstones(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{}`), set("elements", "b", `{}`), set("elements", "c", `{}`))
	e.apply(t, del("a"))
	e.clock = e.clock.Add(40 * 24 * time.Hour)
	e.apply(t, del("b"))
	n, err := e.s.PurgeTombstones(ctx, e.clock.Add(-30*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("PurgeTombstones = %d %v", n, err)
	}
	var left string
	e.db.QueryRow(`SELECT group_concat(id, ',') FROM (SELECT id FROM live_records ORDER BY id)`).Scan(&left)
	if left != "b,c" {
		t.Fatalf("left = %q", left)
	}
}

func TestSinceStaleAfterPurge(t *testing.T) {
	e := newEnv(t)
	e.apply(t, set("elements", "a", `{}`), set("elements", "b", `{}`)) // 1
	e.apply(t, del("a"))                                               // 2
	e.clock = e.clock.Add(40 * 24 * time.Hour)
	e.apply(t, del("b")) // 3
	if _, err := e.s.PurgeTombstones(ctx, e.clock.Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, after := range []int64{0, 1} {
		if _, _, err := e.s.Since(ctx, "p1", after); !errors.Is(err, ErrStale) {
			t.Fatalf("Since(%d) err = %v, want ErrStale", after, err)
		}
	}
	seq, recs, err := e.s.Since(ctx, "p1", 2)
	if err != nil || seq != 3 || len(recs) != 1 || recs[0].ID != "b" {
		t.Fatalf("Since(2) = %d %+v %v", seq, recs, err)
	}
	// A later purge never lowers the watermark.
	if _, err := e.s.PurgeTombstones(ctx, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Since(ctx, "p1", 1); !errors.Is(err, ErrStale) {
		t.Fatalf("watermark lowered: %v", err)
	}
	if _, recs, err := e.s.Since(ctx, "other", 0); err != nil || recs == nil {
		t.Fatalf("unknown page Since = %v %v", recs, err)
	}
}

func TestResultCreatedOnlyNewRecords(t *testing.T) {
	e := newEnv(t)
	apply := func(ops ...Op) []string {
		t.Helper()
		res, err := e.s.Apply(ctx, "p1", Board.Name, me, ops, nil, Board.Limits)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		var ids []string
		for _, r := range res.Created {
			ids = append(ids, r.Coll+"/"+r.ID)
		}
		return ids
	}
	c1 := set("comments", "c1", `{"text":"hi"}`)
	if got := apply(c1, set("elements", "e1", `{}`)); fmt.Sprint(got) != "[comments/c1 elements/e1]" {
		t.Fatalf("new records Created = %v", got)
	}
	resolve := Op{Op: "patch", Coll: "comments", ID: "c1", Fields: map[string]json.RawMessage{"resolved": json.RawMessage(`true`)}}
	gone := Op{Op: "patch", Coll: "comments", ID: "c1", Fields: map[string]json.RawMessage{"gone": json.RawMessage(`true`)}}
	if got := apply(resolve, set("elements", "e1", `{"x":1}`)); len(got) != 0 {
		t.Errorf("patch/overwrite Created = %v", got)
	}
	if got := apply(gone, set("comments", "c2", `{"text":"new"}`)); fmt.Sprint(got) != "[comments/c2]" {
		t.Errorf("soft delete + new Created = %v", got)
	}
	ungone := Op{Op: "patch", Coll: "comments", ID: "c1", Fields: map[string]json.RawMessage{"gone": json.RawMessage(`null`)}}
	if got := apply(ungone); len(got) != 0 {
		t.Errorf("un-gone Created = %v", got)
	}
	apply(del("e1"), Op{Op: "delete", Coll: "comments", ID: "c2"})
	if got := apply(set("elements", "e1", `{}`), set("comments", "c2", `{"text":"new"}`)); len(got) != 0 {
		t.Errorf("set again after delete Created = %v", got)
	}
}

func TestDataWithoutAKindIsNeverServed(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "a", `{"x":1}`)}, nil, Board.Limits); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE pages SET live_kind = ''; UPDATE live_stores SET kind = ''`); err != nil {
		t.Fatal(err)
	}
	if seq, recs, err := e.s.Snapshot(ctx, "p1"); err != nil || seq != 1 || len(recs) != 0 {
		t.Errorf("snapshot = seq %d %+v %v", seq, recs, err)
	}
	if _, recs, err := e.s.Since(ctx, "p1", 0); err != nil || len(recs) != 0 {
		t.Errorf("since = %+v %v", recs, err)
	}
	if _, err := e.s.Apply(ctx, "p1", "", me, []Op{set("elements", "b", `{}`)}, nil, Board.Limits); !errors.Is(err, ErrNotLive) {
		t.Errorf("a write without a kind = %v", err)
	}
}

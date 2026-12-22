package sheet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/live"
)

var ctx = context.Background()

func rec(coll, id, data string) live.Record {
	return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func op(coll, id, data string) live.Op {
	return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
}

// reader serves Check from a fixed record list and counts reads.
func reader(recs []live.Record, n *int) func(string) ([]live.Record, error) {
	return func(coll string) ([]live.Record, error) {
		*n++
		var out []live.Record
		for _, r := range recs {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}
}

func TestCheckTabNamesUnique(t *testing.T) {
	var n int
	tabs := []live.Record{rec("tabs", "t1", `{"name":"Chi phí"}`), rec("tabs", "t2", `{"name":"chi PHÍ"}`)}
	err := Check(reader(tabs, &n), []live.Op{op("tabs", "t2", `{"name":"chi PHÍ"}`)})
	var refused *live.RefusedError
	if !errors.As(err, &refused) || len(refused.IDs) != 1 || refused.IDs[0] != "t2" {
		t.Fatalf("duplicate name: %v (ids must be the batch's only)", err)
	}
	tabs[1] = rec("tabs", "t2", `{"name":"Chi phí","gone":1}`)
	if err := Check(reader(tabs, &n), []live.Op{op("tabs", "t2", `{}`)}); err != nil {
		t.Errorf("gone tab keeps its name: %v", err)
	}

	many := []live.Record{}
	for i := 0; i < 21; i++ {
		many = append(many, rec("tabs", fmt.Sprint("t", i), fmt.Sprintf(`{"name":"T%d"}`, i)))
	}
	if err := Check(reader(many, &n), []live.Op{op("tabs", "t0", `{}`)}); !errors.Is(err, live.ErrLimit) {
		t.Errorf("21 tabs: %v", err)
	}
	many[0] = rec("tabs", "t0", `{"name":"T0","Gone":1}`)
	if err := Check(reader(many, &n), []live.Op{op("tabs", "t0", `{}`)}); !errors.Is(err, live.ErrLimit) {
		t.Errorf("Gone is not gone: %v", err)
	}
	many[0] = rec("tabs", "t0", `{"name":"T0","gone":1}`)
	if err := Check(reader(many, &n), []live.Op{op("tabs", "t0", `{}`)}); err != nil {
		t.Errorf("20 live tabs: %v", err)
	}

	cols := []live.Record{}
	for i := 0; i < 201; i++ {
		cols = append(cols, rec("cols", fmt.Sprint("c", i), `{"tab":"t1","at":"a0"}`))
	}
	cols = append(cols, rec("cols", "x", `{"tab":"t2","at":"a0"}`))
	if err := Check(reader(cols, &n), []live.Op{op("cols", "c5", `{}`)}); !errors.Is(err, live.ErrLimit) {
		t.Errorf("201 cols: %v", err)
	}
	if err := Check(reader(cols, &n), []live.Op{op("cols", "x", `{}`)}); err != nil {
		t.Errorf("other tab's columns: %v", err)
	}
	cols[0] = rec("cols", "c0", `{"tab":"t1","at":"a0","Gone":1}`)
	if err := Check(reader(cols, &n), []live.Op{op("cols", "c5", `{}`)}); !errors.Is(err, live.ErrLimit) {
		t.Errorf("Gone column not counted: %v", err)
	}
	cols[0] = rec("cols", "c0", `{"tab":"t1","at":"a0","gone":1}`)
	if err := Check(reader(cols, &n), []live.Op{op("cols", "c5", `{}`)}); err != nil {
		t.Errorf("gone column counted: %v", err)
	}

	n = 0
	if err := Check(reader(cols, &n), []live.Op{op("rows", "r1", `{}`), op("meta", "sheet", `{}`)}); err != nil || n != 0 {
		t.Errorf("row-only batch: err %v, %d reads", err, n)
	}
}

// sample: tab t1 with rows r1..r4 (r2 gone) and cols a..c plus 27 more; tab t2 gone.
func sample() []live.Record {
	recs := []live.Record{
		rec("meta", "sheet", `{"v":1,"title":"x","tabs":["t2","t1","t9"]}`),
		rec("tabs", "t1", `{"name":"Chi phí","frozen":1}`),
		rec("tabs", "t2", `{"name":"Cũ","gone":1}`),
		rec("tabs", "t3", `{"name":"Lạc"}`),
		rec("rows", "r1", `{"tab":"t1","at":"a0"}`),
		rec("rows", "r2", `{"tab":"t1","at":"a1","gone":1}`),
		rec("rows", "r3", `{"tab":"t1","at":"a2"}`),
		rec("rows", "r4", `{"tab":"t1","at":"a2"}`),
		rec("rows", "r9", `{"tab":"t2","at":"a0"}`),
		{Coll: "rows", ID: "rx", Deleted: true},
	}
	keys := Rekey(30)
	for i, k := range keys {
		recs = append(recs, rec("cols", fmt.Sprint("c", i), fmt.Sprintf(`{"tab":"t1","at":%q}`, k)))
	}
	recs = append(recs, rec("cols", "cg", fmt.Sprintf(`{"tab":"t1","at":%q,"gone":1}`, keys[0]+"V")))
	return recs
}

func TestGridA1RoundTrip(t *testing.T) {
	g := Load(sample())
	tabs := g.Tabs()
	if len(tabs) != 2 || tabs[0].ID != "t1" || !tabs[0].Frozen || tabs[1].ID != "t3" {
		t.Fatalf("tabs = %+v", tabs)
	}
	if tb, ok := g.TabByName("chi PHÍ"); !ok || tb.ID != "t1" {
		t.Errorf("TabByName = %+v, %v", tb, ok)
	}
	if _, ok := g.TabByName("Cũ"); ok {
		t.Error("gone tab found by name")
	}
	if r, c := g.Extent("t1"); r != 3 || c != 30 {
		t.Errorf("Extent = %d, %d", r, c)
	}
	if r, c := g.Extent("t2"); r != 0 || c != 0 {
		t.Errorf("gone tab extent = %d, %d", r, c)
	}
	// Ranks skip the gone row; equal at breaks by id.
	for n, want := range map[int]string{1: "r1", 2: "r3", 3: "r4"} {
		if id, ok := g.RowID("t1", n); !ok || id != want {
			t.Errorf("RowID(%d) = %q, %v", n, id, ok)
		}
	}
	if _, ok := g.RowID("t1", 4); ok {
		t.Error("RowID past extent")
	}
	if id, _ := g.ColID("t1", 2); id != "c1" {
		t.Errorf("ColID(2) = %q (gone column must not count)", id)
	}
	if a := g.A1("t1", "r3", "c26"); a != "AA2" {
		t.Errorf("A1 = %q", a)
	}
	if a := g.A1("t1", "r2", "c0"); a != "" {
		t.Errorf("A1 of gone row = %q", a)
	}
	for in, want := range map[string][2]string{"AA2": {"r3", "c26"}, "$B$2": {"r3", "c1"}, "b$3": {"r4", "c1"}, "A1": {"r1", "c0"}} {
		r, c, err := g.Parse("t1", in)
		if err != nil || r != want[0] || c != want[1] {
			t.Errorf("Parse(%q) = %q, %q, %v", in, r, c, err)
		}
		if err == nil && in == "AA2" && g.A1("t1", r, c) != in {
			t.Errorf("round trip %q", in)
		}
	}
	for _, in := range []string{"A4", "AE1"} {
		if _, _, err := g.Parse("t1", in); !errors.Is(err, ErrOutside) {
			t.Errorf("Parse(%q) = %v, want ErrOutside", in, err)
		}
	}
	for _, in := range []string{"", "A0", "1A", "A", "$$A1", "A1:B2", "ABCDE1"} {
		if _, _, err := g.Parse("t1", in); err == nil || errors.Is(err, ErrOutside) {
			t.Errorf("Parse(%q) = %v, want bad address", in, err)
		}
	}
}

func TestTwoPatchesOneRow(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := d.Exec(`INSERT INTO users (id, email, name, created_at) VALUES (1, 'a@example.com', 'A', 0);
		INSERT INTO pages (id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p1', 1, 't', 1, 0, 0, 'sheet')`); err != nil {
		t.Fatal(err)
	}
	s := live.NewStore(d, func() time.Time { return time.Unix(1, 0) })
	me := live.Author{ID: 1, Name: "A"}
	if _, err := s.Apply(ctx, "p1", Kind.Name, me, []live.Op{op("rows", "r1", `{"tab":"t1","at":"a0"}`)}, Validate, Kind.Limits); err != nil {
		t.Fatal(err)
	}
	cell := func(col, in string) live.Op {
		return live.Op{Op: "patch", Coll: "rows", ID: "r1", Fields: map[string]json.RawMessage{col: json.RawMessage(in)}}
	}
	for _, o := range []live.Op{cell("c1", `{"in":1}`), cell("c2", `{"in":"hai"}`)} {
		if _, err := s.Apply(ctx, "p1", Kind.Name, me, []live.Op{o}, Validate, Kind.Limits); err != nil {
			t.Fatal(err)
		}
	}
	_, recs, err := s.Snapshot(ctx, "p1")
	if err != nil || len(recs) != 1 {
		t.Fatalf("snapshot = %v, %v", recs, err)
	}
	var row map[string]json.RawMessage
	if err := json.Unmarshal(recs[0].Data, &row); err != nil || string(row["c1"]) != `{"in":1}` || string(row["c2"]) != `{"in":"hai"}` {
		t.Errorf("row = %s", recs[0].Data)
	}
}

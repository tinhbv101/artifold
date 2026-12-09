package sheet

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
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
	return u.Email, err
}

type sheetEnv struct {
	srv   *live.Server
	store *live.Store
	hub   *live.Hub
	owner auth.User
	page  string
	ps    *pages.Service
}

func newSheetEnv(t *testing.T) *sheetEnv {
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
	e := &sheetEnv{store: live.NewStore(d, time.Now), hub: live.NewHub()}
	e.srv = live.NewServer(e.store, e.hub, access{ps, users}, []byte("k"), []live.Kind{Kind}, time.Now)
	if err := users.AddAllowed(ctx, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if e.owner, err = users.UpsertUser(ctx, "a@example.com", "A", ""); err != nil {
		t.Fatal(err)
	}
	p, err := ps.Create(ctx, e.owner, "S", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/sheet@1.js" defer></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	e.page, e.ps = p.ID, ps
	if ids, err := ps.LivePageIDs(ctx, "sheet"); err != nil || len(ids) != 1 || ids[0] != p.ID {
		t.Fatalf("LivePageIDs = %v, %v", ids, err)
	}
	return e
}

func (e *sheetEnv) write(t *testing.T, ops ...A1Op) {
	t.Helper()
	_, err := e.srv.Update(context.Background(), e.owner.ID, e.page, Kind.Name, MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return Expand(Load(recs), ops, counter("w"+time.Now().Format("150405.000000")+"_"))
	})
	if err != nil {
		t.Fatalf("write %+v: %v", ops, err)
	}
}

func (e *sheetEnv) snapshot(t *testing.T) (int64, []live.Record) {
	t.Helper()
	seq, recs, err := e.store.Snapshot(context.Background(), e.page)
	if err != nil {
		t.Fatal(err)
	}
	return seq, recs
}

func TestCompactKeepsReferenced(t *testing.T) {
	ctx := context.Background()
	e := newSheetEnv(t)
	e.write(t,
		A1Op{Set: "A1", Input: "=SUM(B2:B4)"},
		A1Op{Set: "B2:B6", Inputs: [][]any{{1}, {2}, {4}, {8}, {16}}},
		A1Op{Set: "D1", Input: "cột xoá"},
		A1Op{Set: "E1", Input: "=F1"},
		A1Op{AddTab: "Tạm"},
	)
	_, recs := e.snapshot(t)
	g := Load(recs)
	tab := g.Tabs()[0].ID
	row3, _ := g.RowID(tab, 3)
	row4, _ := g.RowID(tab, 4)
	row5, _ := g.RowID(tab, 5)
	row6, _ := g.RowID(tab, 6)
	colD, _ := g.ColID(tab, 4)
	colF, _ := g.ColID(tab, 6)
	tmp, _ := g.TabByName("Tạm")
	row1, _ := g.RowID(tab, 1)
	// Row 4 ends the SUM range, column F is referenced by E1; row 6, column D and tab Tạm are not referenced.
	e.write(t, A1Op{DeleteRows: &Span{At: 6}}, A1Op{DeleteRows: &Span{At: 4}}, A1Op{DeleteCols: &Span{At: 6}},
		A1Op{DeleteCols: &Span{At: 4}}, A1Op{DeleteTab: "Tạm"})
	// Nothing is old enough yet.
	seq, _ := e.snapshot(t)
	if got, err := Compact(ctx, e.srv, e.page, time.Now().Add(29*24*time.Hour)); err != nil || got != seq {
		t.Fatalf("early compact: seq %d, %v (want %d)", got, err, seq)
	}
	// A long key makes compaction re-key that tab at once, gone rows included.
	_, recs = e.snapshot(t)
	g = Load(recs)
	row2, _ := g.RowID(tab, 2)
	long := "a0" + strings.Repeat("V", 250)
	_, err := e.srv.Update(ctx, e.owner.ID, e.page, Kind.Name, MaxWriteOps, func(_ int64, _ []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "rows", ID: row2, Fields: map[string]json.RawMessage{"at": json.RawMessage(`"` + long + `"`)}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	seq, recs = e.snapshot(t)
	// With an editor online the long key waits for a later pass.
	ed := live.NewClient(live.Author{ID: e.owner.ID, Name: "A"}, true, false)
	stop := e.hub.Subscribe(e.page, ed)
	if got, err := Compact(ctx, e.srv, e.page, time.Now()); err != nil || got != seq {
		t.Fatalf("compact with an editor online: seq %d, %v (want %d)", got, err, seq)
	}
	stop()
	g = Load(recs)
	before := map[string]string{}
	for _, a1 := range []string{"A1", "B2", "B3", "B4", "D1"} {
		before[a1] = inputString(t, g, tab, a1)
	}
	sumBefore := Eval(g, time.Now())[CellKey{tab, row1, mustCol(g, tab, 1)}]

	c := live.NewClient(live.Author{ID: e.owner.ID, Name: "A"}, false, false)
	pub := live.NewClient(live.Author{Name: "Thành viên"}, false, true)
	defer e.hub.Subscribe(e.page, c)()
	defer e.hub.Subscribe(e.page, pub)()
	got, err := Compact(ctx, e.srv, e.page, time.Now().Add(31*24*time.Hour))
	if err != nil || got != seq+1 {
		t.Fatalf("compact: seq %d, %v", got, err)
	}
	for _, cl := range []*live.Client{c, pub} {
		select {
		case ev := <-cl.Events():
			var b struct {
				By map[string]any `json:"by"`
			}
			if err := json.Unmarshal(cl2payload(cl, ev), &b); err != nil || b.By["id"] != float64(0) {
				t.Fatalf("batch by = %v (%v)", b.By, err)
			}
			if cl.Public && b.By["name"] != "Thành viên" {
				t.Fatalf("public by = %v", b.By)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no batch event")
		}
	}

	_, recs = e.snapshot(t)
	ids := map[string]map[string]bool{}
	for _, r := range recs {
		if ids[r.Coll] == nil {
			ids[r.Coll] = map[string]bool{}
		}
		ids[r.Coll][r.ID] = true
	}
	switch {
	case !ids["rows"][row4]:
		t.Error("referenced gone row 4 was deleted")
	case ids["rows"][row6]:
		t.Error("unreferenced gone row 6 survived")
	case !ids["cols"][colF]:
		t.Error("referenced gone column F was deleted")
	case ids["cols"][colD]:
		t.Error("unreferenced gone column D survived")
	case ids["tabs"][tmp.ID]:
		t.Error("gone tab survived")
	}
	for _, r := range recs {
		if (r.Coll == "rows" || r.Coll == "cols") && strings.Contains(string(r.Data), tmp.ID) {
			t.Errorf("%s %s of the gone tab survived", r.Coll, r.ID)
		}
		if r.Coll == "rows" && strings.Contains(string(r.Data), `"`+colD+`"`) {
			t.Errorf("row %s keeps a cell of gone column D", r.ID)
		}
		if r.Coll == "meta" && strings.Contains(string(r.Data), tmp.ID) {
			t.Error("meta.tabs still lists the gone tab")
		}
		var d map[string]json.RawMessage
		_ = json.Unmarshal(r.Data, &d)
		if at := str(d["at"]); NeedsRekey(at) {
			t.Errorf("%s %s keeps a long key", r.Coll, r.ID)
		}
	}
	// The kept gone row was re-keyed with the live ones, so it still sits between its neighbours.
	at := map[string]string{}
	for _, r := range recs {
		if r.Coll == "rows" {
			at[r.ID] = decode(r).at
		}
	}
	if !(at[row3] < at[row4] && at[row4] < at[row5]) {
		t.Errorf("gone row 4 moved: %q %q %q", at[row3], at[row4], at[row5])
	}
	g = Load(recs)
	for a1, want := range before {
		if got := inputString(t, g, tab, a1); got != want {
			t.Errorf("%s = %q after compaction, want %q", a1, got, want)
		}
	}
	if v := Eval(g, time.Now())[CellKey{tab, row1, mustCol(g, tab, 1)}]; v != sumBefore || v.Num != 3 {
		t.Errorf("A1 = %+v, want %+v (3)", v, sumBefore)
	}
	// A second pass finds nothing to do.
	if again, err := Compact(ctx, e.srv, e.page, time.Now().Add(31*24*time.Hour)); err != nil || again != got {
		t.Fatalf("second compact: seq %d, %v", again, err)
	}
}

func cl2payload(c *live.Client, ev live.Event) []byte {
	if c.Public && ev.Public != nil {
		return ev.Public
	}
	return ev.Data
}

func inputString(t *testing.T, g *Grid, tab, a1 string) string {
	t.Helper()
	r, c, err := g.Parse(tab, a1)
	if err != nil {
		t.Fatalf("%s: %v", a1, err)
	}
	return fmt.Sprint(ToA1Form(g, tab, fmt.Sprint(g.inputs[r][c])))
}

// A seed refused at commit (here over 10,000 records) falls back to the default sheet.
func TestSeedRefusedFallsBackToDefault(t *testing.T) {
	ctx := context.Background()
	e := newSheetEnv(t)
	p, err := e.ps.Create(ctx, e.owner, "Big", []pages.File{
		{Path: "index.html", Data: []byte(`<script src="_rt/sheet@1.js" defer></script>`)},
		{Path: "sheet.json", Data: []byte(`[{"insert_rows":{"at":51,"count":9923}}]`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.srv.View(ctx, e.owner.ID, p.ID, Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	g := Load(v.Records)
	if tabs := g.Tabs(); len(v.Records) != 78 || len(tabs) != 1 {
		t.Fatalf("%d records, tabs %+v", len(v.Records), tabs)
	}
	// Trashed pages are left out of maintenance.
	if err := e.ps.Delete(ctx, e.owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if ids, err := e.ps.LivePageIDs(ctx, Kind.Name); err != nil || len(ids) != 1 || ids[0] != e.page {
		t.Fatalf("LivePageIDs = %v, %v", ids, err)
	}
}

// Rows, columns and cells with no tab or column are dropped only once old.
func TestCompactOrphansAge(t *testing.T) {
	now := time.Now().Unix()
	rec := func(coll, id, data string, age int64) live.Record {
		return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data), Updated: now - age}
	}
	cut := now - int64(GoneRetention/time.Second)
	old := int64(GoneRetention/time.Second) + 60
	recs := []live.Record{
		rec("tabs", "t", `{"name":"A"}`, old),
		rec("cols", "c", `{"tab":"t","at":"a0"}`, old),
		rec("rows", "young", `{"tab":"t","at":"a0","c":{"in":1},"x":{"in":2}}`, 0),
		rec("rows", "aged", `{"tab":"t","at":"a1","c":{"in":1},"x":{"in":2}}`, old),
		rec("rows", "orphanYoung", `{"tab":"gone","at":"a0"}`, 0),
		rec("rows", "orphanOld", `{"tab":"gone","at":"a0"}`, old),
	}
	got := map[string]string{}
	for _, o := range compactOps(recs, cut, true, map[string]bool{}) {
		got[o.ID] = o.Op
		if o.ID == "aged" && (string(o.Fields["x"]) != "null" || o.Fields["c"] != nil) {
			t.Errorf("aged row patch = %v", o.Fields)
		}
	}
	want := map[string]string{"orphanOld": "delete", "aged": "patch"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ops = %v, want %v", got, want)
	}
}

// A write past MaxRecords first drops gone records nothing references, at any age, then lands.
func TestFullSheetReclaimsGone(t *testing.T) {
	ctx := context.Background()
	e := newSheetEnv(t)
	e.write(t, A1Op{Set: "A1", Input: 5.0}, A1Op{Set: "B2", Input: "=A1"})
	_, recs := e.snapshot(t)
	g := Load(recs)
	tab := g.Tabs()[0].ID
	refRow, _ := g.RowID(tab, 1)
	e.write(t, A1Op{DeleteRows: &Span{At: 1}}) // B2, now B1, still names the gone row
	for i := range 25 {
		ops := []A1Op{{InsertRows: &Span{At: 1, Count: 500}}, {Set: "A1:A2", Inputs: [][]any{{i}, {i}}}, {DeleteRows: &Span{At: 1, Count: 500}}}
		ids := counter(fmt.Sprintf("c%d_", i))
		if _, err := e.srv.EditAsSystem(ctx, e.page, Kind.Name, MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
			return Expand(Load(recs), ops, ids)
		}); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
	_, recs = e.snapshot(t)
	if len(recs) > MaxRecords {
		t.Fatalf("%d records", len(recs))
	}
	kept := false
	for _, r := range recs {
		kept = kept || r.Coll == "rows" && r.ID == refRow
	}
	if !kept {
		t.Error("the gone row a live formula names was dropped")
	}
}

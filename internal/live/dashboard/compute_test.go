package dashboard

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func records(t *testing.T, ops []live.Op) []live.Record {
	t.Helper()
	var out []live.Record
	for i, o := range ops {
		if o.Op != "set" {
			t.Fatalf("seed op %v", o)
		}
		out = append(out, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data, Seq: int64(i + 1)})
	}
	return out
}

func sheetRecs(t *testing.T) []live.Record {
	t.Helper()
	ops, err := sheet.Kind.ParseSeed([]byte(`[{"rename_tab":["Trang tính 1","Thu"]},{"tab":"Thu","set":"A1","inputs":[["Tháng","Bán","Thu"],["T1",10,100],["T2",20,"=B3*3"],["T3","",50]]}]`))
	if err != nil {
		t.Fatal(err)
	}
	return records(t, ops)
}

func dbRecs(t *testing.T) []live.Record {
	t.Helper()
	ops, err := livedb.ParseSeed([]byte(`{"props":[{"name":"Trạng thái","type":"select","options":["Mới","Xong"]},{"name":"Giờ","type":"number"},{"name":"Duyệt","type":"checkbox"},{"name":"Ghi chú","type":"text"}],
	"rows":[{"title":"Bản tin","values":{"Trạng thái":"Xong","Giờ":4,"Duyệt":true,"Ghi chú":"gấp"}},{"title":"Áp phích","values":{"Trạng thái":"Mới","Giờ":12}},{"title":"Chuyên mục","values":{"Trạng thái":"Xong","Giờ":6,"Ghi chú":"chờ ảnh"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	recs := records(t, ops)
	view := `{"at":"z","name":"Đã xong","type":"table","filters":[{"prop":"p1","op":"eq","val":"o2"}],"sorts":[{"prop":"p2","dir":"desc"}],"props":["p2","p4"]}`
	return append(recs, live.Record{Coll: "views", ID: "vx", Data: json.RawMessage(view)})
}

func num(f float64) *float64 { return &f }

func card(typ string, s Source) Card { return Card{ID: "c", Type: typ, W: 3, H: 2, Source: &s} }

func TestSheetCards(t *testing.T) {
	ctx, now, recs := context.Background(), time.Unix(1_800_000_000, 0), sheetRecs(t)
	kpi := func(rng, agg, col string) *float64 {
		return sheetCard(ctx, card("kpi", Source{Kind: "sheet", Range: rng, Agg: agg, Col: col}), sheet.NewBook(sheet.Load(recs), now)).Value
	}
	for name, c := range map[string]struct {
		got  *float64
		want float64
	}{
		"sum":      {kpi("Thu!C2:C4", "sum", ""), 210},
		"sum col":  {kpi("A1:C4", "sum", "c"), 210},
		"avg":      {kpi("B2:B4", "avg", ""), 15},
		"count":    {kpi("A1:A4", "count", ""), 4},
		"min":      {kpi("C2:C4", "min", ""), 50},
		"max":      {kpi("A1:C4", "max", ""), 100},
		"max col":  {kpi("A1:C4", "max", "B"), 20},
		"count c2": {kpi("B1:B4", "count", ""), 3},
	} {
		if c.got == nil || *c.got != c.want {
			t.Errorf("%s = %v, want %v", name, c.got, c.want)
		}
	}
	if v := kpi("A1:A4", "avg", ""); v != nil {
		t.Errorf("avg of text = %v", *v)
	}

	ch := sheetCard(ctx, card("chart", Source{Kind: "sheet", Range: "A1:C4", Chart: "bar"}), sheet.NewBook(sheet.Load(recs), now))
	want := Result{Labels: []string{"T1", "T2", "T3"}, Series: []Series{{Name: "Bán", Values: []*float64{num(10), num(20), nil}}, {Name: "Thu", Values: []*float64{num(100), num(60), num(50)}}}}
	if !reflect.DeepEqual(ch.Series, want.Series) || !reflect.DeepEqual(ch.Labels, want.Labels) {
		t.Errorf("chart = %+v", ch)
	}
	one := sheetCard(ctx, card("chart", Source{Kind: "sheet", Range: "A1:C4", Chart: "pie", Series: []string{"C"}}), sheet.NewBook(sheet.Load(recs), now))
	if len(one.Series) != 1 || one.Series[0].Name != "Thu" {
		t.Errorf("series C = %+v", one)
	}

	tb := sheetCard(ctx, card("table", Source{Kind: "sheet", Range: "A1:C3"}), sheet.NewBook(sheet.Load(recs), now))
	if !reflect.DeepEqual(tb.Head, []string{"Tháng", "Bán", "Thu"}) || len(tb.Rows) != 2 || tb.Rows[1][2] != 60.0 {
		t.Errorf("table = %+v", tb)
	}

	if r := sheetCard(ctx, card("table", Source{Kind: "sheet", Range: "Chi!A1:B2"}), sheet.NewBook(sheet.Load(recs), now)); r.Error == "" {
		t.Errorf("unknown tab = %+v", r)
	}
}

func TestDBCards(t *testing.T) {
	recs := dbRecs(t)
	run := func(c Card) Result {
		r, _ := dbCard(c, recs, nil, nil)
		return r
	}
	if r := run(card("kpi", Source{Kind: "db", Agg: "count"})); r.Value == nil || *r.Value != 3 {
		t.Errorf("count all = %+v", r)
	}
	if r := run(card("kpi", Source{Kind: "db", View: "vx", Agg: "count"})); r.Value == nil || *r.Value != 2 {
		t.Errorf("count view = %+v", r)
	}
	if r := run(card("kpi", Source{Kind: "db", View: "vx", Agg: "sum", Col: "p2"})); r.Value == nil || *r.Value != 10 {
		t.Errorf("sum view = %+v", r)
	}
	if r := run(card("kpi", Source{Kind: "db", Agg: "max", Col: "p2"})); r.Value == nil || *r.Value != 12 {
		t.Errorf("max = %+v", r)
	}
	if r := run(card("kpi", Source{Kind: "db", Agg: "count", Col: "p4"})); r.Value == nil || *r.Value != 2 {
		t.Errorf("count filled = %+v", r)
	}
	ch := run(card("chart", Source{Kind: "db", View: "vx", Chart: "bar"}))
	want := Result{Labels: []string{"Chuyên mục", "Bản tin"}, Series: []Series{{Name: "Giờ", Values: []*float64{num(6), num(4)}}}}
	if !reflect.DeepEqual(ch.Series, want.Series) || !reflect.DeepEqual(ch.Labels, want.Labels) {
		t.Errorf("chart = %+v", ch)
	}
	by := run(card("chart", Source{Kind: "db", Chart: "pie", Label: "p1", Series: []string{"p2"}}))
	if !reflect.DeepEqual(by.Labels, []string{"Xong", "Mới", "Xong"}) {
		t.Errorf("label by status = %+v", by)
	}
	tb := run(card("table", Source{Kind: "db", View: "vx"}))
	if !reflect.DeepEqual(tb.Head, []string{"Tên", "Giờ", "Ghi chú"}) || !reflect.DeepEqual(tb.Rows, [][]any{{"Chuyên mục", "6", "chờ ảnh"}, {"Bản tin", "4", "gấp"}}) {
		t.Errorf("table = %+v", tb)
	}
	if m := tb.Meta; m == nil || len(m.Views) != 2 || m.Views[1] != (MetaItem{ID: "vx", Name: "Đã xong"}) || m.Props[1] != (MetaItem{ID: "p2", Name: "Giờ", Type: "number"}) {
		t.Errorf("db meta = %+v", tb.Meta)
	}
	if r := run(card("table", Source{Kind: "db", View: "nope"})); r.Error == "" {
		t.Errorf("unknown view = %+v", r)
	}
	if r := run(card("kpi", Source{Kind: "db", Agg: "sum", Col: "p9"})); r.Error == "" {
		t.Errorf("unknown column = %+v", r)
	}
}

func TestFilters(t *testing.T) {
	recs := dbRecs(t)
	count := func(filters, sorts string) []string {
		rs := append([]live.Record{}, recs...)
		rs = append(rs, live.Record{Coll: "views", ID: "vt", Data: json.RawMessage(`{"at":"zz","name":"t","type":"table","filters":` + filters + `,"sorts":` + sorts + `}`)})
		tb, _ := dbCard(card("table", Source{Kind: "db", View: "vt"}), rs, nil, nil)
		var titles []string
		for _, r := range tb.Rows {
			titles = append(titles, r[0].(string))
		}
		return titles
	}
	cases := []struct {
		filters, sorts string
		want           []string
	}{
		{`[{"prop":"p4","op":"contains","val":"ẢNH"}]`, `[]`, []string{"Chuyên mục"}},
		{`[{"prop":"p2","op":"gt","val":5}]`, `[{"prop":"p2","dir":"asc"}]`, []string{"Chuyên mục", "Áp phích"}},
		{`[{"prop":"p2","op":"lt","val":"6"}]`, `[]`, []string{"Bản tin"}},
		{`[{"prop":"p3","op":"checked"}]`, `[]`, []string{"Bản tin"}},
		{`[{"prop":"p3","op":"unchecked"}]`, `[]`, []string{"Áp phích", "Chuyên mục"}},
		{`[{"prop":"p4","op":"empty"}]`, `[]`, []string{"Áp phích"}},
		{`[{"prop":"p4","op":"notempty"}]`, `[{"prop":"title","dir":"desc"}]`, []string{"Chuyên mục", "Bản tin"}},
		{`[{"prop":"p1","op":"neq","val":"o2"}]`, `[]`, []string{"Áp phích"}},
		{`[{"prop":"title","op":"eq","val":"bản tin"}]`, `[]`, []string{"Bản tin"}},
		{`[{"prop":"p2","op":"eq","val":12}]`, `[]`, []string{"Áp phích"}},
		{`[]`, `[{"prop":"p1","dir":"asc"},{"prop":"p2","dir":"desc"}]`, []string{"Áp phích", "Chuyên mục", "Bản tin"}},
	}
	for _, c := range cases {
		if got := count(c.filters, c.sorts); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s = %v, want %v", c.filters, c.sorts, got, c.want)
		}
	}
}

func TestComputeAccess(t *testing.T) {
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	other := "99999999-2222-3333-4444-555555555555"
	d := &Dashboard{Cards: []Card{
		{ID: "t", Type: "text", Body: nil},
		{ID: "u", Type: "kpi"},
		{ID: "s", Type: "kpi", Source: &Source{Page: srcID, Kind: "sheet", Range: "C2:C4", Agg: "sum"}},
		{ID: "s2", Type: "table", Source: &Source{Page: srcID, Kind: "sheet", Range: "A1:B2"}},
		{ID: "x", Type: "kpi", Source: &Source{Page: other, Kind: "db", Agg: "count"}},
		{ID: "k", Type: "kpi", Source: &Source{Page: srcID, Kind: "db", Agg: "count"}},
	}}
	reads := map[string]int{}
	read := func(page, kind string, by int64) (string, *Data, error) {
		reads[page+kind]++
		switch {
		case page == other:
			return "", nil, pages.ErrForbidden
		case kind == "db":
			return "", nil, &live.NotLiveError{Kind: "sheet"}
		}
		return "", NewData(sheetRecs(t), now), nil
	}
	out := Compute(ctx, read, d, nil)
	if _, ok := out["t"]; ok {
		t.Error("text card computed")
	}
	if _, ok := out["u"]; ok {
		t.Error("unbound card computed")
	}
	if r := out["s"]; r.Value == nil || *r.Value != 210 {
		t.Errorf("sheet = %+v", r)
	}
	if r := out["s"]; r.Meta == nil || !reflect.DeepEqual(r.Meta.Tabs, []string{"Thu"}) {
		t.Errorf("sheet meta = %+v", r.Meta)
	}
	if r := out["x"]; !r.Denied || r.Value != nil {
		t.Errorf("forbidden = %+v", r)
	}
	if r := out["k"]; r.Denied || r.Error == "" {
		t.Errorf("wrong kind = %+v", r)
	}
	if reads[srcID+"sheet"] != 1 {
		t.Errorf("sheet read %d times", reads[srcID+"sheet"])
	}
}

func TestHugeSheetRangeIsNotCutSilently(t *testing.T) {
	ops, err := sheet.Kind.ParseSeed([]byte(`[{"insert_cols":{"at":27,"count":150}},{"set":"A1","input":1},{"set":"A50","input":2}]`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, now, recs := context.Background(), time.Unix(1_800_000_000, 0), records(t, ops)
	if r := sheetCard(ctx, card("kpi", Source{Kind: "sheet", Range: "A1:FT50", Agg: "sum"}), sheet.NewBook(sheet.Load(recs), now)); r.Value != nil || !strings.Contains(r.Error, "5000") {
		t.Errorf("kpi over a cut range = %+v", r)
	}
	if r := sheetCard(ctx, card("chart", Source{Kind: "sheet", Range: "A1:FT50", Chart: "bar"}), sheet.NewBook(sheet.Load(recs), now)); r.Series != nil || r.Error == "" {
		t.Errorf("chart over a cut range = %+v", r.Error)
	}
	if r := sheetCard(ctx, card("table", Source{Kind: "sheet", Range: "A1:FT50"}), sheet.NewBook(sheet.Load(recs), now)); r.Error != "" || !r.More {
		t.Errorf("table over a cut range = more %v, %q", r.More, r.Error)
	}
}

func TestTextSortsInVietnameseOrder(t *testing.T) {
	words := []string{"đào", "dừa", "ấm", "xoài", "an", "ăn", "ổi", "oản"}
	slices.SortFunc(words, func(a, b string) int { return compareKeys(sortKey{text: a}, sortKey{text: b}) })
	if want := []string{"an", "ăn", "ấm", "dừa", "đào", "oản", "ổi", "xoài"}; !slices.Equal(words, want) {
		t.Errorf("order = %v, want %v", words, want)
	}
}

func TestARollupColumnIsFilteredByItsTotal(t *testing.T) {
	target := "99999999-2222-3333-4444-555555555555"
	recs := append(dbRecs(t),
		live.Record{Coll: "props", ID: "rel", Data: json.RawMessage(`{"at":"x","name":"Dự án","type":"relation","target":"` + target + `"}`)},
		live.Record{Coll: "props", ID: "roll", Data: json.RawMessage(`{"at":"y","name":"Lớn nhất","type":"rollup","rollup":{"rel":"rel","prop":"cost","fn":"max"}}`)},
		live.Record{Coll: "rows", ID: "with", Data: json.RawMessage(`{"at":"zz","title":"Có giá","rel":["x1"]}`)})
	linked := []live.Record{{Coll: "props", ID: "cost", Data: json.RawMessage(`{"at":"a0","name":"Giá","type":"number"}`)},
		{Coll: "rows", ID: "x1", Data: json.RawMessage(`{"at":"a0","title":"Web","cost":10}`)}}
	for filter, want := range map[string]int{`"op":"gt","val":9`: 1, `"op":"gt","val":10`: 0, `"op":"lt","val":11`: 1, `"op":"empty"`: 3, `"op":"notempty"`: 1} {
		view := live.Record{Coll: "views", ID: "vt", Data: json.RawMessage(`{"at":"zz","name":"t","type":"table","filters":[{"prop":"roll",` + filter + `}]}`)}
		r, _ := dbCard(card("table", Source{Kind: "db", View: "vt"}), append(slices.Clone(recs), view), func(string) ([]live.Record, error) { return linked, nil }, nil)
		if r.Error != "" || len(r.Rows) != want {
			t.Errorf("%s = %d rows %q, want %d", filter, len(r.Rows), r.Error, want)
		}
	}
}

func TestAFilterOnALostColumnStopsTheCard(t *testing.T) {
	target := "99999999-2222-3333-4444-555555555555"
	recs := append(dbRecs(t),
		live.Record{Coll: "props", ID: "rel", Data: json.RawMessage(`{"at":"x","name":"Dự án","type":"relation","target":"` + target + `"}`)},
		live.Record{Coll: "props", ID: "roll", Data: json.RawMessage(`{"at":"y","name":"Tổng","type":"rollup","rollup":{"rel":"rel","prop":"cost","fn":"sum"}}`)})
	linked := []live.Record{{Coll: "props", ID: "cost", Data: json.RawMessage(`{"at":"a0","name":"Giá","type":"number"}`)}}
	open := func(string) ([]live.Record, error) { return linked, nil }
	shut := func(string) ([]live.Record, error) { return nil, pages.ErrForbidden }
	without := func(recs []live.Record, id string) []live.Record {
		return slices.DeleteFunc(slices.Clone(recs), func(r live.Record) bool { return r.ID == id })
	}
	view := func(prop, op string) live.Record {
		return live.Record{Coll: "views", ID: "vt", Data: json.RawMessage(`{"at":"zz","name":"t","type":"table","filters":[{"prop":"` + prop + `","op":"` + op + `","val":"o2"}]}`)}
	}
	for _, c := range []struct {
		name    string
		recs    []live.Record
		resolve livedb.Resolver
		prop    string
		stops   bool
	}{
		{"column there", recs, open, "p1", false},
		{"column deleted", without(recs, "p1"), open, "p1", true},
		{"title", recs, open, "title", false},
		{"rollup", recs, open, "roll", false},
		{"relation of the rollup deleted", without(recs, "rel"), open, "roll", true},
		{"linked database closed", recs, shut, "roll", true},
		{"linked column deleted", recs, func(string) ([]live.Record, error) { return without(linked, "cost"), nil }, "roll", true},
	} {
		for _, op := range []string{"eq", "neq", "empty"} {
			for _, k := range []Card{card("kpi", Source{Kind: "db", View: "vt", Agg: "count"}), card("chart", Source{Kind: "db", View: "vt", Chart: "bar", Series: []string{"p2"}}), card("table", Source{Kind: "db", View: "vt"})} {
				r, _ := dbCard(k, append(slices.Clone(c.recs), view(c.prop, op)), c.resolve, nil)
				if c.stops != (r.Error != "") || c.stops && (r.Value != nil || r.Rows != nil || r.Series != nil) {
					t.Errorf("%s, %s, %s = %+v", c.name, op, k.Type, r)
				}
			}
		}
	}
}

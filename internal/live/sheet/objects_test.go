package sheet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

func TestValidateObjects(t *testing.T) {
	rng := `"{r:r1,c:c1}:{r:r9,c:c2}"`
	cases := []struct {
		coll, data string
		ok         bool
	}{
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300,"title":"Doanh thu"}`, true},
		{"charts", `{"tab":"t1","type":"pie","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300,"gone":1}`, true},
		{"charts", `{"tab":"t1","type":"line","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300}`, true},
		{"charts", `{"tab":"t1","type":"area","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":"A1:B9","at":"{r:r2,c:c5}","w":480,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":"{c:c1}:{c:c2}","at":"{r:r2,c:c5}","w":480,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":"{t:t2,r:r1,c:c1}:{t:t2,r:r9,c:c2}","at":"{r:r2,c:c5}","w":480,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":` + rng + `,"w":480,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":50,"h":300}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":3000}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300,"title":"` + strings.Repeat("x", 101) + `"}`, false},
		{"charts", `{"tab":"t1","type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300,"x":1}`, false},
		{"charts", `{"type":"bar","range":` + rng + `,"at":"{r:r2,c:c5}","w":480,"h":300}`, false},

		{"validations", `{"tab":"t1","range":` + rng + `,"list":["Mới","Đang làm","Xong"]}`, true},
		{"validations", `{"tab":"t1","range":"{r:r1,c:c1}","list":["a"]}`, true},
		{"validations", `{"tab":"t1","range":` + rng + `,"list":[]}`, false},
		{"validations", `{"tab":"t1","range":` + rng + `,"list":[""]}`, false},
		{"validations", `{"tab":"t1","range":` + rng + `,"list":[1]}`, false},
		{"validations", `{"tab":"t1","range":` + rng + `,"list":["` + strings.Repeat("x", 101) + `"]}`, false},
		{"validations", `{"tab":"t1","range":` + rng + `,"list":` + manyItems(101) + `}`, false},

		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"gt","a":100,"style":"red"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"lt","a":-1.5,"style":"green"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"between","a":1,"b":9,"style":"yellow"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"eq","a":"Xong","style":"blue"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"text","a":"trễ","style":"orange"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"scale","style":"green"}`, true},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"gt","style":"red"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"gt","a":"x","style":"red"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"between","a":1,"style":"red"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"text","a":"","style":"red"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"regex","a":"x","style":"red"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"gt","a":1,"style":"#ff0000"}`, false},
		{"condfmts", `{"tab":"t1","range":` + rng + `,"rule":"scale","a":1,"style":"red"}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, "o1", obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("Validate(%s, %s) = %v, want ok=%v", c.coll, c.data, err, c.ok)
		}
	}
}

func manyItems(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = "x"
	}
	b, _ := json.Marshal(items)
	return string(b)
}

func TestCheckObjectCaps(t *testing.T) {
	var recs []live.Record
	chart := `{"tab":"t1","type":"bar","range":"{r:r1,c:c1}:{r:r2,c:c2}","at":"{r:r1,c:c3}","w":400,"h":300}`
	for i := range MaxCharts + 1 {
		recs = append(recs, live.Record{Coll: "charts", ID: "k" + string(rune('a'+i%26)) + strings.Repeat("x", i/26), Data: json.RawMessage(chart)})
	}
	read := func(coll string) ([]live.Record, error) {
		var out []live.Record
		for _, r := range recs {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}
	err := Check(read, []live.Op{{Op: "set", Coll: "charts", ID: recs[0].ID}})
	if !errors.Is(err, live.ErrLimit) {
		t.Fatalf("Check over the chart cap = %v", err)
	}
	recs[0].Data = json.RawMessage(strings.Replace(chart, `"w":400`, `"w":400,"gone":1`, 1))
	if err := Check(read, []live.Op{{Op: "set", Coll: "charts", ID: recs[0].ID}}); err != nil {
		t.Fatalf("gone charts count: %v", err)
	}
}

func TestCompactKeepsObjectRangeEnds(t *testing.T) {
	rec := func(coll, id, data string, updated int64) live.Record {
		return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data), Updated: updated}
	}
	recs := []live.Record{
		rec("meta", "sheet", `{"v":1,"title":"","tabs":["t1","t2"]}`, 1),
		rec("tabs", "t1", `{"name":"A"}`, 1),
		rec("tabs", "t2", `{"name":"B","gone":1}`, 1),
		rec("cols", "c1", `{"tab":"t1","at":"a0"}`, 1),
		rec("rows", "r1", `{"tab":"t1","at":"a0"}`, 1),
		rec("rows", "r9", `{"tab":"t1","at":"a5","gone":1}`, 1),
		rec("rows", "rx", `{"tab":"t1","at":"a6","gone":1}`, 1),
		rec("charts", "k1", `{"tab":"t1","type":"bar","range":"{r:r1,c:c1}:{r:r9,c:c1}","at":"{r:r1,c:c1}","w":400,"h":300}`, 1),
		rec("charts", "k2", `{"tab":"t1","type":"bar","range":"{r:r1,c:c1}:{r:r1,c:c1}","at":"{r:r1,c:c1}","w":400,"h":300,"gone":1}`, 1),
		rec("condfmts", "f1", `{"tab":"t2","range":"{r:r1,c:c1}","rule":"scale","style":"red"}`, 1),
	}
	dropped := map[string]bool{}
	for _, o := range compactOps(recs, 100, false, map[string]bool{}) {
		if o.Op == "delete" {
			dropped[o.Coll+"/"+o.ID] = true
		}
	}
	for _, want := range []string{"rows/rx", "charts/k2", "tabs/t2", "condfmts/f1"} {
		if !dropped[want] {
			t.Errorf("%s not dropped: %v", want, dropped)
		}
	}
	if dropped["rows/r9"] || dropped["charts/k1"] {
		t.Errorf("a chart's range end or the chart was dropped: %v", dropped)
	}
}

func objectsByKind(t *testing.T, recs []live.Record) map[string][]ObjectOut {
	t.Helper()
	res, err := Read(context.Background(), Load(recs), "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]ObjectOut{}
	for _, o := range res.Objects {
		out[o.Kind] = append(out[o.Kind], o)
	}
	return out
}

func TestWriteObjects(t *testing.T) {
	recs := expandOK(t, nil,
		A1Op{Set: "A1", Inputs: [][]any{{"Tháng", "Thu"}, {"T1", 10}, {"T2", 30}}},
		A1Op{Chart: &ChartSpec{Type: "bar", Range: "A1:B3", Title: "Thu theo tháng"}},
		A1Op{Validation: &ListSpec{Range: "C2:C9", List: []string{"Mới", "Xong"}}},
		A1Op{CondFormat: &CondSpec{Range: "B2:B3", Rule: "gt", Value: 20, Style: "green"}},
		A1Op{CondFormat: &CondSpec{Range: "A2:A3", Rule: "text", Value: "T2", Style: "yellow"}},
		A1Op{CondFormat: &CondSpec{Range: "B2:B3", Rule: "scale", Style: "blue"}},
	)
	objs := objectsByKind(t, recs)
	if c := objs["chart"]; len(c) != 1 || c[0].Range != "A1:B3" || c[0].At != "D1" || c[0].W != 480 || c[0].H != 300 ||
		c[0].Type != "bar" || c[0].Title != "Thu theo tháng" || c[0].Tab != "Trang tính 1" || c[0].ID == "" {
		t.Fatalf("charts = %+v", c)
	}
	if v := objs["validation"]; len(v) != 1 || v[0].Range != "C2:C9" || strings.Join(v[0].List, ",") != "Mới,Xong" {
		t.Fatalf("validations = %+v", v)
	}
	if f := objs["cond_format"]; len(f) != 3 || f[0].Rule == "" {
		t.Fatalf("cond formats = %+v", f)
	}

	recs = apply(recs, mustExpand(t, recs, A1Op{Set: "A1", Input: "x"}, A1Op{InsertRows: &Span{At: 1}}))
	if c := objectsByKind(t, recs)["chart"]; c[0].Range != "A2:B4" || c[0].At != "D2" {
		t.Fatalf("chart after a row insert above = %+v", c[0])
	}

	id := objectsByKind(t, recs)["validation"][0].ID
	recs = apply(recs, mustExpand(t, recs, A1Op{DeleteObject: id}))
	if v := objectsByKind(t, recs)["validation"]; len(v) != 0 {
		t.Fatalf("validation after delete = %+v", v)
	}

	for _, bad := range []A1Op{
		{Chart: &ChartSpec{Type: "area", Range: "A1:B3"}},
		{Chart: &ChartSpec{Type: "bar", Range: "A:B"}},
		{Chart: &ChartSpec{Type: "bar", Range: "A1:B3", W: 5000}},
		{Validation: &ListSpec{Range: "C2:C9"}},
		{CondFormat: &CondSpec{Range: "B2:B3", Rule: "gt", Value: "x", Style: "green"}},
		{CondFormat: &CondSpec{Range: "B2:B3", Rule: "gt", Value: 1, Style: "#00ff00"}},
		{DeleteObject: "nope"},
	} {
		if _, err := Expand(Load(recs), []A1Op{bad}, counter("b")); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func mustExpand(t *testing.T, recs []live.Record, ops ...A1Op) []live.Op {
	t.Helper()
	out, err := Expand(Load(recs), ops, counter(fmt.Sprintf("m%d_", len(recs))))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range out {
		var d map[string]json.RawMessage
		_ = json.Unmarshal(o.Data, &d)
		if err := Validate(o.Coll, o.ID, d); err != nil {
			t.Fatalf("op %s/%s refused: %v", o.Coll, o.ID, err)
		}
	}
	return out
}

func TestSortRows(t *testing.T) {
	recs := expandOK(t, nil, A1Op{Set: "A1", Inputs: [][]any{
		{"Tên", "Điểm", "Gấp đôi"},
		{"An", 5, "=B2*2"},
		{"Bình", 9, "=B3*2"},
		{"Chi", nil, "=B4*2"},
		{"Dũng", 7, "=B5*2"},
		{"Tổng", "=SUM(B2:B5)", nil},
	}})
	recs = apply(recs, mustExpand(t, recs, A1Op{Sort: &SortSpec{Range: "A2:C5", By: "B", Desc: true}}))
	g := Load(recs)
	want := [][]any{{"Bình", 9.0, "=B2*2"}, {"Dũng", 7.0, "=B3*2"}, {"An", 5.0, "=B4*2"}, {"Chi", nil, "=B5*2"}}
	for i, row := range want {
		for j, v := range row {
			a1 := fmt.Sprintf("%c%d", 'A'+j, i+2)
			if got := inputAt(t, g, "Trang tính 1", a1); got != v {
				t.Errorf("%s = %v, want %v", a1, got, v)
			}
		}
	}
	if got := inputAt(t, g, "Trang tính 1", "B6"); got != "=SUM(B2:B5)" {
		t.Errorf("total = %v", got)
	}
	recs = apply(recs, mustExpand(t, recs, A1Op{Sort: &SortSpec{Range: "A2:C5", By: "A"}}))
	if got := inputAt(t, Load(recs), "Trang tính 1", "A2"); got != "An" {
		t.Errorf("ascending A2 = %v", got)
	}
	if _, err := Expand(Load(recs), []A1Op{{Sort: &SortSpec{Range: "A2:C5", By: "7"}}}, counter("b")); err == nil {
		t.Error("bad sort column accepted")
	}
}

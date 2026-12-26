package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

const target = "0f8fad5b-d9cb-469f-a165-70867728950e"

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test json %s: %v", s, err)
	}
	return m
}

func rec(coll, id, data string) live.Record {
	return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		name, coll, data string
		ok               bool
	}{
		{"text prop", "props", `{"at":"a0","name":"Ghi chú","type":"text"}`, true},
		{"prop no name", "props", `{"at":"a0","name":" ","type":"text"}`, false},
		{"prop bad type", "props", `{"at":"a0","name":"A","type":"formula"}`, false},
		{"prop bad key", "props", `{"at":"a00","name":"A","type":"text"}`, false},
		{"select", "props", `{"at":"a0","name":"Trạng thái","type":"select","options":[{"id":"o1","name":"Mới","color":"blue"}]}`, true},
		{"select dup option", "props", `{"at":"a0","name":"S","type":"select","options":[{"id":"o1","name":"A","color":"blue"},{"id":"o1","name":"B","color":"blue"}]}`, false},
		{"select bad colour", "props", `{"at":"a0","name":"S","type":"select","options":[{"id":"o1","name":"A","color":"#f00"}]}`, false},
		{"options on text", "props", `{"at":"a0","name":"S","type":"text","options":[]}`, false},
		{"relation", "props", `{"at":"a0","name":"Dự án","type":"relation","target":"` + target + `"}`, true},
		{"relation no target", "props", `{"at":"a0","name":"Dự án","type":"relation"}`, false},
		{"target on text", "props", `{"at":"a0","name":"A","type":"text","target":"` + target + `"}`, false},
		{"rollup", "props", `{"at":"a0","name":"Tổng","type":"rollup","rollup":{"rel":"p1","prop":"p2","fn":"sum"}}`, true},
		{"rollup bad fn", "props", `{"at":"a0","name":"Tổng","type":"rollup","rollup":{"rel":"p1","prop":"p2","fn":"median"}}`, false},
		{"rollup missing", "props", `{"at":"a0","name":"Tổng","type":"rollup"}`, false},
		{"row", "rows", `{"at":"a0","title":"Việc 1","p1":"chữ","p2":3.5,"p3":["o1","o2"],"p4":[3,4],"p5":1,"p6":"2026-12-20"}`, true},
		{"row empty title", "rows", `{"at":"a0","title":""}`, true},
		{"row long title", "rows", `{"at":"a0","title":"` + strings.Repeat("x", MaxTitleRunes+1) + `"}`, false},
		{"row long text", "rows", `{"at":"a0","p1":"` + strings.Repeat("x", MaxTextRunes+1) + `"}`, false},
		{"row bad key", "rows", `{"at":"a0","bad key":1}`, false},
		{"row object value", "rows", `{"at":"a0","p1":{"x":1}}`, false},
		{"row mixed list", "rows", `{"at":"a0","p1":["a",1]}`, false},
		{"row empty list", "rows", `{"at":"a0","p1":[]}`, false},
		{"row person zero", "rows", `{"at":"a0","p1":[0]}`, false},
		{"row bool", "rows", `{"at":"a0","p1":true}`, false},
		{"row null", "rows", `{"at":"a0","p1":null}`, false},
		{"view", "views", `{"at":"a0","name":"Bảng","type":"board","group":"p1","filters":[{"prop":"title","op":"contains","val":"x"}],"sorts":[{"prop":"p2","dir":"desc"}],"props":["title","p2"]}`, true},
		{"view bad type", "views", `{"at":"a0","name":"Bảng","type":"gantt"}`, false},
		{"view timeline", "views", `{"at":"a0","name":"Tiến độ","type":"timeline","date":"p1","end":"p2","deps":"p3"}`, true},
		{"view timeline bad end", "views", `{"at":"a0","name":"Tiến độ","type":"timeline","end":"a b"}`, false},
		{"view timeline bad deps", "views", `{"at":"a0","name":"Tiến độ","type":"timeline","deps":["p3"]}`, false},
		{"view bad op", "views", `{"at":"a0","name":"B","type":"table","filters":[{"prop":"p1","op":"like"}]}`, false},
		{"view bad dir", "views", `{"at":"a0","name":"B","type":"table","sorts":[{"prop":"p1","dir":"up"}]}`, false},
		{"body", "body", `{"row":"r1","at":"a0","type":"paragraph","runs":[{"t":"xin chào","b":1}]}`, true},
		{"body no row", "body", `{"at":"a0","type":"paragraph"}`, false},
		{"body suggestion", "body", `{"row":"r1","at":"a0","type":"paragraph","runs":[{"t":"x","s":"s1","k":"+","u":3,"n":"An","w":1}]}`, false},
		{"body task person", "body", `{"row":"r1","at":"a0","type":"check","who":3}`, false},
		{"body task day", "body", `{"row":"r1","at":"a0","type":"check","due":"2026-12-31"}`, false},
		{"body poll", "body", `{"row":"r1","at":"a0","type":"quote","poll":{"q":"Ăn gì?","choices":[{"id":"c1","t":"Phở"},{"id":"c2","t":"Bún"}]}}`, false},
		{"body bad type", "body", `{"row":"r1","at":"a0","type":"video"}`, false},
		{"comment", "comments", `{"row":"r1","text":"ok","by":"An","uid":3,"at":1}`, true},
		{"comment no row", "comments", `{"text":"ok","by":"An","uid":3,"at":1}`, false},
		{"other coll", "cells", `{}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, "x1", obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestStampComments(t *testing.T) {
	a := live.Author{ID: 7, Name: "An"}
	out, err := Stamp(a, live.Op{Op: "set", Coll: "comments", ID: "c1"}, nil, obj(t, `{"row":"r1","text":"hi"}`), time.Unix(100, 0))
	if err != nil || string(out["by"]) != `"An"` || string(out["uid"]) != "7" || string(out["at"]) != "100" {
		t.Fatalf("stamp = %v %v", out, err)
	}
	if err := Validate("comments", "c1", out); err != nil {
		t.Fatal(err)
	}
}

func TestGuardChecksPeopleInRowValues(t *testing.T) {
	asked := []int64{}
	canView := func(uid int64) (bool, error) { asked = append(asked, uid); return uid != 9, nil }
	ok := []live.Op{{Op: "set", Coll: "rows", ID: "r1", Data: json.RawMessage(`{"at":"a0","p1":[3],"p2":["o1"],"p3":2}`)},
		{Op: "patch", Coll: "rows", ID: "r2", Fields: map[string]json.RawMessage{"p1": json.RawMessage(`[4]`)}}}
	if err := Guard(ok, canView); err != nil || !slices.Equal(asked, []int64{3, 4}) {
		t.Fatalf("guard = %v asked %v", err, asked)
	}
	bad := []live.Op{{Op: "patch", Coll: "rows", ID: "r3", Fields: map[string]json.RawMessage{"p1": json.RawMessage(`[3,9]`)}}}
	var refused *live.RefusedError
	if err := Guard(bad, canView); !errors.As(err, &refused) || refused.IDs[0] != "r3" {
		t.Fatalf("guard = %v, want refused r3", err)
	}
}

func TestTargetsListRelationPages(t *testing.T) {
	ops := []live.Op{
		{Op: "set", Coll: "props", ID: "p1", Data: json.RawMessage(`{"at":"a0","name":"A","type":"relation","target":"` + target + `"}`)},
		{Op: "patch", Coll: "props", ID: "p2", Fields: map[string]json.RawMessage{"target": json.RawMessage(`"` + target + `"`)}},
		{Op: "set", Coll: "props", ID: "p3", Data: json.RawMessage(`{"at":"a0","name":"B","type":"text"}`)},
		{Op: "set", Coll: "rows", ID: "r1", Data: json.RawMessage(`{"at":"a0","target":"x"}`)},
	}
	if got := Targets(ops); !slices.Equal(got, []string{target, target}) {
		t.Fatalf("targets = %v", got)
	}
}

func projects() []live.Record {
	return []live.Record{
		rec("props", "cost", `{"at":"a0","name":"Chi phí","type":"number"}`),
		rec("rows", "x1", `{"at":"a0","title":"Web","cost":10}`),
		rec("rows", "x2", `{"at":"a1","title":"App","cost":30}`),
		rec("rows", "x3", `{"at":"a2","title":"Khác","cost":"nhiều"}`),
	}
}

func tasksDB() []live.Record {
	return []live.Record{
		rec("props", "st", `{"at":"a0","name":"Trạng thái","type":"select","options":[{"id":"o1","name":"Mới","color":"blue"},{"id":"o2","name":"Xong","color":"green"}]}`),
		rec("props", "who", `{"at":"a1","name":"Người","type":"person"}`),
		rec("props", "pr", `{"at":"a2","name":"Dự án","type":"relation","target":"`+target+`"}`),
		rec("props", "sum", `{"at":"a3","name":"Tổng chi","type":"rollup","rollup":{"rel":"pr","prop":"cost","fn":"sum"}}`),
		rec("props", "avg", `{"at":"a4","name":"TB","type":"rollup","rollup":{"rel":"pr","prop":"cost","fn":"avg"}}`),
		rec("props", "n", `{"at":"a5","name":"Số dự án","type":"rollup","rollup":{"rel":"pr","prop":"cost","fn":"count"}}`),
		rec("props", "ok", `{"at":"a6","name":"Xong","type":"checkbox"}`),
		rec("props", "note", `{"at":"a7","name":"Ghi chú","type":"text"}`),
		rec("rows", "r2", `{"at":"a1","title":"Thứ hai","st":"o2","pr":["x1","x2","x3","gone"],"ok":1}`),
		rec("rows", "r1", `{"at":"a0","title":"Đầu tiên","st":"o1","who":[3],"note":"=SUM(A1)"}`),
		rec("body", "b1", `{"row":"r1","at":"a0","type":"paragraph","runs":[{"t":"thân bài"}]}`),
		rec("body", "b9", `{"row":"gone","at":"a0","type":"paragraph","runs":[{"t":"mồ côi"}]}`),
	}
}

func resolver(allowed bool) Resolver {
	return func(id string) ([]live.Record, error) {
		if id != target || !allowed {
			return nil, errors.New("no")
		}
		return projects(), nil
	}
}

func TestTableResolvesRelationsAndRollups(t *testing.T) {
	d := Load(tasksDB())
	if got := len(d.Rows()); got != 2 || d.Rows()[0].ID != "r1" {
		t.Fatalf("rows = %+v", d.Rows())
	}
	names := func(uid int64) string { return fmt.Sprint("U", uid) }
	head, rows := d.Table(resolver(true), names)
	if want := []string{"Tên", "Trạng thái", "Người", "Dự án", "Tổng chi", "TB", "Số dự án", "Xong", "Ghi chú"}; !slices.Equal(head, want) {
		t.Fatalf("head = %v", head)
	}
	text := func(r []Cell) []string {
		out := []string{}
		for _, c := range r {
			out = append(out, c.Text)
		}
		return out
	}
	if got := text(rows[0]); !slices.Equal(got, []string{"Đầu tiên", "Mới", "U3", "", "0", "", "0", "Không", "=SUM(A1)"}) {
		t.Errorf("row 1 = %q", got)
	}
	if got := text(rows[1]); !slices.Equal(got, []string{"Thứ hai", "Xong", "", "Web, App, Khác", "40", "20", "3", "Có", ""}) {
		t.Errorf("row 2 = %q", got)
	}
	if rows[1][4].Num == nil || *rows[1][4].Num != 40 {
		t.Errorf("sum is not a number: %+v", rows[1][4])
	}
	_, hidden := d.Table(resolver(false), names)
	if got := text(hidden[1]); got[3] != NoAccess || got[4] != NoAccess || got[6] != NoAccess {
		t.Errorf("no access row = %q", got)
	}
}

func TestRollupEmptyAndMinMax(t *testing.T) {
	cases := []struct {
		fn   string
		vals []float64
		n    int
		want string
	}{
		{"count", nil, 0, "0"}, {"sum", nil, 0, "0"}, {"avg", nil, 0, ""}, {"min", nil, 2, ""},
		{"min", []float64{3, -1, 2}, 3, "-1"}, {"max", []float64{3, -1, 2}, 3, "3"}, {"avg", []float64{1, 2}, 2, "1.5"},
	}
	for _, c := range cases {
		v, ok := rollup(c.fn, c.vals, c.n)
		got := ""
		if ok {
			got = fmt.Sprint(v)
		}
		if got != c.want {
			t.Errorf("%s %v = %q, want %q", c.fn, c.vals, got, c.want)
		}
	}
}

func TestTextHasTitlesTextPropsAndBodies(t *testing.T) {
	got := Text(tasksDB())
	for _, want := range []string{"Đầu tiên", "Thứ hai", "=SUM(A1)", "thân bài"} {
		if !strings.Contains(got, want) {
			t.Errorf("text %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "mồ côi") || strings.Contains(got, "o1") {
		t.Errorf("text %q has orphans or option ids", got)
	}
}

func TestParseSeed(t *testing.T) {
	ops, err := ParseSeed([]byte(`{"props":[{"name":"Trạng thái","type":"select","options":["Mới","Xong"]},{"name":"Hạn","type":"date"},{"name":"Điểm","type":"number"}],
		"rows":[{"title":"Một","values":{"Trạng thái":"Xong","Hạn":"2026-12-20","Điểm":5}}],"views":[{"name":"Theo trạng thái","type":"board","group":"Trạng thái"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var recs []live.Record
	for _, o := range ops {
		if err := Validate(o.Coll, o.ID, obj(t, string(o.Data))); err != nil {
			t.Fatalf("%s/%s invalid: %v", o.Coll, o.ID, err)
		}
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
	}
	d := Load(recs)
	head, rows := d.Table(resolver(true), nil)
	if !slices.Equal(head, []string{"Tên", "Trạng thái", "Hạn", "Điểm"}) || len(rows) != 1 || rows[0][1].Text != "Xong" || rows[0][3].Text != "5" {
		t.Fatalf("seeded = %v %+v", head, rows)
	}
	views := d.Views()
	if len(views) != 2 || views[0].Type != "table" || views[1].Type != "board" || views[1].Group == "" {
		t.Fatalf("views = %+v", views)
	}
	empty, err := ParseSeed(nil)
	if err != nil || len(empty) != 1 || empty[0].Coll != "views" {
		t.Fatalf("empty seed = %v %v", empty, err)
	}
	if _, err := ParseSeed([]byte(`{`)); err != nil {
		t.Fatalf("broken seed should fall back: %v", err)
	}
}

func TestCheckRefusesDependencyCycles(t *testing.T) {
	recs := map[string][]live.Record{
		"views": {{ID: "v1", Data: json.RawMessage(`{"type":"timeline","deps":"after"}`)}},
		"rows":  {{ID: "a", Data: json.RawMessage(`{"after":["b"]}`)}, {ID: "b", Data: json.RawMessage(`{"after":["c"],"other":["a"]}`)}, {ID: "c", Data: json.RawMessage(`{"title":"C"}`)}},
	}
	reads := 0
	check := func(ops ...live.Op) error {
		reads = 0
		return CheckDeps(func(coll string) ([]live.Record, error) { reads++; return recs[coll], nil }, ops)
	}
	rowOp := live.Op{Op: "patch", Coll: "rows", ID: "c", Fields: map[string]json.RawMessage{"after": json.RawMessage(`["a"]`)}}
	if err := check(rowOp); err != nil {
		t.Fatalf("a chain is not a cycle: %v", err)
	}
	recs["rows"][2].Data = json.RawMessage(`{"after":["a"]}`)
	var refused *live.RefusedError
	if err := check(rowOp); !errors.As(err, &refused) {
		t.Errorf("cycle through a row = %v", err)
	}
	if err := check(live.Op{Op: "patch", Coll: "views", ID: "v1", Fields: map[string]json.RawMessage{"deps": json.RawMessage(`"after"`)}}); !errors.As(err, &refused) {
		t.Errorf("a view that turns a cycle into dependencies = %v", err)
	}
	if err := check(live.Op{Op: "patch", Coll: "rows", ID: "c", Fields: map[string]json.RawMessage{"title": json.RawMessage(`"x"`)}}); err != nil {
		t.Errorf("an edit of another field = %v", err)
	}
	if err := check(live.Op{Op: "set", Coll: "comments", ID: "m"}); err != nil || reads != 0 {
		t.Errorf("a comment read %d collections: %v", reads, err)
	}
	recs["rows"][2].Data = json.RawMessage(`{"after":["c"]}`)
	if err := check(rowOp); !errors.As(err, &refused) {
		t.Errorf("a row that depends on itself = %v", err)
	}
	if Kind.Check == nil {
		t.Error("the check is not wired")
	}
}

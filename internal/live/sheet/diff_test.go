package sheet

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"teampages/internal/live"
)

func diffBase(cells map[string]string, extra ...live.Record) []live.Record {
	recs := []live.Record{
		rec("meta", "sheet", `{"tabs":["t1","t2"]}`),
		rec("tabs", "t1", `{"name":"Chi phí"}`),
		rec("cols", "ca", `{"tab":"t1","at":"a"}`),
		rec("cols", "cb", `{"tab":"t1","at":"b"}`),
	}
	for _, r := range []string{"r1", "r2", "r3"} {
		var parts []string
		for _, c := range []string{"ca", "cb"} {
			if v, ok := cells[r+c]; ok {
				parts = append(parts, fmt.Sprintf(`%q:{"in":%s}`, c, v))
			}
		}
		parts = append(parts, `"tab":"t1"`, fmt.Sprintf(`"at":%q`, r))
		recs = append(recs, rec("rows", r, "{"+strings.Join(parts, ",")+"}"))
	}
	return append(recs, extra...)
}

func TestDiffCells(t *testing.T) {
	g := Load(diffBase(nil))
	formula, err := ToIDForm(g, "t1", "=A1*2")
	if err != nil {
		t.Fatal(err)
	}
	before := diffBase(map[string]string{"r1ca": `1`, "r1cb": `"Tiền điện"`, "r2ca": `0`, "r3ca": `"xoá"`})
	after := diffBase(map[string]string{"r1ca": `1`, "r1cb": `"Tiền nước"`, "r2ca": fmt.Sprintf("%q", formula), "r2cb": `true`},
		rec("tabs", "t2", `{"name":"Mới"}`))
	got := Diff(before, after)
	want := Changes{
		Tabs: []TabChange{{Name: "Mới", Status: "added"}},
		Cells: []CellChange{
			{Tab: "Chi phí", A1: "B1", Before: "Tiền điện", After: "Tiền nước"},
			{Tab: "Chi phí", A1: "A2", Before: float64(0), After: "=A1*2"},
			{Tab: "Chi phí", A1: "B2", After: true},
			{Tab: "Chi phí", A1: "A3", Before: "xoá"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDiffTabsRenamedRemovedAndGoneRows(t *testing.T) {
	before := diffBase(map[string]string{"r2ca": `5`}, rec("tabs", "t2", `{"name":"Cũ"}`))
	after := diffBase(nil, rec("tabs", "t2", `{"name":"Cũ","gone":1}`))
	after[1] = rec("tabs", "t1", `{"name":"Chi tiêu"}`)
	after[5] = rec("rows", "r2", `{"tab":"t1","at":"r2","gone":1,"ca":{"in":5}}`)
	got := Diff(before, after)
	want := Changes{
		Tabs:  []TabChange{{Name: "Chi tiêu", Status: "renamed", Before: "Chi phí"}, {Name: "Cũ", Status: "removed"}},
		Cells: []CellChange{{Tab: "Chi tiêu", A1: "A2", Before: float64(5)}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDiffCellsCap(t *testing.T) {
	recs := []live.Record{rec("meta", "sheet", `{"tabs":["t1"]}`), rec("tabs", "t1", `{"name":"S"}`), rec("cols", "c", `{"tab":"t1","at":"a"}`)}
	for i := range MaxDiffCells + 5 {
		recs = append(recs, rec("rows", fmt.Sprint("r", i), fmt.Sprintf(`{"tab":"t1","at":"%06d","c":{"in":%d}}`, i, i)))
	}
	got := Diff(nil, recs)
	if len(got.Cells) != MaxDiffCells || !got.Truncated || got.Cells[0].A1 != "A1" {
		t.Fatalf("cells %d truncated %v first %+v", len(got.Cells), got.Truncated, got.Cells[0])
	}
}

package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/live/sheet"
)

func TestSheetWriteObjects(t *testing.T) {
	e := newEnv(t)
	_, edKey, vKey, id := sheetPage(t, e)
	es, vs := e.session(t, edKey), e.session(t, vKey)
	write(t, es, id,
		sheet.A1Op{Set: "A1", Inputs: [][]any{{"Tên", "Điểm"}, {"An", 5}, {"Bình", 9}, {"Chi", 7}}},
		sheet.A1Op{Chart: &sheet.ChartSpec{Type: "line", Range: "A1:B4", Title: "Điểm"}},
		sheet.A1Op{Validation: &sheet.ListSpec{Range: "C2:C4", List: []string{"Đạt", "Chưa đạt"}}},
		sheet.A1Op{CondFormat: &sheet.CondSpec{Range: "B2:B4", Rule: "between", Value: 6, Value2: 8, Style: "orange"}},
		sheet.A1Op{Sort: &sheet.SortSpec{Range: "A2:B4", By: "B", Desc: true}},
	)
	rd := read(t, vs, SheetReadIn{ID: id})
	if cells := cellMap(rd); cells["A2"].Value != "Bình" || cells["A4"].Value != "An" {
		t.Fatalf("sorted cells = %+v", rd.Cells)
	}
	kinds := map[string]sheet.ObjectOut{}
	for _, o := range rd.Objects {
		kinds[o.Kind] = o
	}
	if c := kinds["chart"]; c.Type != "line" || c.Range != "A1:B4" || c.At != "D1" {
		t.Fatalf("chart = %+v", c)
	}
	if v := kinds["validation"]; v.Range != "C2:C4" || len(v.List) != 2 {
		t.Fatalf("validation = %+v", v)
	}
	if f := kinds["cond_format"]; f.Rule != "between" || f.Value != 6.0 || f.Value2 != 8.0 || f.Style != "orange" {
		t.Fatalf("cond format = %+v", f)
	}
	write(t, es, id, sheet.A1Op{DeleteObject: kinds["chart"].ID})
	for _, o := range read(t, vs, SheetReadIn{ID: id}).Objects {
		if o.Kind == "chart" {
			t.Fatalf("chart still listed: %+v", o)
		}
	}
	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{Chart: &sheet.ChartSpec{Type: "radar", Range: "A1:B4"}}}}, nil); !strings.Contains(msg, "bar, line, pie") {
		t.Fatalf("bad chart = %q", msg)
	}
}

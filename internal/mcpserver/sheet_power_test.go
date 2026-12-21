package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestSheetProtectionNamesPivots(t *testing.T) {
	e := newEnv(t)
	oKey, edKey, vKey, id := sheetPage(t, e)
	own, es, vs := e.session(t, oKey), e.session(t, edKey), e.session(t, vKey)
	owner, err := e.store.UserByEmail(context.Background(), "a@example.com")
	if err != nil {
		t.Fatal(err)
	}
	trusted, tKey := e.user(t, "trusted@example.com")
	if err := e.pages.SetShare(context.Background(), owner, id, "trusted@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	ts := e.session(t, tKey)

	write(t, own, id,
		sheet.A1Op{Set: "A1", Inputs: [][]any{{"Khu", "Loại", "Số"}, {"Bắc", "a", 10}, {"Nam", "a", 20}, {"Bắc", "b", 30}}},
		sheet.A1Op{Protect: &sheet.ProtectSpec{Range: "A1:C4", Members: []int64{trusted.ID}}},
		sheet.A1Op{Name: &sheet.NameSpec{Name: "Số_liệu", Range: "C2:C4"}},
		sheet.A1Op{Set: "E1", Input: "=SUM(Số_liệu)"},
		sheet.A1Op{Pivot: &sheet.PivotSpec{Range: "A1:C4", At: "G1", Rows: []string{"A"}, Values: []sheet.PivotValSpec{{Col: "C", Fn: "sum"}}}},
	)

	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{Set: "B2", Input: "x"}}}, nil); !strings.Contains(msg, "bảo vệ") {
		t.Fatalf("editor wrote a protected cell: %q", msg)
	}
	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{DeleteRows: &sheet.Span{At: 3}}}}, nil); !strings.Contains(msg, "bảo vệ") {
		t.Fatalf("editor deleted a protected row: %q", msg)
	}
	write(t, es, id, sheet.A1Op{Set: "D2", Input: "ngoài vùng"})
	write(t, ts, id, sheet.A1Op{Set: "C2", Input: 15})
	write(t, own, id, sheet.A1Op{Set: "C3", Input: 25})

	rd := read(t, vs, SheetReadIn{ID: id})
	cells := cellMap(rd)
	if cells["B2"].Value != "a" || cells["D2"].Value != "ngoài vùng" || cells["E1"].Value != 70.0 {
		t.Fatalf("cells = %+v", rd.Cells)
	}
	kinds := map[string]sheet.ObjectOut{}
	for _, o := range rd.Objects {
		kinds[o.Kind] = o
	}
	if p := kinds["protection"]; p.Range != "A1:C4" || len(p.Members) != 1 || p.Members[0] != trusted.ID {
		t.Fatalf("protection = %+v", p)
	}
	if n := kinds["name"]; n.Name != "Số_liệu" || n.Range != "C2:C4" {
		t.Fatalf("name = %+v", n)
	}
	pv := kinds["pivot"]
	if pv.At != "G1" || len(pv.PivotRows) != 1 || pv.PivotRows[0] != "A" || len(pv.Table) != 4 {
		t.Fatalf("pivot = %+v", pv)
	}
	if pv.Table[1][0] != "Bắc" || pv.Table[0][1] != "Tổng Số" || pv.Table[1][1] != 45.0 || pv.Table[2][1] != 25.0 || pv.Table[3][1] != 70.0 {
		t.Fatalf("pivot table = %v", pv.Table)
	}

	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{DeleteObject: kinds["protection"].ID}}}, nil); !strings.Contains(msg, "chủ") {
		t.Fatalf("editor removed a protection: %q", msg)
	}
	write(t, es, id, sheet.A1Op{Name: &sheet.NameSpec{Name: "Số_liệu", Rename: "Tiền"}})
	if v := cellMap(read(t, vs, SheetReadIn{ID: id}))["E1"].Value; v != "#NAME?" {
		t.Fatalf("formula after rename = %v", v)
	}
	write(t, own, id, sheet.A1Op{DeleteObject: kinds["protection"].ID})
	write(t, es, id, sheet.A1Op{Set: "B2", Input: "x"})
}

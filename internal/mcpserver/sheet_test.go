package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const sheetShell = `<link rel="stylesheet" href="_rt/sheet@1.css"><script src="_rt/live@1.js" defer></script>` +
	`<script src="_rt/sheet-engine@1.js" defer></script><script src="_rt/sheet-edit@1.js" defer></script><script src="_rt/sheet-extras@1.js" defer></script><script src="_rt/sheet@1.js" defer></script><div id="sheet"></div>`

// sheetPage publishes a sheet page shared with an editor and a viewer; extra files go beside index.html.
func sheetPage(t *testing.T, e *env, extra ...FileIn) (oKey, edKey, vKey, id string) {
	t.Helper()
	owner, oKey := e.user(t, "a@example.com")
	_, edKey = e.user(t, "editor@example.com")
	_, vKey = e.user(t, "viewer@example.com")
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Chi tiêu", Files: append([]FileIn{{Path: "index.html", Content: sheetShell}}, extra...)}, &pub)
	ctx := context.Background()
	for email, role := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.pages.SetShare(ctx, owner, pub.ID, email, role); err != nil {
			t.Fatal(err)
		}
	}
	return oKey, edKey, vKey, pub.ID
}

func cellMap(out SheetReadOut) map[string]sheet.CellOut {
	m := map[string]sheet.CellOut{}
	for _, c := range out.Cells {
		m[c.A1] = c
	}
	return m
}

func write(t *testing.T, cs *mcp.ClientSession, id string, ops ...sheet.A1Op) int64 {
	t.Helper()
	var out SheetWriteOut
	mustCall(t, cs, "sheet_write", SheetWriteIn{ID: id, Ops: ops}, &out)
	return out.Seq
}

func read(t *testing.T, cs *mcp.ClientSession, in SheetReadIn) SheetReadOut {
	t.Helper()
	var out SheetReadOut
	mustCall(t, cs, "sheet_read", in, &out)
	return out
}

func TestSheetWriteA1(t *testing.T) {
	e := newEnv(t)
	_, edKey, vKey, id := sheetPage(t, e)
	vs, es := e.session(t, vKey), e.session(t, edKey)

	// The first read seeds the default sheet.
	rd := read(t, vs, SheetReadIn{ID: id})
	if rd.Seq != 1 || rd.Title != "Chi tiêu" || len(rd.Tabs) != 1 || rd.Tabs[0] != (sheet.TabInfo{Name: "Trang tính 1", Rows: 50, Cols: 26}) ||
		rd.Tab != "Trang tính 1" || len(rd.Cells) != 0 || rd.EditorsOnline == nil {
		t.Fatalf("first read = %+v", rd)
	}
	if msg := call(t, vs, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{Set: "A1", Input: 1}}}, nil); !strings.Contains(msg, "forbidden") {
		t.Fatalf("viewer sheet_write = %q", msg)
	}

	// A write reaches open streams under the editor's name.
	c := live.NewClient(live.Author{ID: 99, Name: "x"}, true, false)
	defer e.hub.Subscribe(id, c)()
	seq := write(t, es, id,
		sheet.A1Op{Set: "A1:B1", Inputs: [][]any{{"Món", "Tiền"}}},
		sheet.A1Op{Set: "A2", Inputs: [][]any{{"Táo", 1500}, {"Cam", "2.500"}}},
		sheet.A1Op{Set: "B4", Input: "=SUM(B2:B3)", Fmt: map[string]any{"k": "cur", "cur": "VND"}},
		sheet.A1Op{Format: "B2:B3", Fmt: map[string]any{"k": "num", "d": 0}},
	)
	if seq != 2 {
		t.Fatalf("seq = %d", seq)
	}
	select {
	case ev := <-c.Events():
		if ev.Name != "batch" || !strings.Contains(string(ev.Data), "editor@example.com") || !strings.Contains(string(ev.Data), "Táo") {
			t.Fatalf("event %s %s", ev.Name, ev.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no batch event")
	}
	cells := cellMap(read(t, es, SheetReadIn{ID: id}))
	if b4 := cells["B4"]; b4.Input != "=SUM(B2:B3)" || b4.Value != 4000.0 || b4.Fmt["cur"] != "VND" {
		t.Fatalf("B4 = %+v", b4)
	}
	if b3 := cells["B3"]; b3.Input != 2500.0 || b3.Fmt["k"] != "num" {
		t.Fatalf("B3 = %+v", b3)
	}

	// Rows and columns move; formulas follow their cells.
	write(t, es, id, sheet.A1Op{InsertRows: &sheet.Span{At: 2, Count: 1}}, sheet.A1Op{InsertCols: &sheet.Span{At: 1}})
	rd = read(t, es, SheetReadIn{ID: id})
	cells = cellMap(rd)
	if cells["C5"].Input != "=SUM(C3:C4)" || cells["B3"].Input != "Táo" || rd.Tabs[0].Rows != 51 || rd.Tabs[0].Cols != 27 {
		t.Fatalf("after insert: %+v", rd)
	}
	write(t, es, id, sheet.A1Op{DeleteRows: &sheet.Span{At: 2}}, sheet.A1Op{DeleteCols: &sheet.Span{At: 1}}, sheet.A1Op{Clear: "A2:A3"})
	cells = cellMap(read(t, es, SheetReadIn{ID: id}))
	if cells["B4"].Input != "=SUM(B2:B3)" || cells["A2"].Input != nil || cells["B2"].Value != 1500.0 {
		t.Fatalf("after delete and clear: %+v", cells)
	}

	// Tabs, cross-tab formulas, and growth past the extent.
	write(t, es, id, sheet.A1Op{AddTab: "Tổng"}, sheet.A1Op{Tab: "Tổng", Set: "C70", Input: "='Trang tính 1'!B4*2"},
		sheet.A1Op{RenameTab: []string{"Tổng", "T"}})
	rd = read(t, es, SheetReadIn{ID: id, Tab: "t", Range: "C70"})
	if len(rd.Tabs) != 2 || rd.Tabs[1] != (sheet.TabInfo{Name: "T", Rows: 70, Cols: 26}) || rd.Range != "C70:C70" ||
		len(rd.Cells) != 1 || rd.Cells[0].Input != "='Trang tính 1'!B4*2" || rd.Cells[0].Value != 8000.0 {
		t.Fatalf("tab read = %+v", rd)
	}
	write(t, es, id, sheet.A1Op{DeleteTab: "T"})
	if rd = read(t, es, SheetReadIn{ID: id}); len(rd.Tabs) != 1 {
		t.Fatalf("after delete_tab: %+v", rd.Tabs)
	}

	// Refusals say what is wrong in Vietnamese and change nothing.
	for _, bad := range []struct {
		op   sheet.A1Op
		want string
	}{
		{sheet.A1Op{DeleteTab: "Trang tính 1"}, "cuối cùng"},
		{sheet.A1Op{Set: "A1", Input: "='Không có'!A1"}, `"Không có"`},
		{sheet.A1Op{Tab: "Không có", Set: "A1", Input: 1}, `"Không có"`},
		{sheet.A1Op{Set: "A1", Input: "=SUM("}, "công thức"},
	} {
		if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{bad.op}}, nil); !strings.Contains(msg, bad.want) {
			t.Errorf("%+v: error %q, want %q", bad.op, msg, bad.want)
		}
	}
	// if_seq refuses a write over newer changes.
	old := int64(1)
	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, IfSeq: &old, Ops: []sheet.A1Op{{Set: "A1", Input: 1}}}, nil); !strings.Contains(msg, "conflict") {
		t.Fatalf("stale if_seq = %q", msg)
	}
	cur := read(t, es, SheetReadIn{ID: id}).Seq
	var out SheetWriteOut
	mustCall(t, es, "sheet_write", SheetWriteIn{ID: id, IfSeq: &cur, Ops: []sheet.A1Op{{Set: "A1", Input: 1}}}, &out)
	if out.Seq != cur+1 {
		t.Fatalf("seq %d after %d", out.Seq, cur)
	}
}

func TestSheetReadValues(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := sheetPage(t, e)
	es := e.session(t, edKey)
	write(t, es, id, sheet.A1Op{Set: "A1", Inputs: [][]any{
		{2.675, "=ROUND(A1,2)", "=A1/0", "=IF(A1>2,\"lớn\",\"nhỏ\")"},
		{"'=x", "=LEN(A2)", true, "=AND(C2,A1>1)"},
		{nil, "=C1", "=SUM(A1:A3)", "=TEXT(1234567.891,\"#,##0.00\")"},
	}})
	rd := read(t, es, SheetReadIn{ID: id})
	if rd.Range != "A1:D3" || rd.Truncated {
		t.Fatalf("range %q truncated %v", rd.Range, rd.Truncated)
	}
	want := map[string]any{"A1": 2.675, "B1": 2.68, "C1": "#DIV/0!", "D1": "lớn", "A2": "=x", "B2": 2.0, "C2": true, "D2": true,
		"B3": "#DIV/0!", "C3": 2.675, "D3": "1.234.567,89"}
	cells := cellMap(rd)
	for a1, v := range want {
		if cells[a1].Value != v {
			t.Errorf("%s = %#v, want %#v", a1, cells[a1].Value, v)
		}
	}
	if !cells["C1"].Error || !cells["B3"].Error || cells["D1"].Error {
		t.Errorf("error flags C1 %v B3 %v D1 %v", cells["C1"].Error, cells["B3"].Error, cells["D1"].Error)
	}
	if _, ok := cells["A3"]; ok || len(cells) != len(want) {
		t.Errorf("cells = %v", cells)
	}
	// A large used range is capped at 5,000 cells.
	write(t, es, id, sheet.A1Op{Set: "Z300", Input: 1})
	rd = read(t, es, SheetReadIn{ID: id})
	if !rd.Truncated || rd.Range != fmt.Sprintf("A1:Z%d", 5000/26) {
		t.Fatalf("big read: range %q truncated %v", rd.Range, rd.Truncated)
	}
	if msg := call(t, es, "sheet_read", SheetReadIn{ID: id, Tab: "Không có"}, nil); !strings.Contains(msg, "Không có") {
		t.Fatalf("unknown tab read = %q", msg)
	}
}

func TestSheetWriteTooBig(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := sheetPage(t, e)
	es := e.session(t, edKey)
	for _, op := range []sheet.A1Op{
		{Format: "A1:A2001", Fmt: map[string]any{"k": "num"}},
		{Set: "A9999999", Input: 1},
	} {
		if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{op}}, nil); !strings.Contains(msg, "Quá nhiều thay đổi trong một lần — hãy chia nhỏ") {
			t.Errorf("%+v: %q", op, msg)
		}
	}
	row := make([]any, 26)
	for i := range row {
		row[i] = strings.Repeat("x", 9000)
	}
	if msg := call(t, es, "sheet_write", SheetWriteIn{ID: id, Ops: []sheet.A1Op{{Set: "A1:Z1", Inputs: [][]any{row}}}}, nil); !strings.Contains(msg, `Dòng quá lớn (giới hạn 200 KB): dòng 1, trang tính "Trang tính 1"`) {
		t.Errorf("big row: %q", msg)
	}
	if rd := read(t, es, SheetReadIn{ID: id}); rd.Seq != 1 || len(rd.Cells) != 0 {
		t.Fatalf("refused writes changed the sheet: %+v", rd)
	}
}

func TestSeedSheetJSON(t *testing.T) {
	e := newEnv(t)
	seed := `{"tabs":{"Doanh thu":[["Tháng","Tiền","='Ghi chú'!A1"],[1,100],[2,"200"],["Tổng","=SUM(B2:B3)"]],"Ghi chú":[["xin chào"]]}}`
	_, _, vKey, id := sheetPage(t, e, FileIn{Path: "sheet.json", Content: seed})
	rd := read(t, e.session(t, vKey), SheetReadIn{ID: id})
	names := []string{}
	for _, tb := range rd.Tabs {
		names = append(names, tb.Name)
	}
	if !slices.Equal(names, []string{"Doanh thu", "Ghi chú"}) || rd.Tabs[0].Rows != 50 || rd.Tabs[0].Cols != 26 {
		t.Fatalf("tabs = %+v", rd.Tabs)
	}
	if b4 := cellMap(rd)["B4"]; b4.Input != "=SUM(B2:B3)" || b4.Value != 300.0 {
		t.Fatalf("B4 = %+v", b4)
	}
	// A tab may reference one that comes later in the file.
	if c1 := cellMap(rd)["C1"]; c1.Input != "='Ghi chú'!A1" || c1.Value != "xin chào" {
		t.Fatalf("C1 = %+v", c1)
	}
	note := read(t, e.session(t, vKey), SheetReadIn{ID: id, Tab: "Ghi chú"})
	if len(note.Cells) != 1 || note.Cells[0].Value != "xin chào" {
		t.Fatalf("Ghi chú = %+v", note)
	}
}

func TestSheetToolsKnowTheKind(t *testing.T) {
	e := newEnv(t)
	oKey, _, _, sheetID := sheetPage(t, e)
	ow := e.session(t, oKey)
	if msg := call(t, ow, "board_read", BoardReadIn{ID: sheetID}, nil); !strings.Contains(msg, "sheet_read") {
		t.Errorf("board_read on a sheet = %q", msg)
	}
	var board PublishOut
	mustCall(t, ow, "publish", PublishIn{Title: "B", Files: site(`<script src="_rt/whiteboard@1.js" defer></script>`)}, &board)
	if msg := call(t, ow, "sheet_read", SheetReadIn{ID: board.ID}, nil); !strings.Contains(msg, "board_read") {
		t.Errorf("sheet_read on a board = %q", msg)
	}
	var plain PublishOut
	mustCall(t, ow, "publish", PublishIn{Title: "P", Files: site("x")}, &plain)
	if msg := call(t, ow, "sheet_write", SheetWriteIn{ID: plain.ID, Ops: []sheet.A1Op{{Set: "A1", Input: 1}}}, nil); !strings.Contains(msg, "_rt/sheet@1.js") {
		t.Errorf("sheet_write on a plain page = %q", msg)
	}
}

func TestPublishDescriptionMentionsSheets(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	res, err := e.session(t, key).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range res.Tools {
		if tl.Name != "publish" && tl.Name != "update" {
			continue
		}
		for _, want := range []string{"sheet_write", "sheet@1.js", "sheet@1.css", "live@1.js", "sheet-engine@1.js", "sheet-edit@1.js", "sheet-extras@1.js", `<div id="sheet"></div>`, "sheet.json", "XLOOKUP"} {
			if !strings.Contains(tl.Description, want) {
				t.Errorf("%s description lacks %q", tl.Name, want)
			}
		}
	}
	// The A1 op schema keeps optional fields optional.
	for _, tl := range res.Tools {
		if tl.Name == "sheet_write" {
			b, _ := json.Marshal(tl.InputSchema)
			if strings.Contains(string(b), `"required":["tab"`) {
				t.Errorf("sheet_write schema requires tab: %s", b)
			}
		}
	}
}

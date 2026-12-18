package sheet

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
)

func importInto(t *testing.T, recs []live.Record, file []byte) ([]live.Record, string) {
	t.Helper()
	build, err := Import(file)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	ops, name, err := build(recs, counter(fmt.Sprintf("i%d_", len(recs))))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	for _, o := range ops {
		var d map[string]json.RawMessage
		_ = json.Unmarshal(o.Data, &d)
		if err := Validate(o.Coll, o.ID, d); err != nil {
			t.Fatalf("op %s/%s refused: %v", o.Coll, o.ID, err)
		}
	}
	return apply(recs, ops), name
}

func TestImportXLSXRoundTrip(t *testing.T) {
	src := expandOK(t, nil,
		A1Op{RenameTab: []string{"Trang tính 1", "Thu chi"}},
		A1Op{AddTab: "Tab 2"},
		A1Op{Tab: "Tab 2", Set: "A1", Input: 5},
		A1Op{Set: "A1", Inputs: [][]any{
			{"Món", "Tiền", "Ghi chú"},
			{"Ăn", 120000.5, "'=không phải công thức"},
			{"Đi lại", 30000, "'1.500"},
			{"Tổng", "=SUM(B2:B3)", "='Tab 2'!A1*2"},
			{true, "=CONCAT(A2,\"-\",A3)", nil},
		}},
	)
	var buf bytes.Buffer
	if err := WriteXLSX(&buf, Load(src), time.Now()); err != nil {
		t.Fatal(err)
	}
	recs, first := importInto(t, expandOK(t, nil), buf.Bytes())
	g := Load(recs)
	var names []string
	for _, tb := range g.Tabs() {
		names = append(names, tb.Name)
	}
	if first != "Thu chi" || strings.Join(names, "|") != "Trang tính 1|Thu chi|Tab 2" {
		t.Fatalf("first = %q, tabs = %v", first, names)
	}
	for a1, want := range map[string]any{
		"A1": "Món", "B2": 120000.5, "C2": "'=không phải công thức", "C3": "'1.500", "B4": "=SUM(B2:B3)",
		"C4": "='Tab 2'!A1*2", "A5": true, "B5": "=CONCAT(A2,\"-\",A3)",
	} {
		if got := inputAt(t, g, "Thu chi", a1); got != want {
			t.Errorf("%s = %#v, want %#v", a1, got, want)
		}
	}
	vals := Eval(g, time.Now())
	tab, _ := g.TabByName("Thu chi")
	r, c, _ := g.Parse(tab.ID, "C4")
	if v := vals[CellKey{tab.ID, r, c}]; v.Kind != KindNum || v.Num != 10 {
		t.Errorf("C4 value = %+v", v)
	}

	recs, again := importInto(t, recs, buf.Bytes())
	if again != "Thu chi (2)" {
		t.Fatalf("second import named %q", again)
	}
	if got := inputAt(t, Load(recs), "Thu chi (2)", "C4"); got != "='Tab 2 (2)'!A1*2" {
		t.Errorf("second import C4 = %#v", got)
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImportXLSXHandMade(t *testing.T) {
	file := zipOf(t, map[string]string{
		"xl/workbook.xml": `<workbook xmlns="` + nsMain + `" xmlns:r="` + nsRel + `"><sheets>` +
			`<sheet name="Dữ liệu" sheetId="1" r:id="rId7"/><sheet name="a/b" sheetId="2" r:id="rId8"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId7" Type="x" Target="/xl/worksheets/s1.xml"/><Relationship Id="rId8" Type="x" Target="worksheets/s2.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<sst xmlns="` + nsMain + `"><si><t>Tên</t></si><si><r><t>Đậm</t></r><r><t> nhạt</t></r></si><si><t>12</t></si></sst>`,
		"xl/worksheets/s1.xml": `<worksheet xmlns="` + nsMain + `"><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c></row>` +
			`<row r="2"><c r="A2"><v>3</v></c><c r="B2"><f t="shared" ref="B2:B3" si="0">A2*2</f><v>6</v></c><c r="C2" t="inlineStr"><is><t>trong ô</t></is></c></row>` +
			`<row r="3"><c r="A3"><v>4</v></c><c r="B3"><f t="shared" si="0"/><v>8</v></c><c r="C3" t="b"><v>1</v></c><c r="D3" t="e"><v>#N/A</v></c></row>` +
			`<row r="4"><c r="A4" t="str"><f>_xlfn.CONCAT("x","y")</f><v>xy</v></c><c r="B4"><f>NOSUCHFN(1)</f><v>7</v></c></row>` +
			`<row r="900000"><c r="A900000"><v>1</v></c></row>` +
			`</sheetData></worksheet>`,
		"xl/worksheets/s2.xml": `<worksheet xmlns="` + nsMain + `"><sheetData><row r="1"><c r="ZZ1"><v>1</v></c></row></sheetData></worksheet>`,
	})
	recs, first := importInto(t, expandOK(t, nil), file)
	g := Load(recs)
	if first != "Dữ liệu" {
		t.Fatalf("first = %q", first)
	}
	for a1, want := range map[string]any{
		"A1": "Tên", "B1": "Đậm nhạt", "C1": "'12", "A2": 3.0, "B2": "=A2*2", "C2": "trong ô", "B3": 8.0, "C3": true,
		"D3": "#N/A", "A4": "=CONCAT(\"x\",\"y\")", "B4": 7.0,
	} {
		if got := inputAt(t, g, "Dữ liệu", a1); got != want {
			t.Errorf("%s = %#v, want %#v", a1, got, want)
		}
	}
	tab, _ := g.TabByName("Dữ liệu")
	if rows, _ := g.Extent(tab.ID); rows > importMaxRows {
		t.Errorf("rows %d beyond the cap", rows)
	}
	if _, ok := g.TabByName("a_b"); !ok {
		t.Errorf("sanitized second sheet missing: %+v", g.Tabs())
	}

	for _, bad := range [][]byte{[]byte("not a zip"), zipOf(t, map[string]string{"x.txt": "x"})} {
		if _, err := Import(bad); err == nil {
			t.Error("bad file accepted")
		}
	}
}

func TestImportRoute(t *testing.T) {
	e := newSheetEnv(t)
	e.write(t, A1Op{Set: "A1", Input: "x"})
	var buf bytes.Buffer
	src := expandOK(t, nil, A1Op{RenameTab: []string{"Trang tính 1", "Nhập"}}, A1Op{Set: "A1", Input: 42})
	if err := WriteXLSX(&buf, Load(src), time.Now()); err != nil {
		t.Fatal(err)
	}
	tok := content.SignLive([]byte("k"), content.LiveToken{PageID: e.page, UserID: e.owner.ID, Exp: time.Now().Add(time.Hour)})
	w := httptest.NewRecorder()
	e.srv.ServeLive(w, httptest.NewRequest(http.MethodPost, "/t/x/_live/import", bytes.NewReader(buf.Bytes())), tok, "import")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tab":"Nhập"`) {
		t.Fatalf("import = %d %s", w.Code, w.Body)
	}
	v, err := e.srv.View(context.Background(), e.owner.ID, e.page, Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got := inputAt(t, Load(v.Records), "Nhập", "A1"); got != 42.0 {
		t.Fatalf("imported A1 = %#v", got)
	}

	w = httptest.NewRecorder()
	e.srv.ServeLive(w, httptest.NewRequest(http.MethodPost, "/t/x/_live/import", strings.NewReader("junk")), tok, "import")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "xlsx") {
		t.Fatalf("junk import = %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	e.srv.ServeLive(w, httptest.NewRequest(http.MethodGet, "/t/x/_live/import", nil), tok, "import")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET import = %d", w.Code)
	}
}

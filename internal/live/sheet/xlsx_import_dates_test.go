package sheet

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fmtKindAt(t *testing.T, g *Grid, tabName, a1 string) string {
	t.Helper()
	tab, _ := g.TabByName(tabName)
	r, c, err := g.Parse(tab.ID, a1)
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]json.RawMessage
	_ = json.Unmarshal(g.raw[rkey{"rows", r}], &row)
	var cell cellRec
	_ = json.Unmarshal(row[c], &cell)
	if cell.Fmt == nil {
		return ""
	}
	return cell.Fmt.K
}

func TestImportXLSXDates(t *testing.T) {
	file := zipOf(t, map[string]string{
		"xl/workbook.xml": `<workbook xmlns="` + nsMain + `" xmlns:r="` + nsRel + `"><sheets><sheet name="Ngày" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="x" Target="worksheets/s1.xml"/></Relationships>`,
		"xl/styles.xml": `<styleSheet xmlns="` + nsMain + `"><numFmts count="4">` +
			`<numFmt numFmtId="164" formatCode="dd/mm/yyyy"/><numFmt numFmtId="165" formatCode="[Red]0.00"/>` +
			`<numFmt numFmtId="166" formatCode="&quot;ngày&quot; 0"/><numFmt numFmtId="167" formatCode="h:mm AM/PM"/></numFmts>` +
			`<cellXfs count="7"><xf numFmtId="0"/><xf numFmtId="164"/><xf numFmtId="14"/><xf numFmtId="4"/><xf numFmtId="165"/><xf numFmtId="166"/><xf numFmtId="167"/></cellXfs></styleSheet>`,
		"xl/sharedStrings.xml": `<sst xmlns="` + nsMain + `"><si><t>chữ</t></si></sst>`,
		"xl/worksheets/s1.xml": `<worksheet xmlns="` + nsMain + `"><sheetData>` +
			`<row r="1"><c r="A1" s="1"><v>46365</v></c><c r="B1" s="2"><v>46366</v></c><c r="C1" s="3"><v>2</v></c><c r="D1"><v>3</v></c></row>` +
			`<row r="2"><c r="A2" s="1" t="s"><v>0</v></c><c r="B2" s="4"><v>5</v></c><c r="C2" s="5"><v>6</v></c><c r="D2" s="6"><v>0.5</v></c><c r="E2" s="99"><v>7</v></c></row>` +
			`</sheetData></worksheet>`,
	})
	recs, _ := importInto(t, expandOK(t, nil), file)
	g := Load(recs)
	for a1, want := range map[string]string{"A1": "date", "B1": "date", "C1": "", "D1": "", "A2": "", "B2": "", "C2": "", "D2": "", "E2": ""} {
		if got := fmtKindAt(t, g, "Ngày", a1); got != want {
			t.Errorf("%s fmt = %q, want %q", a1, got, want)
		}
	}
	if got := inputAt(t, g, "Ngày", "A1"); got != 46365.0 {
		t.Errorf("A1 = %#v", got)
	}
}

func TestImportXLSXDateRoundTrip(t *testing.T) {
	src := expandOK(t, nil, A1Op{Set: "A1", Input: 46365.0, Fmt: map[string]any{"k": "date"}})
	var buf bytes.Buffer
	if err := WriteXLSX(&buf, Load(src), time.Now()); err != nil {
		t.Fatal(err)
	}
	recs, name := importInto(t, expandOK(t, nil), buf.Bytes())
	if got := fmtKindAt(t, Load(recs), name, "A1"); got != "date" {
		t.Errorf("round-tripped date fmt = %q", got)
	}
}

func TestImportXLSXCellBomb(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	add("xl/workbook.xml", `<workbook xmlns="`+nsMain+`" xmlns:r="`+nsRel+`"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	add("xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="x" Target="worksheets/s1.xml"/></Relationships>`)
	w, _ := zw.Create("xl/worksheets/s1.xml")
	_, _ = w.Write([]byte(`<worksheet xmlns="` + nsMain + `"><sheetData><row r="1">`))
	chunk := []byte(strings.Repeat("<c/>", 1<<14))
	for range 3_000_000 * 4 / len(chunk) {
		_, _ = w.Write(chunk)
	}
	_, _ = w.Write([]byte(`</row></sheetData></worksheet>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if buf.Len() > MaxImportBytes {
		t.Fatalf("bomb is %d bytes, over the upload cap", buf.Len())
	}
	start := time.Now()
	if _, err := Import(buf.Bytes()); err == nil {
		t.Fatal("a sheet with millions of cells was accepted")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("refusing the bomb took %v", d)
	}
}

func TestImportXLSXHugeTag(t *testing.T) {
	attrs := strings.Repeat(` a=""`, 1_000_000)
	const book, rels, sheet = "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/s1.xml"
	parts := func(huge string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range map[string]string{
			book:  `<workbook xmlns="` + nsMain + `" xmlns:r="` + nsRel + `"@><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`,
			rels:  `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"@><Relationship Id="rId1" Type="x" Target="worksheets/s1.xml"/></Relationships>`,
			sheet: `<worksheet xmlns="` + nsMain + `"><sheetData@><row r="1"><c><v>1</v></c></row></sheetData></worksheet>`,
		} {
			at := ""
			if name == huge {
				at = attrs
			}
			w, _ := zw.Create(name)
			_, _ = w.Write([]byte(strings.Replace(body, "@", at, 1)))
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	if _, err := Import(parts("")); err != nil {
		t.Fatalf("ordinary file: %v", err)
	}
	for _, huge := range []string{book, rels, sheet} {
		b := parts(huge)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Import(b)
		runtime.ReadMemStats(&after)
		if err == nil {
			t.Errorf("%s: accepted", huge)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 20 {
			t.Errorf("%s took %d MB", huge, mb)
		}
	}
}

func TestImportXLSXDeepNesting(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("xl/workbook.xml")
	_, _ = w.Write([]byte(strings.Repeat("<a>", 1_000_000)))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Import(buf.Bytes())
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Error("accepted")
	}
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 20 {
		t.Errorf("took %d MB", mb)
	}
}

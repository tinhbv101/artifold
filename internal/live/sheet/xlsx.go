package sheet

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	xlsxType   = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	xmlHead    = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	nsMain     = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	maxFormula = 8192  // Excel's formula length limit
	maxLiteral = 255   // Excel's limit on a text constant inside a formula
	maxText    = 32767 // Excel's cell text limit
	maxSheet   = 31    // Excel's sheet name limit
)

// excelErrors are the error codes Excel knows; others (#CYCLE!) get no cached value.
var excelErrors = map[string]bool{"#DIV/0!": true, "#VALUE!": true, "#REF!": true, "#NAME?": true, "#N/A": true, "#NUM!": true}

// futureFns must carry the _xlfn. prefix in the file or Excel shows #NAME?.
var futureFns = map[string]bool{"CONCAT": true, "XLOOKUP": true}

// ErrBusy means every export slot stayed taken for exportWait.
var ErrBusy = errors.New("Máy chủ đang bận xuất tệp, hãy thử lại sau ít phút")

// ErrReadBusy means every sheet_read slot stayed taken for exportWait.
var ErrReadBusy = errors.New("Máy chủ đang bận tính bảng tính, hãy thử lại sau ít giây")

// exportSlots bounds concurrent exports: one at 8 MB churns hundreds of MB; readSlots bounds sheet_read the same way.
var (
	exportSlots = make(chan struct{}, 2)
	readSlots   = make(chan struct{}, 2)
	exportWait  = 10 * time.Second
)

func acquireExport(ctx context.Context) (func(), error) { return acquire(ctx, exportSlots, ErrBusy) }

// AcquireRead takes a sheet_read slot; call the returned func when done.
func AcquireRead(ctx context.Context) (func(), error) { return acquire(ctx, readSlots, ErrReadBusy) }

func acquire(ctx context.Context, slots chan struct{}, busy error) (func(), error) {
	t := time.NewTimer(exportWait)
	defer t.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-t.C:
		return nil, busy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ServeExport writes a viewer's .xlsx of a sheet page; on error nothing is written.
func ServeExport(w http.ResponseWriter, r *http.Request, srv *live.Server, userID int64, pageID string) error {
	release, err := acquireExport(r.Context())
	if err != nil {
		return err
	}
	defer release()
	v, err := srv.View(r.Context(), userID, pageID, Kind.Name)
	if err != nil {
		return err
	}
	if v.Page.DeletedAt != nil {
		return pages.ErrNotFound
	}
	var buf bytes.Buffer
	if err := writeXLSX(r.Context(), &buf, Load(v.Records), time.Now()); err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", xlsxType)
	h.Set("Content-Disposition", ContentDisposition(v.Page.Title, "xlsx"))
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes()) // the client went away; nothing to report
	return nil
}

// ContentDisposition names a download title.ext (ext without the dot), with an ASCII fallback and RFC 5987 filename*.
func ContentDisposition(title, ext string) string {
	name := title
	if strings.TrimSpace(name) == "" {
		name = "export"
	}
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '/' || r == ';' || r == ',' {
			return -1
		}
		return r
	}, name)
	if strings.TrimSpace(ascii) == "" {
		ascii = "export"
	}
	enc := strings.ReplaceAll(url.QueryEscape(name+"."+ext), "+", "%20")
	return fmt.Sprintf(`attachment; filename="%s.%s"; filename*=UTF-8''%s`, ascii, ext, enc)
}

// WriteXLSX writes g as a workbook: one worksheet per tab, formulas with the Go engine's cached values.
// A workbook too heavy to compute gives ErrHeavy.
func WriteXLSX(w io.Writer, g *Grid, now time.Time) error {
	return writeXLSX(context.Background(), w, g, now)
}

func writeXLSX(ctx context.Context, w io.Writer, g *Grid, now time.Time) error {
	vals, err := evalBudget(ctx, g, now)
	if err != nil {
		return err
	}
	// Formulas must name the exported (sanitized) sheets, so render them against a renamed copy.
	x := &exporter{st: newStyles(), vals: vals}
	eg := *g
	eg.tabs = make([]Tab, len(g.tabs))
	for i, name := range sheetNames(g.tabs) {
		eg.tabs[i] = g.tabs[i]
		eg.tabs[i].Name = name
	}
	x.g = &eg
	tabs := eg.tabs
	if len(tabs) == 0 {
		tabs = []Tab{{Name: DefaultTabName}}
	}

	parts := map[string]string{}
	var order []string
	add := func(name, body string) {
		parts[name] = body
		order = append(order, name)
	}
	var ct, sheets, rels strings.Builder
	ct.WriteString(xmlHead + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
		`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)
	rels.WriteString(xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i, t := range tabs {
		n := i + 1
		path := fmt.Sprintf("xl/worksheets/sheet%d.xml", n)
		add(path, x.worksheet(t))
		fmt.Fprintf(&ct, `<Override PartName="/%s" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, path)
		fmt.Fprintf(&sheets, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, esc(t.Name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`, n, nsRel, n)
	}
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/styles" Target="styles.xml"/></Relationships>`, len(tabs)+1, nsRel)
	ct.WriteString(`</Types>`)

	zw := zip.NewWriter(w)
	files := []struct{ name, body string }{
		{"[Content_Types].xml", ct.String()},
		{"_rels/.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="` + nsRel + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", xmlHead + `<workbook xmlns="` + nsMain + `" xmlns:r="` + nsRel + `"><sheets>` + sheets.String() +
			`</sheets><calcPr fullCalcOnLoad="1"/></workbook>`},
		{"xl/_rels/workbook.xml.rels", rels.String()},
	}
	for _, name := range order {
		files = append(files, struct{ name, body string }{name, parts[name]})
	}
	files = append(files, struct{ name, body string }{"xl/styles.xml", x.st.xml()}) // after the sheets fill it
	for _, f := range files {
		fw, err := zw.Create(f.name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(fw, f.body); err != nil {
			return err
		}
	}
	return zw.Close()
}

// sheetNames makes tab names valid, unique (ignoring case) Excel sheet names of at most 31 characters.
func sheetNames(tabs []Tab) []string {
	used := map[string]bool{"history": true} // reserved by Excel
	out := make([]string, len(tabs))
	for i, t := range tabs {
		base := strings.Trim(strings.Map(func(r rune) rune {
			if strings.ContainsRune(`[]:*?/\`, r) {
				return '_'
			}
			return r
		}, stripXML(t.Name)), "'")
		if base == "" {
			base = fmt.Sprintf("Trang tính %d", i+1)
		}
		base = truncRunes(base, maxSheet)
		name := base
		for k := 2; used[strings.ToLower(name)]; k++ {
			suf := fmt.Sprintf(" (%d)", k)
			name = truncRunes(base, maxSheet-len(suf)) + suf
		}
		used[strings.ToLower(name)] = true
		out[i] = name
	}
	return out
}

// truncRunes cuts s to n UTF-16 units, the way Excel counts its limits.
func truncRunes(s string, n int) string {
	for i, r := range s {
		if n -= max(1, utf16.RuneLen(r)); n < 0 {
			return s[:i]
		}
	}
	return s
}

type exporter struct {
	g    *Grid // tabs carry the exported names
	st   *styles
	vals map[CellKey]Value
}

type cellRec struct {
	In    any     `json:"in"`
	Fmt   *fmtRec `json:"fmt"`
	B     bool    `json:"b"`
	I     bool    `json:"i"`
	Color string  `json:"color"`
	Bg    string  `json:"bg"`
	Align string  `json:"align"`
}

type fmtRec struct {
	K   string   `json:"k"`
	D   *float64 `json:"d"`
	Cur string   `json:"cur"`
}

func (x *exporter) worksheet(t Tab) string {
	var b strings.Builder
	b.WriteString(xmlHead + `<worksheet xmlns="` + nsMain + `">`)
	if t.Frozen {
		b.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/>` +
			`<selection pane="bottomLeft"/></sheetView></sheetViews>`)
	}
	rows, cols := x.g.rows[t.ID], x.g.cols[t.ID]
	if rows == nil {
		b.WriteString(`<sheetData/></worksheet>`)
		return b.String()
	}
	var cw strings.Builder
	for i, id := range cols.ids {
		var c struct{ W float64 }
		if json.Unmarshal(x.g.raw[rkey{"cols", id}], &c) == nil && c.W > 0 {
			// Excel's px-to-width rule for an 11pt Calibri digit (7 px).
			width := math.Max(0, math.Trunc((c.W-5)/7*100+0.5)/100)
			fmt.Fprintf(&cw, `<col min="%d" max="%d" width="%s" customWidth="1"/>`, i+1, i+1, num(width))
		}
	}
	if cw.Len() > 0 {
		b.WriteString("<cols>" + cw.String() + "</cols>")
	}
	b.WriteString("<sheetData>")
	for ri, rowID := range rows.ids {
		var row map[string]json.RawMessage
		_ = json.Unmarshal(x.g.raw[rkey{"rows", rowID}], &row)
		var cells strings.Builder
		for ci, colID := range cols.ids { // gone columns' cells stay in the row until compaction
			raw, ok := row[colID]
			var c cellRec
			if !ok || json.Unmarshal(raw, &c) != nil {
				continue
			}
			x.cell(&cells, t.ID, colName(ci+1)+strconv.Itoa(ri+1), c, x.vals[CellKey{t.ID, rowID, colID}])
		}
		if cells.Len() > 0 {
			fmt.Fprintf(&b, `<row r="%d">%s</row>`, ri+1, cells.String())
		}
	}
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

func (x *exporter) cell(b *strings.Builder, tab, ref string, c cellRec, v Value) {
	open := `<c r="` + ref + `"`
	if s := x.st.id(c, v); s > 0 {
		open += ` s="` + strconv.Itoa(s) + `"`
	}
	if in, ok := c.In.(string); ok && strings.HasPrefix(in, "=") {
		if f, ok := x.formula(tab, in); ok {
			f = "<f>" + esc(f) + "</f>"
			switch {
			case v.Kind == KindNum:
				b.WriteString(open + ">" + f + "<v>" + num(v.Num) + "</v></c>")
			case v.Kind == KindStr:
				b.WriteString(open + ` t="str">` + f + "<v>" + esc(truncRunes(v.Str, maxText)) + "</v></c>")
			case v.Kind == KindBool:
				b.WriteString(open + ` t="b">` + f + "<v>" + boolV01(v.Bool) + "</v></c>")
			case v.Kind == KindErr && excelErrors[v.Err]:
				b.WriteString(open + ` t="e">` + f + "<v>" + esc(v.Err) + "</v></c>")
			default: // #CYCLE! and the like: Excel computes it on load
				b.WriteString(open + ">" + f + "</c>")
			}
			return
		}
	}
	switch v.Kind {
	case KindNum:
		b.WriteString(open + "><v>" + num(v.Num) + "</v></c>")
	case KindBool:
		b.WriteString(open + ` t="b"><v>` + boolV01(v.Bool) + "</v></c>")
	case KindErr:
		if excelErrors[v.Err] {
			b.WriteString(open + ` t="e"><v>` + esc(v.Err) + "</v></c>")
			return
		}
		b.WriteString(open + ` t="inlineStr"><is><t>` + esc(v.Err) + "</t></is></c>")
	case KindStr:
		b.WriteString(open + ` t="inlineStr"><is><t xml:space="preserve">` + esc(truncRunes(v.Str, maxText)) + "</t></is></c>")
	default:
		if strings.Contains(open, " s=") {
			b.WriteString(open + "/>")
		}
	}
}

// formula renders an id-form formula as Excel formula text; false when Excel could not read it.
func (x *exporter) formula(tab, id string) (string, bool) {
	src := stripXML(ToA1Form(x.g, tab, id))
	_, toks, err := parse(src, false)
	if err != nil || len(src) > maxFormula {
		return "", false
	}
	var b strings.Builder
	prev := 1 // skip the leading "="
	for i, t := range toks {
		// A space before "(" is Excel's intersection operator; the engine ignores it.
		if t.kind != tLParen || i == 0 || toks[i-1].kind != tIdent {
			b.WriteString(src[prev:t.start])
		}
		prev = t.end
		text := t.text
		switch t.kind {
		case tSep:
			text = "," // Excel files always use ","
		case tErr:
			text = strings.ToUpper(text)
			if !excelErrors[text] {
				return "", false
			}
		case tStr:
			if truncRunes(t.val, maxLiteral) != t.val {
				return "", false
			}
		case tIdent:
			text = strings.ToUpper(text)
			call := i+1 < len(toks) && toks[i+1].kind == tLParen
			if _, known := funcs[text]; call && !known {
				return "", false // Excel would run a function the engine never computed (WEBSERVICE…)
			}
			if futureFns[text] && call {
				text = "_xlfn." + text
			}
		}
		b.WriteString(text)
	}
	return b.String(), true
}

func num(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

func boolV01(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// stripXML drops characters XML 1.0 cannot carry.
func stripXML(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF {
			return r
		}
		return -1
	}, s)
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(stripXML(s))) // a strings.Builder never fails
	return b.String()
}

type fontKey struct {
	b, i  bool
	color string
}

type xfKey struct {
	numFmt, font, fill int
	align              string
}

// styles collects the distinct fonts, fills, number formats and cell formats in use; index 0 is the default.
type styles struct {
	fmts  map[string]int
	fonts map[fontKey]int
	fills map[string]int
	xfs   map[xfKey]int
	fmtL  []string
	fontL []fontKey
	fillL []string
	xfL   []xfKey
}

func newStyles() *styles {
	return &styles{fmts: map[string]int{}, fonts: map[fontKey]int{{}: 0}, fills: map[string]int{}, xfs: map[xfKey]int{{}: 0},
		fontL: []fontKey{{}}, xfL: []xfKey{{}}}
}

func (s *styles) id(c cellRec, v Value) int {
	k := xfKey{align: c.Align}
	if c.Fmt != nil {
		switch code := numFmtCode(*c.Fmt, v); code {
		case "":
		case "@":
			k.numFmt = 49
		default:
			if _, ok := s.fmts[code]; !ok {
				s.fmts[code] = 164 + len(s.fmtL)
				s.fmtL = append(s.fmtL, code)
			}
			k.numFmt = s.fmts[code]
		}
	}
	fk := fontKey{c.B, c.I, strings.ToUpper(strings.TrimPrefix(c.Color, "#"))}
	if _, ok := s.fonts[fk]; !ok {
		s.fonts[fk] = len(s.fontL)
		s.fontL = append(s.fontL, fk)
	}
	k.font = s.fonts[fk]
	if bg := strings.ToUpper(strings.TrimPrefix(c.Bg, "#")); bg != "" {
		if _, ok := s.fills[bg]; !ok {
			s.fills[bg] = 2 + len(s.fillL) // 0 and 1 are reserved by Excel
			s.fillL = append(s.fillL, bg)
		}
		k.fill = s.fills[bg]
	}
	if _, ok := s.xfs[k]; !ok {
		s.xfs[k] = len(s.xfL)
		s.xfL = append(s.xfL, k)
	}
	return s.xfs[k]
}

// numFmtCode maps fmt to a locale-neutral Excel code; Excel shows vi-VN separators by itself.
func numFmtCode(f fmtRec, v Value) string {
	dec := func(def int, x float64) string {
		n := def
		if f.D != nil {
			n = int(*f.D)
		} else if def < 0 {
			n = decimalsOf(x)
		}
		if n <= 0 {
			return ""
		}
		return "." + strings.Repeat("0", n)
	}
	switch f.K {
	case "num":
		return "#,##0" + dec(-1, v.Num)
	case "pct":
		return "0" + dec(-1, v.Num*100) + "%"
	case "cur":
		switch f.Cur {
		case "USD":
			return `"$"#,##0` + dec(2, 0)
		case "EUR":
			return "#,##0" + dec(2, 0) + ` "€"`
		}
		return "#,##0" + dec(0, 0) + ` "₫"`
	case "date":
		return "dd/mm/yyyy"
	case "text":
		return "@"
	}
	return ""
}

func decimalsOf(x float64) int {
	s := strconv.FormatFloat(round15(x), 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return min(len(s)-i-1, 10)
	}
	return 0
}

func (s *styles) xml() string {
	var b strings.Builder
	b.WriteString(xmlHead + `<styleSheet xmlns="` + nsMain + `">`)
	if len(s.fmtL) > 0 {
		fmt.Fprintf(&b, `<numFmts count="%d">`, len(s.fmtL))
		for i, code := range s.fmtL {
			fmt.Fprintf(&b, `<numFmt numFmtId="%d" formatCode="%s"/>`, 164+i, esc(code))
		}
		b.WriteString("</numFmts>")
	}
	fmt.Fprintf(&b, `<fonts count="%d">`, len(s.fontL))
	for _, f := range s.fontL {
		b.WriteString("<font>")
		if f.b {
			b.WriteString("<b/>")
		}
		if f.i {
			b.WriteString("<i/>")
		}
		b.WriteString(`<sz val="11"/>`)
		if f.color != "" {
			b.WriteString(`<color rgb="FF` + f.color + `"/>`)
		}
		b.WriteString(`<name val="Calibri"/><family val="2"/></font>`)
	}
	fmt.Fprintf(&b, `</fonts><fills count="%d"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>`, 2+len(s.fillL))
	for _, bg := range s.fillL {
		b.WriteString(`<fill><patternFill patternType="solid"><fgColor rgb="FF` + bg + `"/><bgColor indexed="64"/></patternFill></fill>`)
	}
	b.WriteString(`</fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`)
	fmt.Fprintf(&b, `<cellXfs count="%d">`, len(s.xfL))
	for _, k := range s.xfL {
		fmt.Fprintf(&b, `<xf numFmtId="%d" fontId="%d" fillId="%d" borderId="0" xfId="0"`, k.numFmt, k.font, k.fill)
		if k.numFmt > 0 {
			b.WriteString(` applyNumberFormat="1"`)
		}
		if k.font > 0 {
			b.WriteString(` applyFont="1"`)
		}
		if k.fill > 0 {
			b.WriteString(` applyFill="1"`)
		}
		if k.align != "" {
			b.WriteString(` applyAlignment="1"><alignment horizontal="` + esc(k.align) + `"/></xf>`)
		} else {
			b.WriteString("/>")
		}
	}
	b.WriteString(`</cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)
	return b.String()
}

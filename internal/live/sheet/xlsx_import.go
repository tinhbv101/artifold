package sheet

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/xmlguard"
)

const (
	MaxImportBytes  = 5 << 20
	importMaxSheets = 5
	importMaxRows   = 2000
	importLookPast  = 20_000
	importMaxFiles  = 2000
	importMaxPart   = 16 << 20
	importMaxTotal  = 48 << 20
)

var errNotXLSX = errors.New("tệp không phải bảng tính .xlsx hợp lệ")

type impCell struct {
	formula string
	value   any
	date    bool
}

type impSheet struct {
	name  string
	cells map[[2]int]impCell
	rows  int
	cols  int

	rowsCut, colsCut bool
}

type xText struct {
	T string `xml:"t"`
	R []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (x xText) text() string {
	var b strings.Builder
	b.WriteString(x.T)
	for _, r := range x.R {
		b.WriteString(r.T)
	}
	return b.String()
}

var errImportTooBig = errors.New("tệp .xlsx quá lớn khi giải nén")

func parseXLSX(b []byte) (sheets []impSheet, more bool, err error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(zr.File) > importMaxFiles {
		return nil, false, errNotXLSX
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	total := int64(0)
	open := func(name string) (*partReader, error) {
		f := files[strings.TrimPrefix(path.Clean(name), "/")]
		if f == nil {
			return nil, errNotXLSX
		}
		rc, err := f.Open()
		if err != nil {
			return nil, errNotXLSX
		}
		return &partReader{rc: rc, left: min(importMaxPart, importMaxTotal-total), total: &total}, nil
	}
	read := func(name string, v any) error {
		pr, err := open(name)
		if err != nil {
			return err
		}
		defer pr.rc.Close()
		if err := xmlguard.NewDecoder(pr).Decode(v); err != nil {
			if pr.over {
				return errImportTooBig
			}
			return errNotXLSX
		}
		return nil
	}
	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rel []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := read("xl/workbook.xml", &wb); err != nil {
		return nil, false, err
	}
	if err := read("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, false, err
	}
	var sst struct {
		SI []xText `xml:"si"`
	}
	if files["xl/sharedStrings.xml"] != nil {
		if err := read("xl/sharedStrings.xml", &sst); err != nil {
			return nil, false, err
		}
	}
	var dates []bool
	if files["xl/styles.xml"] != nil {
		var st impStyles
		if err := read("xl/styles.xml", &st); err != nil {
			return nil, false, err
		}
		dates = st.dateStyles()
	}
	targets := map[string]string{}
	for _, r := range rels.Rel {
		if strings.HasPrefix(r.Target, "/") {
			targets[r.ID] = r.Target
		} else {
			targets[r.ID] = "xl/" + r.Target
		}
	}
	var out []impSheet
	for _, s := range wb.Sheets {
		if len(out) == importMaxSheets {
			break
		}
		name := targets[s.RID]
		if name == "" {
			return nil, false, errNotXLSX
		}
		pr, err := open(name)
		if err != nil {
			return nil, false, err
		}
		sh, err := readWorksheet(pr, sst.SI, dates)
		pr.rc.Close()
		if err != nil {
			return nil, false, err
		}
		sh.name = s.Name
		out = append(out, sh)
	}
	if len(out) == 0 {
		return nil, false, errNotXLSX
	}
	return out, len(wb.Sheets) > len(out), nil
}

type partReader struct {
	rc    io.ReadCloser
	left  int64
	total *int64
	over  bool
}

func (p *partReader) Read(b []byte) (int, error) {
	if p.left <= 0 {
		p.over = true
		return 0, errImportTooBig
	}
	n, err := p.rc.Read(b[:min(int64(len(b)), p.left)])
	p.left -= int64(n)
	*p.total += int64(n)
	return n, err
}

type impStyles struct {
	NumFmts []struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmts>numFmt"`
	Xfs []struct {
		NumFmt int `xml:"numFmtId,attr"`
	} `xml:"cellXfs>xf"`
}

func (st impStyles) dateStyles() []bool {
	codes := map[int]string{}
	for _, f := range st.NumFmts {
		codes[f.ID] = f.Code
	}
	out := make([]bool, len(st.Xfs))
	for i, x := range st.Xfs {
		code, custom := codes[x.NumFmt]
		out[i] = (!custom && (x.NumFmt >= 14 && x.NumFmt <= 17 || x.NumFmt == 22)) || (custom && dateCode(code))
	}
	return out
}

func dateCode(code string) bool {
	quoted, bracket := false, false
	for i := 0; i < len(code); i++ {
		switch ch := code[i]; {
		case ch == '"':
			quoted = !quoted
		case quoted:
		case ch == '\\':
			i++
		case ch == '[':
			bracket = true
		case ch == ']':
			bracket = false
		case bracket:
		case ch == 'd' || ch == 'D' || ch == 'y' || ch == 'Y':
			return true
		}
	}
	return false
}

type impXCell struct {
	R string `xml:"r,attr"`
	T string `xml:"t,attr"`
	S int    `xml:"s,attr"`
	F *struct {
		Text string `xml:",chardata"`
	} `xml:"f"`
	V  string `xml:"v"`
	Is xText  `xml:"is"`
}

// stoppedBy tells how reading ends at an error: past the last row that is imported, one of size only cuts the sheet there.
func (sh impSheet) stoppedBy(err error, row int) (impSheet, error) {
	switch {
	case !errors.Is(err, errImportTooBig):
		return impSheet{}, errNotXLSX
	case row <= importMaxRows:
		return impSheet{}, err
	}
	sh.rowsCut = true
	return sh, nil
}

func readWorksheet(r io.Reader, shared []xText, dates []bool) (impSheet, error) {
	sh := impSheet{cells: map[[2]int]impCell{}}
	dec := xmlguard.NewDecoder(r)
	row, col, seen, past := 0, 0, 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return sh, nil
		}
		if err != nil {
			return sh.stoppedBy(err, row)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if row > importMaxRows {
			if past++; past > importLookPast {
				sh.rowsCut = true
				return sh, nil
			}
		}
		switch se.Name.Local {
		case "row":
			n := row + 1
			for _, a := range se.Attr {
				if a.Name.Local == "r" {
					if v, err := strconv.Atoi(a.Value); err == nil {
						n = max(n, v)
					}
				}
			}
			row, col = n, 0
		case "c":
			if seen++; row <= importMaxRows && seen > importMaxRows*MaxCols {
				return impSheet{}, fmt.Errorf("tệp .xlsx có quá %d ô", importMaxRows*MaxCols)
			}
			var c impXCell
			if err := dec.DecodeElement(&c, &se); err != nil {
				return sh.stoppedBy(err, row)
			}
			col++
			rr := row
			if cc, rn, ok := parseA1(c.R); ok {
				col, rr = cc, rn
			}
			x := impCell{value: cellValue(c.T, c.V, c.Is.text(), shared)}
			if _, num := x.value.(float64); num && c.S >= 0 && c.S < len(dates) && dates[c.S] {
				x.date = true
			}
			if c.F != nil && strings.TrimSpace(c.F.Text) != "" {
				x.formula = "=" + strings.ReplaceAll(strings.TrimSpace(c.F.Text), "_xlfn.", "")
			}
			if x.value == nil && x.formula == "" || rr < 1 {
				continue
			}
			if rr > importMaxRows {
				sh.rowsCut = true
				return sh, nil
			}
			if col > MaxCols {
				sh.colsCut = true
				continue
			}
			sh.cells[[2]int{rr, col}] = x
			sh.rows, sh.cols = max(sh.rows, rr), max(sh.cols, col)
		}
	}
}

func cellValue(t, v, inline string, shared []xText) any {
	switch t {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(shared) {
			return nil
		}
		return textInput(shared[i].text())
	case "inlineStr":
		return textInput(inline)
	case "str", "e":
		return textInput(v)
	case "b":
		return strings.TrimSpace(v) == "1"
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return nil
	}
	return f
}

func textInput(s string) any {
	if s == "" {
		return nil
	}
	if utf8.RuneCountInString(s) > MaxInputRunes-1 {
		s = string([]rune(s)[:MaxInputRunes-1])
	}
	if p, ok := ParseInput(s).(string); !ok || p != s || strings.HasPrefix(s, "=") {
		return "'" + s
	}
	return s
}

func supported(n *node) bool {
	if n == nil || n.kind == nName {
		return false
	}
	if n.kind == nCall {
		fn, ok := funcs[n.str]
		if !ok || len(n.args) < fn.min || fn.max >= 0 && len(n.args) > fn.max {
			return false
		}
	}
	for _, a := range n.args {
		if a.kind != nMissing && !supported(a) {
			return false
		}
	}
	return true
}

func importTabName(g *Grid, name string) string {
	base := strings.Trim(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`'![]*?/\:`, r) || r < 0x20 {
			return '_'
		}
		return r
	}, name), " ")
	if base == "" {
		base = "Trang tính"
	}
	base = string([]rune(base)[:min(utf8.RuneCountInString(base), maxNameRunes-5)])
	out := base
	for n := 2; ; n++ {
		if _, dup := g.TabByName(out); !dup {
			return out
		}
		out = fmt.Sprintf("%s (%d)", base, n)
	}
}

// Import reads the first sheets of an .xlsx file; the returned func adds them as new tabs, values and formulas, in one batch.
func Import(file []byte) (func(recs []live.Record, newID func() string) ([]live.Op, live.Imported, error), error) {
	sheets, more, err := parseXLSX(file)
	if err != nil {
		return nil, &live.RefusedError{Reason: err.Error()}
	}
	return func(recs []live.Record, newID func() string) ([]live.Op, live.Imported, error) {
		return importSheets(recs, sheets, more, newID)
	}, nil
}

func importSheets(recs []live.Record, sheets []impSheet, more bool, newID func() string) ([]live.Op, live.Imported, error) {
	g := Load(recs)
	if len(g.tabs)+len(sheets) > MaxTabs {
		sheets, more = sheets[:max(0, MaxTabs-len(g.tabs))], true
	}
	if len(sheets) == 0 {
		return nil, live.Imported{}, &live.RefusedError{Reason: fmt.Sprintf("tối đa %d trang tính", MaxTabs)}
	}
	ops, err := importOps(g, sheets, newID)
	if err != nil {
		return nil, live.Imported{}, &live.RefusedError{Reason: err.Error()}
	}
	done := live.Imported{Tab: importTabName(Load(recs), sheets[0].name)}
	if more {
		done.MaxSheets = len(sheets)
	}
	if slices.ContainsFunc(sheets, func(s impSheet) bool { return s.rowsCut }) {
		done.MaxRows = importMaxRows
	}
	if slices.ContainsFunc(sheets, func(s impSheet) bool { return s.colsCut }) {
		done.MaxCols = MaxCols
	}
	return ops, done, nil
}

func importOps(g *Grid, sheets []impSheet, newID func() string) ([]live.Op, error) {
	e := &expander{g: g, newID: newID, max: MaxRecords, data: map[rkey]map[string]json.RawMessage{}, touched: map[rkey]bool{}}
	if _, ok := g.raw[rkey{"meta", "sheet"}]; !ok {
		if err := e.newSheet(); err != nil {
			return nil, err
		}
	}
	byName := *g
	byName.tabs = nil
	ids := make([]string, len(sheets))
	for i, s := range sheets {
		if err := e.addTab(importTabName(g, s.name)); err != nil {
			return nil, err
		}
		ids[i] = g.tabs[len(g.tabs)-1].ID
		byName.tabs = append(byName.tabs, Tab{ID: ids[i], Name: s.name})
	}
	for i, s := range sheets {
		if err := e.grow(ids[i], s.rows, s.cols); err != nil {
			return nil, err
		}
		for pos, c := range s.cells {
			v := c.value
			if f, ok := e.importFormula(&byName, ids[i], c.formula); ok {
				v = f
			}
			if v == nil {
				continue
			}
			if err := e.editCell(ids[i], pos[0], pos[1], func(cell map[string]json.RawMessage) error {
				cell["in"] = js(v)
				if c.date {
					cell["fmt"] = json.RawMessage(`{"k":"date"}`)
				}
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}
	return e.ops()
}

func (e *expander) importFormula(byName *Grid, tab, f string) (string, bool) {
	if f == "" {
		return "", false
	}
	if n, _, err := parse(f, false); err != nil || !supported(n) {
		return "", false
	}
	s, err := ToIDForm(byName, tab, f)
	if outs := outsides(err); len(outs) > 0 {
		for _, o := range outs {
			if e.grow(o.Tab, o.Rows, o.Cols) != nil {
				return "", false
			}
		}
		s, err = ToIDForm(byName, tab, f)
	}
	return s, err == nil
}

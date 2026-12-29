package db

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

const (
	maxCSVRows = 2000
	// MaxCSVCols is how many fields of a CSV record are read.
	MaxCSVCols    = 100
	maxCSVChoices = 10

	formulaStart = "=+-@\t\r"
)

var (
	numberRe   = regexp.MustCompile(`^[-+]?[\d.,]+([eE][-+]?\d+)?$`)
	quantityRe = regexp.MustCompile(`^-?[\d.,]+$`)
	codeRe     = regexp.MustCompile(`^-?(0\d|\d{16})`)
	groupedRe  = regexp.MustCompile(`^[-+]?(\d{1,3}(\.\d{3}){2,}|\d*,\d+|\d{1,3}(\.\d{3})+,\d+)$`)
	oneGroupRe = regexp.MustCompile(`^[-+]?[1-9]\d{0,2}\.\d{3}$`)
	decimalRe  = regexp.MustCompile(`^[-+]?(\d*\.(\d{1,2}|\d{4,})|0\.\d+|\d{4,}\.\d+)$`)
	unclearRe  = regexp.MustCompile(`^[-+]?[1-9]\d{0,2},\d{3}$`)
	yes        = []string{"có", "true", "yes", "x", "✓"}
	no         = []string{"không", "false", "no", ""}
)

// CSV is a file as read, header first. RowsCut and ColsCut tell that it held more than fits.
type CSV struct {
	Rows             [][]string
	RowsCut, ColsCut bool
	semicolons       bool
}

// csvComma tells the separator of a CSV: the one that splits the most of its first records like the header.
func csvComma(text string) rune {
	best, same, wide := ',', 0, 0
	for _, sep := range []rune{';', ',', '\t'} {
		r := csv.NewReader(strings.NewReader(text))
		r.LazyQuotes, r.FieldsPerRecord, r.Comma = true, -1, sep
		head, err := r.Read()
		if err != nil || len(head) < 2 {
			continue
		}
		n := 1
		for range 20 {
			rec, err := r.Read()
			if err != nil {
				break
			}
			if len(rec) == len(head) {
				n++
			}
		}
		if cmp.Or(cmp.Compare(n, same), cmp.Compare(len(head), wide)) > 0 {
			best, same, wide = sep, n, len(head)
		}
	}
	return best
}

// ParseCSV reads a UTF-8 CSV (BOM allowed) into at most 2000 records after the header, 100 fields each. The quote WriteCSV puts
// before text that looks like a formula is taken off again.
func ParseCSV(file []byte) (CSV, error) { return parseCSV(file, MaxCSVCols) }

// ParseSheetCSV is ParseCSV with as many fields as a spreadsheet has columns.
func ParseSheetCSV(file []byte) (CSV, error) { return parseCSV(file, sheet.MaxCols) }

func parseCSV(file []byte, maxCols int) (CSV, error) {
	file = bytes.TrimPrefix(file, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(file) {
		return CSV{}, &live.RefusedError{Reason: "tệp CSV phải là UTF-8"}
	}
	r := csv.NewReader(bytes.NewReader(file))
	r.LazyQuotes, r.FieldsPerRecord, r.Comma = true, -1, csvComma(string(file))
	out := CSV{semicolons: r.Comma == ';'}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return CSV{}, &live.RefusedError{Reason: "CSV lỗi: " + err.Error()}
		}
		if len(out.Rows) > maxCSVRows {
			out.RowsCut = true
			break
		}
		if len(rec) > maxCols {
			rec, out.ColsCut = rec[:maxCols], true
		}
		for i, v := range rec {
			if len(v) > 1 && v[0] == '\'' && strings.IndexByte(formulaStart, v[1]) >= 0 {
				rec[i] = v[1:]
			}
		}
		out.Rows = append(out.Rows, rec)
	}
	if len(out.Rows) < 1 || len(out.Rows[0]) == 0 {
		return CSV{}, &live.RefusedError{Reason: "CSV trống"}
	}
	return out, nil
}

// Import reads a CSV whose first row names the columns and first column holds row titles; columns match properties by
// name, and other columns become new properties typed from their values.
func Import(file []byte) (func(recs []live.Record, newID func() string) ([]live.Op, live.Imported, error), error) {
	table, err := ParseCSV(file)
	if err != nil {
		return nil, err
	}
	return func(recs []live.Record, newID func() string) ([]live.Op, live.Imported, error) {
		return importOps(Load(recs), table, newID)
	}, nil
}

// SeedFromCSV turns a parsed CSV (header first) into a db.json seed for a new database, typing columns from their values. Unread counts the
// values left out because their column has no name.
func SeedFromCSV(table CSV) (seed []byte, left live.Imported, err error) {
	if len(table.Rows) == 0 {
		return nil, left, errors.New("CSV trống")
	}
	head, body := table.Rows[0], table.Rows[1:]
	type seedProp struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Options []string `json:"options,omitempty"`
	}
	type seedRow struct {
		Title  string         `json:"title"`
		Values map[string]any `json:"values,omitempty"`
	}
	var props []seedProp
	names, by := make([]string, len(head)), make([]dots, len(head))
	taken := map[string]bool{}
	for i := 1; i < len(head); i++ {
		name := cut(strings.TrimSpace(head[i]), MaxNameRunes-4, &left.Long)
		if name == "" {
			continue
		}
		base := name
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s %d", base, n)
		}
		taken[strings.ToLower(name)] = true
		names[i] = name
		by[i] = table.dots(i)
		p := seedProp{Name: name, Type: inferType(column(body, i), by[i])}
		if p.Type == "select" {
			for _, v := range column(body, i) {
				if v != "" && !slices.ContainsFunc(p.Options, func(o string) bool { return strings.EqualFold(o, v) }) {
					p.Options = append(p.Options, v)
				}
			}
		}
		props = append(props, p)
	}
	rows := make([]seedRow, 0, len(body))
	for _, rec := range body {
		row := seedRow{Values: map[string]any{}}
		if len(rec) > 0 {
			row.Title = cut(strings.TrimSpace(rec[0]), MaxTitleRunes, &left.Long)
		}
		for i := 1; i < len(rec); i++ {
			v := strings.TrimSpace(rec[i])
			if v == "" {
				continue
			}
			if i >= len(names) || names[i] == "" {
				left.Unread++
				continue
			}
			switch typ := props[slices.IndexFunc(props, func(p seedProp) bool { return p.Name == names[i] })].Type; typ {
			case "number":
				row.Values[names[i]], _ = readNumber(v, by[i])
			case "date":
				row.Values[names[i]], _ = readDate(v)
			case "checkbox":
				row.Values[names[i]] = slices.Contains(yes, strings.ToLower(v))
			default:
				row.Values[names[i]] = cut(v, MaxTextRunes, &left.Long)
			}
		}
		rows = append(rows, row)
	}
	seed, err = doc.Marshal(map[string]any{"props": props, "rows": rows})
	return seed, left, err
}

type importer struct {
	d     *DB
	newID func() string
	ops   []live.Op
	props []Prop
	done  live.Imported
	err   error
}

func (im *importer) set(coll, id string, v any) {
	data, err := doc.Marshal(v)
	if err != nil {
		im.err = err
	}
	im.ops = append(im.ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
}

func importOps(d *DB, table CSV, newID func() string) ([]live.Op, live.Imported, error) {
	head, body := table.Rows[0], table.Rows[1:]
	im := &importer{d: d, newID: newID, props: d.Props()}
	cols := make([]*Prop, len(head))
	last := ""
	if len(im.props) > 0 {
		last = im.props[len(im.props)-1].At
	}
	for i := 1; i < len(head); i++ {
		name := strings.TrimSpace(head[i])
		if name == "" {
			continue
		}
		name = cut(name, MaxNameRunes, &im.done.Long)
		if j := slices.IndexFunc(im.props, func(p Prop) bool { return strings.EqualFold(p.Name, name) }); j >= 0 {
			cols[i] = &im.props[j]
			continue
		}
		at, err := sheet.KeyBetween(last, "")
		if err != nil {
			return nil, live.Imported{}, err
		}
		last = at
		p := Prop{ID: newID(), At: at, Name: name, Type: inferType(column(body, i), table.dots(i))}
		im.props = append(im.props, p)
		cols[i] = &im.props[len(im.props)-1]
	}
	rows := im.rows(cols, table)
	for _, p := range cols {
		if p != nil && (p.Type == "select" || p.Type == "multi" || !slices.ContainsFunc(d.Props(), func(x Prop) bool { return x.ID == p.ID })) {
			im.set("props", p.ID, p)
		}
	}
	im.done.Rows = len(body)
	if table.RowsCut {
		im.done.MaxRows = maxCSVRows
	}
	if table.ColsCut {
		im.done.MaxCols = MaxCSVCols
	}
	return append(im.ops, rows...), im.done, im.err
}

func (im *importer) rows(cols []*Prop, table CSV) []live.Op {
	body, by, monthFirst := table.Rows[1:], make([]dots, len(cols)), make([]bool, len(cols))
	for i := range cols {
		by[i] = table.dots(i)
		monthFirst[i] = slices.ContainsFunc(column(body, i), isMonthFirst)
	}
	last := ""
	if rs := im.d.Rows(); len(rs) > 0 {
		last = rs[len(rs)-1].At
	}
	keys, err := sheet.NKeysBetween(last, "", len(body))
	if err != nil {
		im.err = err
		return nil
	}
	out := make([]live.Op, 0, len(body))
	for n, rec := range body {
		row := map[string]any{"at": keys[n]}
		if len(rec) > 0 {
			row[TitleProp] = cut(strings.TrimSpace(rec[0]), MaxTitleRunes, &im.done.Long)
		}
		for i := 1; i < len(rec); i++ {
			text := strings.TrimSpace(rec[i])
			if i >= len(cols) || cols[i] == nil || cols[i].Type == "date" && monthFirst[i] && strings.Contains(text, "/") {
				if text != "" {
					im.done.Unread++
				}
				continue
			}
			switch cols[i].Type {
			case "text", "url":
				text = cut(text, MaxTextRunes, &im.done.Long)
			case "select":
				text = cut(text, MaxNameRunes, &im.done.Long)
			}
			if v, ok := cellValue(cols[i], text, by[i]); ok {
				row[cols[i].ID] = v
			} else if !blankFor(cols[i].Type, text) {
				im.done.Unread++
			}
		}
		data, err := doc.Marshal(row)
		if err != nil {
			im.err = err
		}
		out = append(out, live.Op{Op: "set", Coll: "rows", ID: im.newID(), Data: data})
	}
	return out
}

func column(body [][]string, i int) []string {
	var out []string
	for _, rec := range body {
		if i < len(rec) {
			out = append(out, strings.TrimSpace(rec[i]))
		}
	}
	return out
}

// dots is what the dots in the numbers of a column are.
type dots int

const (
	dotDecimal dots = iota
	dotGroups
	dotUnclear
)

// dots tells a decimal point where a value has one that cannot group thousands, and grouping in a file with semicolons or where a value
// has a decimal comma or two groups. Without such proof WriteCSV settles it: it never ends a decimal in 0, so values that all do are
// grouped, some that do are unclear, and none are decimals.
func (t CSV) dots(i int) dots {
	vals := column(t.Rows[1:], i)
	if slices.ContainsFunc(vals, decimalRe.MatchString) {
		return dotDecimal
	}
	if t.semicolons || slices.ContainsFunc(vals, func(v string) bool { return groupedRe.MatchString(v) && !unclearRe.MatchString(v) }) {
		return dotGroups
	}
	round, other := false, false
	for _, v := range vals {
		if oneGroupRe.MatchString(v) {
			round, other = round || strings.HasSuffix(v, "0"), other || !strings.HasSuffix(v, "0")
		}
	}
	switch {
	case round && other:
		return dotUnclear
	case round:
		return dotGroups
	}
	return dotDecimal
}

// SheetRows gives the file as the cells of a spreadsheet: numbers read by the rules of their column, the rest as it stands. It
// counts the texts cut for their length.
func (t CSV) SheetRows() (out [][]any, long int) {
	var by []dots
	out = make([][]any, len(t.Rows))
	for r, rec := range t.Rows {
		out[r] = make([]any, len(rec))
		for i, v := range rec {
			if i == len(by) {
				by = append(by, t.dots(i))
			}
			out[r][i] = sheetCell(cut(v, sheet.MaxInputRunes-1, &long), by[i])
		}
	}
	return out, long
}

func sheetCell(v string, by dots) any {
	if v == "" {
		return nil
	}
	number := numberRe.MatchString(strings.TrimSpace(v))
	if f, ok := readNumber(v, by); ok && number && v[0] != '+' && !codeRe.MatchString(strings.TrimSpace(v)) {
		return f
	}
	if _, text := sheet.ParseInput(v).(string); number && !text || v[0] == '=' || v[0] == '\'' {
		return "'" + v
	}
	return v
}

func readNumber(v string, by dots) (float64, bool) {
	v = strings.Join(strings.Fields(v), "")
	if !numberRe.MatchString(v) || by != dotGroups && unclearRe.MatchString(v) || by == dotUnclear && oneGroupRe.MatchString(v) {
		return 0, false
	}
	if by != dotGroups {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	f, ok := sheet.ParseInput(v).(float64)
	return f, ok
}

func readDate(v string) (string, bool) {
	for _, layout := range []string{DateLayout, "2/1/2006"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.Format(DateLayout), true
		}
	}
	return "", false
}

// isMonthFirst tells a date that only makes sense as month/day/year; the others of its column cannot be trusted then.
func isMonthFirst(v string) bool {
	_, day := readDate(v)
	_, err := time.Parse("1/2/2006", v)
	return !day && err == nil
}

func isQuantity(v string, by dots) bool {
	_, ok := readNumber(v, by)
	return ok && quantityRe.MatchString(v) && !codeRe.MatchString(v)
}

func blankFor(typ, v string) bool {
	return v == "" || typ == "rollup" || typ == "checkbox" && slices.Contains(no, strings.ToLower(v))
}

func inferType(vals []string, by dots) string {
	all := func(ok func(string) bool) bool {
		seen := false
		for _, v := range vals {
			if v == "" {
				continue
			}
			if !ok(v) {
				return false
			}
			seen = true
		}
		return seen
	}
	distinct := map[string]bool{}
	for _, v := range vals {
		if v != "" {
			distinct[strings.ToLower(v)] = true
		}
	}
	switch {
	case all(func(v string) bool { return isQuantity(v, by) }):
		return "number"
	case all(func(v string) bool { _, ok := readDate(v); return ok }):
		return "date"
	case all(func(v string) bool { l := strings.ToLower(v); return slices.Contains(yes, l) || slices.Contains(no, l) }):
		return "checkbox"
	case all(func(v string) bool {
		l := strings.ToLower(v)
		return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
	}):
		return "url"
	case len(distinct) > 0 && len(distinct) <= maxCSVChoices && len(vals) >= 2*len(distinct) &&
		all(func(v string) bool { return !strings.Contains(v, ",") && utf8.RuneCountInString(v) <= MaxNameRunes }):
		return "select"
	}
	return "text"
}

func (p *Prop) choice(name string) string {
	name = truncate(name, MaxNameRunes)
	for _, o := range p.Options {
		if strings.EqualFold(o.Name, name) {
			return o.ID
		}
	}
	if len(p.Options) >= MaxOptions {
		return ""
	}
	id := "o" + strconv.Itoa(len(p.Options)+1)
	for _, taken := p.Option(id); taken; _, taken = p.Option(id) {
		id += "x"
	}
	p.Options = append(p.Options, Option{ID: id, Name: name, Color: Colors[(len(p.Options)+1)%len(Colors)]})
	return id
}

func cellValue(p *Prop, v string, by dots) (any, bool) {
	l := strings.ToLower(v)
	switch p.Type {
	case "number":
		f, ok := readNumber(v, by)
		return f, ok
	case "checkbox":
		return 1, slices.Contains(yes, l)
	case "date":
		day, ok := readDate(v)
		return day, ok
	case "select":
		id := p.choice(v)
		return id, v != "" && id != ""
	case "multi":
		var out []string
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				if id := p.choice(part); id != "" && !slices.Contains(out, id) {
					out = append(out, id)
				}
			}
		}
		return out, len(out) > 0
	case "text", "url":
		return v, v != ""
	}
	return nil, false
}

func cut(s string, n int, cuts *int) string {
	short := truncate(s, n)
	if len(short) < len(s) {
		*cuts++
	}
	return short
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// WriteCSV writes the table with a header row; text that a spreadsheet would run as a formula gets a leading quote.
func WriteCSV(w io.Writer, head []string, rows [][]Cell) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(head); err != nil {
		return err
	}
	for _, r := range rows {
		rec := make([]string, len(r))
		for i, c := range r {
			rec[i] = c.Text
			if c.Num == nil && c.Text != "" && strings.IndexByte(formulaStart, c.Text[0]) >= 0 {
				rec[i] = "'" + c.Text
			}
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteXLSX writes the table as a one-sheet workbook through the sheet exporter; numbers stay numbers.
func WriteXLSX(w io.Writer, name string, head []string, rows [][]Cell, now time.Time) error {
	grid := [][]any{}
	line := make([]any, len(head))
	for i, h := range head {
		line[i] = literal(h)
	}
	grid = append(grid, line)
	for _, r := range rows {
		line := make([]any, len(r))
		for i, c := range r {
			if c.Num != nil {
				line[i] = *c.Num
			} else {
				line[i] = literal(c.Text)
			}
		}
		grid = append(grid, line)
	}
	seed, err := doc.Marshal(map[string]any{"tabs": map[string]any{tabName(name): grid}})
	if err != nil {
		return err
	}
	ops, err := sheet.Kind.ParseSeed(seed)
	if err != nil {
		return err
	}
	recs := make([]live.Record, 0, len(ops))
	sheetRows := 0
	for _, o := range ops {
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
		if o.Coll == "rows" {
			sheetRows++
		}
	}
	if sheetRows < len(grid) {
		return ErrTooBig
	}
	return sheet.WriteXLSX(w, sheet.Load(recs), now)
}

func literal(s string) string {
	if strings.HasPrefix(s, "=") || strings.HasPrefix(s, "'") {
		return "'" + s
	}
	return s
}

func tabName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`[]:*?/\`, r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return "Dữ liệu"
	}
	return truncate(s, 31)
}

// ErrTooBig means the table does not fit one exported sheet.
var ErrTooBig = errors.New("cơ sở dữ liệu quá lớn để xuất thành một trang tính")

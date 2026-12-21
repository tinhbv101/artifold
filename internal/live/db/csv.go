package db

import (
	"bytes"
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
	maxCSVRows    = 2000
	maxCSVCols    = 100
	maxCSVChoices = 10
)

var (
	numberRe = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	yes      = []string{"có", "true", "yes", "x", "✓"}
	no       = []string{"không", "false", "no", ""}
)

// ParseCSV reads a UTF-8 CSV (BOM allowed) into at most 2000 records after the header, 100 fields each.
func ParseCSV(file []byte) ([][]string, error) {
	file = bytes.TrimPrefix(file, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(file) {
		return nil, &live.RefusedError{Reason: "tệp CSV phải là UTF-8"}
	}
	r := csv.NewReader(bytes.NewReader(file))
	r.LazyQuotes, r.FieldsPerRecord = true, -1
	var table [][]string
	for len(table) <= maxCSVRows {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, &live.RefusedError{Reason: "CSV lỗi: " + err.Error()}
		}
		table = append(table, rec[:min(len(rec), maxCSVCols)])
	}
	if len(table) < 1 || len(table[0]) == 0 {
		return nil, &live.RefusedError{Reason: "CSV trống"}
	}
	return table, nil
}

// Import reads a CSV whose first row names the columns and first column holds row titles; columns match properties by
// name, and other columns become new properties typed from their values.
func Import(file []byte) (func(recs []live.Record, newID func() string) ([]live.Op, string, error), error) {
	table, err := ParseCSV(file)
	if err != nil {
		return nil, err
	}
	return func(recs []live.Record, newID func() string) ([]live.Op, string, error) {
		return importOps(Load(recs), table[0], table[1:], newID)
	}, nil
}

// SeedFromCSV turns a parsed CSV (header first) into a db.json seed for a new database, typing columns from their values.
func SeedFromCSV(table [][]string) ([]byte, error) {
	if len(table) == 0 {
		return nil, errors.New("CSV trống")
	}
	head, body := table[0], table[1:]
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
	names := make([]string, len(head))
	taken := map[string]bool{}
	for i := 1; i < len(head); i++ {
		name := truncate(strings.TrimSpace(head[i]), MaxNameRunes-4)
		if name == "" {
			continue
		}
		base := name
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s %d", base, n)
		}
		taken[strings.ToLower(name)] = true
		names[i] = name
		p := seedProp{Name: name, Type: inferType(column(body, i))}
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
			row.Title = truncate(strings.TrimSpace(rec[0]), MaxTitleRunes)
		}
		for i := 1; i < len(rec) && i < len(names); i++ {
			v := strings.TrimSpace(rec[i])
			if names[i] == "" || v == "" {
				continue
			}
			switch typ := props[slices.IndexFunc(props, func(p seedProp) bool { return p.Name == names[i] })].Type; typ {
			case "number":
				f, _ := strconv.ParseFloat(v, 64)
				row.Values[names[i]] = f
			case "checkbox":
				row.Values[names[i]] = slices.Contains(yes, strings.ToLower(v))
			default:
				row.Values[names[i]] = truncate(v, MaxTextRunes)
			}
		}
		rows = append(rows, row)
	}
	return doc.Marshal(map[string]any{"props": props, "rows": rows})
}

type importer struct {
	d     *DB
	newID func() string
	ops   []live.Op
	props []Prop
	err   error
}

func (im *importer) set(coll, id string, v any) {
	data, err := doc.Marshal(v)
	if err != nil {
		im.err = err
	}
	im.ops = append(im.ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
}

func importOps(d *DB, head []string, body [][]string, newID func() string) ([]live.Op, string, error) {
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
		name = truncate(name, MaxNameRunes)
		if j := slices.IndexFunc(im.props, func(p Prop) bool { return strings.EqualFold(p.Name, name) }); j >= 0 {
			cols[i] = &im.props[j]
			continue
		}
		at, err := sheet.KeyBetween(last, "")
		if err != nil {
			return nil, "", err
		}
		last = at
		p := Prop{ID: newID(), At: at, Name: name, Type: inferType(column(body, i))}
		im.props = append(im.props, p)
		cols[i] = &im.props[len(im.props)-1]
	}
	rows := im.rows(cols, body)
	for _, p := range cols {
		if p != nil && (p.Type == "select" || p.Type == "multi" || !slices.ContainsFunc(d.Props(), func(x Prop) bool { return x.ID == p.ID })) {
			im.set("props", p.ID, p)
		}
	}
	return append(im.ops, rows...), fmt.Sprintf("%d dòng", len(body)), im.err
}

func (im *importer) rows(cols []*Prop, body [][]string) []live.Op {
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
			row[TitleProp] = truncate(strings.TrimSpace(rec[0]), MaxTitleRunes)
		}
		for i := 1; i < len(rec) && i < len(cols); i++ {
			if cols[i] == nil {
				continue
			}
			if v, ok := cellValue(cols[i], strings.TrimSpace(rec[i])); ok {
				row[cols[i].ID] = v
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

func inferType(vals []string) string {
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
	case all(func(v string) bool { return numberRe.MatchString(v) }):
		return "number"
	case all(func(v string) bool { _, err := time.Parse(DateLayout, v); return err == nil }):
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
	p.Options = append(p.Options, Option{ID: id, Name: truncate(name, MaxNameRunes), Color: Colors[(len(p.Options)+1)%len(Colors)]})
	return id
}

func cellValue(p *Prop, v string) (any, bool) {
	l := strings.ToLower(v)
	switch p.Type {
	case "number":
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	case "checkbox":
		return 1, slices.Contains(yes, l)
	case "date":
		_, err := time.Parse(DateLayout, v)
		return v, err == nil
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
		return truncate(v, MaxTextRunes), v != ""
	}
	return nil, false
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
			if c.Num == nil && c.Text != "" && strings.ContainsRune("=+-@\t\r", rune(c.Text[0])) {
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

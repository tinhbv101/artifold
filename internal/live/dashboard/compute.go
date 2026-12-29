package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const (
	MaxPoints    = 500
	MaxTableRows = 100
)

const unreadable = "Không đọc được nguồn dữ liệu"

// Series is one line, bar group or pie of a chart, the shape SheetExtras.chartShapes draws.
type Series struct {
	Name   string     `json:"name"`
	Values []*float64 `json:"values"`
}

// Meta helps an editor of the card. Now is a sheet source with the addresses its cells have now.
type Meta struct {
	Tabs  []string   `json:"tabs,omitempty"`
	Views []MetaItem `json:"views,omitempty"`
	Props []MetaItem `json:"props,omitempty"`
	Now   *Source    `json:"now,omitempty"`
}

type MetaItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// Result is one card's computed data: a KPI value, chart labels and series, or table head and rows.
// Denied means the reader may not view the source; Rebind means the reader may but Binder, who last chose it, no longer
// may, so an editor has to choose the source again. Title names the source page to a reader who may view it, and Linked the
// other databases the card draws values from.
type Result struct {
	Denied bool     `json:"denied,omitempty"`
	Rebind bool     `json:"rebind,omitempty"`
	Binder string   `json:"binder,omitempty"`
	Title  string   `json:"title,omitempty"`
	Linked []string `json:"linked,omitempty"`
	Error  string   `json:"error,omitempty"`
	Value  *float64 `json:"value,omitempty"`
	Labels []string `json:"labels,omitempty"`
	Series []Series `json:"series,omitempty"`
	Head   []string `json:"head,omitempty"`
	Rows   [][]any  `json:"rows,omitempty"`
	More   bool     `json:"more,omitempty"`
	Meta   *Meta    `json:"meta,omitempty"`
}

// Reader loads a source page of kind; by is the member who last bound the card. An error wrapping
// pages.ErrForbidden or pages.ErrNotFound means the card shows "Không có quyền". The title comes with an error too when
// the reader may view the page and only by may not.
type Reader func(page, kind string, by int64) (title string, d *Data, err error)

// Data is one source page's records at one moment. A sheet's values, and the cards drawn from them, are computed once
// however many readers share it, so it must only be handed to someone whose access was just checked.
type Data struct {
	records []live.Record
	now     time.Time

	mu    sync.Mutex
	book  *sheet.Book
	cards map[string]Result
}

// NewData wraps a source page's records read at now.
func NewData(records []live.Record, now time.Time) *Data {
	return &Data{records: records, now: now, cards: map[string]Result{}}
}

func (d *Data) sheetCard(ctx context.Context, c Card) (Result, error) {
	key, err := json.Marshal(Card{Type: c.Type, Source: c.Source})
	if err != nil {
		return Result{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, ok := d.cards[string(key)]; ok {
		return r, nil
	}
	r := sheetCard(ctx, c, d.loadBook())
	if r.Error == "" {
		d.cards[string(key)] = r
	}
	return r, nil
}

func (d *Data) loadBook() *sheet.Book {
	if d.book == nil {
		d.book = sheet.NewBook(sheet.Load(d.records), d.now)
	}
	return d.book
}

func (d *Data) sheet() *sheet.Book {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.loadBook()
}

var errBinder = errors.New("binder lost access")

type readKey struct {
	page, kind string
	by         int64
}

type loaded struct {
	title string
	data  *Data
	err   error
}

// Compute returns the data of every card bound to a source, keyed by card id; each source is read once.
func Compute(ctx context.Context, read Reader, d *Dashboard, names func(int64) string) map[string]Result {
	cache := map[readKey]loaded{}
	load := func(page, kind string, by int64) loaded {
		k := readKey{page, kind, by}
		l, ok := cache[k]
		if !ok {
			l.title, l.data, l.err = read(page, kind, by)
			cache[k] = l
		}
		return l
	}
	out := map[string]Result{}
	for _, c := range d.Cards {
		if c.Type == "text" || c.Source == nil {
			continue
		}
		s := c.Source
		src := load(s.Page, s.Kind, c.By)
		if src.err != nil {
			r := failed(s, src.err)
			r.Title = src.title
			if r.Rebind && c.By != 0 && names != nil {
				r.Binder = names(c.By)
			}
			out[c.ID] = r
			continue
		}
		if s.Kind == "sheet" {
			r, err := src.data.sheetCard(ctx, c)
			if err != nil {
				r = failed(s, err)
			}
			r.Title = src.title
			out[c.ID] = r
			continue
		}
		resolve := func(target string) ([]live.Record, error) {
			linked := load(target, livedb.Kind.Name, c.By)
			if linked.err != nil {
				return nil, linked.err
			}
			return linked.data.records, nil
		}
		r, linked := dbCard(c, src.data.records, resolve, names)
		r.Title = src.title
		for _, page := range linked {
			if l := load(page, livedb.Kind.Name, c.By); l.err == nil {
				r.Linked = append(r.Linked, l.title)
			}
		}
		out[c.ID] = r
	}
	return out
}

func failed(s *Source, err error) Result {
	var notLive *live.NotLiveError
	switch {
	case errors.Is(err, pages.ErrForbidden), errors.Is(err, pages.ErrNotFound):
		return Result{Denied: true, Rebind: errors.Is(err, errBinder)}
	case errors.As(err, &notLive) && s.Kind == "sheet":
		return Result{Error: "Nguồn không phải bảng tính"}
	case errors.As(err, &notLive):
		return Result{Error: "Nguồn không phải cơ sở dữ liệu"}
	}
	log.Printf("dashboard source %s: %v", s.Page, err)
	return Result{Error: unreadable}
}

func aggregate(fn string, nums []float64, filled int) *float64 {
	if fn == "count" {
		v := float64(filled)
		return &v
	}
	if len(nums) == 0 {
		return nil
	}
	v := nums[0]
	if fn == "sum" || fn == "avg" {
		v = 0
	}
	for _, n := range nums {
		switch fn {
		case "sum", "avg":
			v += n
		case "min":
			v = min(v, n)
		case "max":
			v = max(v, n)
		}
	}
	if fn == "avg" {
		v /= float64(len(nums))
	}
	return &v
}

func colNum(letters string) int {
	n := 0
	for _, ch := range strings.ToUpper(letters) {
		n = n*26 + int(ch-'A'+1)
	}
	return n
}

func splitA1(a1 string) (row, col int) {
	i := strings.IndexFunc(a1, func(r rune) bool { return r >= '0' && r <= '9' })
	row, _ = strconv.Atoi(a1[i:])
	return row, colNum(a1[:i])
}

type grid struct {
	cells [][]any
	c0    int
	cut   bool
}

func (g grid) width() int {
	if len(g.cells) == 0 {
		return 0
	}
	return len(g.cells[0])
}

func (g grid) col(letters string) (int, error) {
	i := colNum(letters) - g.c0
	if i < 0 || i >= g.width() {
		return 0, fmt.Errorf("cột %s nằm ngoài vùng", strings.ToUpper(letters))
	}
	return i, nil
}

func readGrid(ctx context.Context, book *sheet.Book, rng string) (grid, error) {
	m := rangeRe.FindStringSubmatch(rng)
	if m == nil {
		return grid{}, errors.New("vùng dữ liệu không hợp lệ")
	}
	res, err := book.Read(ctx, m[1], m[2])
	if err != nil || res.Range == "" {
		return grid{}, err
	}
	from, to, _ := strings.Cut(res.Range, ":")
	r0, c0 := splitA1(from)
	r1, c1 := splitA1(to)
	g := grid{c0: c0, cut: res.Truncated, cells: make([][]any, r1-r0+1)}
	for i := range g.cells {
		g.cells[i] = make([]any, c1-c0+1)
	}
	for _, c := range res.Cells {
		r, col := splitA1(c.A1)
		g.cells[r-r0][col-c0] = c.Value
	}
	return g, nil
}

func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strings.ToUpper(strconv.FormatBool(x))
	}
	return ""
}

func numOf(v any) *float64 {
	if f, ok := v.(float64); ok {
		return &f
	}
	return nil
}

func filled(v any) bool { return v != nil && v != "" }

func sheetCard(ctx context.Context, c Card, book *sheet.Book) Result {
	meta := &Meta{}
	for _, t := range book.Tabs() {
		meta.Tabs = append(meta.Tabs, t.Name)
	}
	src, err := c.Source.placed(book.Grid())
	if err != nil {
		return Result{Error: err.Error(), Meta: meta}
	}
	if c.Source.At != nil {
		meta.Now = &src
	}
	var r Result
	if g, err := readGrid(ctx, book, src.Range); err != nil {
		r = Result{Error: err.Error()}
	} else if g.cut && c.Type != "table" {
		r = Result{Error: fmt.Sprintf("vùng quá lớn, tối đa %d ô", sheet.MaxReadCells)}
	} else if c.Type == "kpi" {
		r = sheetKPI(g, &src)
	} else if c.Type == "chart" {
		r = sheetChart(g, &src)
	} else {
		r = sheetTable(g)
	}
	r.Meta = meta
	return r
}

func sheetKPI(g grid, s *Source) Result {
	lo, hi := 0, g.width()
	if s.Col != "" {
		i, err := g.col(s.Col)
		if err != nil {
			return Result{Error: err.Error()}
		}
		lo, hi = i, i+1
	}
	var nums []float64
	n := 0
	for _, row := range g.cells {
		for _, v := range row[lo:hi] {
			if filled(v) {
				n++
			}
			if f := numOf(v); f != nil {
				nums = append(nums, *f)
			}
		}
	}
	return Result{Value: aggregate(s.Agg, nums, n)}
}

func sheetChart(g grid, s *Source) Result {
	if g.width() == 0 {
		return Result{Labels: []string{}, Series: []Series{}}
	}
	label := -1
	if g.width() > 1 {
		label = 0
	}
	if s.Label != "" {
		i, err := g.col(s.Label)
		if err != nil {
			return Result{Error: err.Error()}
		}
		label = i
	}
	var cols []int
	for _, l := range s.Series {
		i, err := g.col(l)
		if err != nil {
			return Result{Error: err.Error()}
		}
		cols = append(cols, i)
	}
	if len(cols) == 0 {
		for i := range g.width() {
			if i != label {
				cols = append(cols, i)
			}
		}
	}
	header, seen := true, false
	for _, i := range cols {
		if v := g.cells[0][i]; filled(v) {
			_, isText := v.(string)
			header, seen = header && isText, true
		}
	}
	header = header && seen
	body := g.cells
	if header {
		body = body[1:]
	}
	body = body[:min(len(body), MaxPoints)]
	out := Result{Labels: make([]string, len(body)), Series: make([]Series, len(cols))}
	for r, row := range body {
		out.Labels[r] = strconv.Itoa(r + 1)
		if label >= 0 {
			out.Labels[r] = textOf(row[label])
		}
	}
	for j, i := range cols {
		name := fmt.Sprintf("Chuỗi %d", j+1)
		if header {
			name = textOf(g.cells[0][i])
		}
		vals := make([]*float64, len(body))
		for r, row := range body {
			vals[r] = numOf(row[i])
		}
		out.Series[j] = Series{Name: name, Values: vals}
	}
	return out
}

func sheetTable(g grid) Result {
	out := Result{Head: []string{}, Rows: [][]any{}}
	if len(g.cells) == 0 {
		return out
	}
	for _, v := range g.cells[0] {
		out.Head = append(out.Head, textOf(v))
	}
	body := g.cells[1:]
	out.More = g.cut || len(body) > MaxTableRows
	out.Rows = body[:min(len(body), MaxTableRows)]
	return out
}

// Package dashboard is the live kind for dashboards: cards on a 12-column grid that show numbers, charts and tables
// computed from sheet ranges and database views, each read with the reader's own access.
package dashboard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var Kind = live.Kind{Name: "dashboard", Marker: "_rt/dashboard@1.js", SeedFile: "dashboard.json", Label: "Bảng điều khiển",
	Colls:    []string{"cards", "settings"},
	Validate: Validate, Stamp: Stamp, ParseSeed: ParseSeed, Text: Text, OwnerOnly: OwnerOnly, Binds: Binds, Settle: Settle, PublicRecord: PublicRecord, Copy: copyRules,
	Limits: live.Limits{MaxRecords: MaxCards + 10, MaxBytes: 2 << 20, MaxRecordBytes: 32 << 10}}

const (
	Columns       = 12
	MaxY          = 999
	MaxH          = 24
	MaxCards      = 200
	MaxTitleRunes = 200
	MaxBodyRuns   = 200
	MaxBodyRunes  = 5000
	MaxSeries     = 8
)

var (
	Types    = []string{"kpi", "chart", "table", "text"}
	Aggs     = []string{"sum", "avg", "count", "min", "max"}
	Charts   = []string{"bar", "line", "pie"}
	cardKeys = []string{"type", "x", "y", "w", "h", "title", "source", "body", "by"}
	srcKeys  = []string{"page", "kind", "range", "view", "agg", "col", "chart", "label", "series", "at"}
	pinKeys  = []string{"tab", "r0", "r1", "c0", "c1", "or", "oc", "cols", "page", "range"}
	cellRe   = `[A-Za-z]{1,3}[0-9]{1,7}`
	rangeRe  = regexp.MustCompile(`^(?:([^!]+)!)?(` + cellRe + `(?::` + cellRe + `)?)$`)
	colRe    = regexp.MustCompile(`^[A-Za-z]{1,3}$`)
)

// Source is where a card's numbers come from. At, on a sheet, pins the cells that Range, Col, Label and Series named when they were
// chosen; those then only say where the cells stood.
type Source struct {
	Page   string   `json:"page"`
	Kind   string   `json:"kind"`
	Range  string   `json:"range,omitempty"`
	View   string   `json:"view,omitempty"`
	Agg    string   `json:"agg,omitempty"`
	Col    string   `json:"col,omitempty"`
	Chart  string   `json:"chart,omitempty"`
	Label  string   `json:"label,omitempty"`
	Series []string `json:"series,omitempty"`
	At     *Pin     `json:"at,omitempty" jsonschema:"which cells the addresses stood for when read; send it back as read, also when you change some of them, and leave it out in a new source"`
}

type Card struct {
	ID     string    `json:"-"`
	Type   string    `json:"type"`
	X      int       `json:"x"`
	Y      int       `json:"y"`
	W      int       `json:"w"`
	H      int       `json:"h"`
	Title  string    `json:"title,omitempty"`
	Source *Source   `json:"source,omitempty"`
	Body   []doc.Run `json:"body,omitempty"`
	By     int64     `json:"by,omitempty"`
}

type Dashboard struct {
	Cards  []Card
	Public bool
}

func Validate(coll, id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	switch coll {
	case "settings":
		if id != "main" {
			return errors.New(`nhóm settings chỉ có bản ghi "main"`)
		}
		if err := onlyKeys(d, []string{"public"}); err != nil {
			return err
		}
		if v, ok := d["public"]; ok && string(v) != "0" && string(v) != "1" {
			return errors.New("public chỉ nhận 0 hoặc 1")
		}
		return nil
	case "cards":
		return validCard(d)
	}
	return errors.New("nhóm không thuộc bảng điều khiển")
}

func onlyKeys(d map[string]json.RawMessage, keys []string) error {
	for k := range d {
		if !slices.Contains(keys, k) {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
	}
	return nil
}

func intIn(d map[string]json.RawMessage, k string, lo, hi int) (int, error) {
	var n int
	if json.Unmarshal(d[k], &n) != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s phải là số nguyên từ %d đến %d", k, lo, hi)
	}
	return n, nil
}

func validCard(d map[string]json.RawMessage) error {
	if err := onlyKeys(d, cardKeys); err != nil {
		return err
	}
	var typ string
	if json.Unmarshal(d["type"], &typ) != nil || !slices.Contains(Types, typ) {
		return fmt.Errorf("loại thẻ %q không được hỗ trợ", typ)
	}
	x, ex := intIn(d, "x", 0, Columns-1)
	w, ew := intIn(d, "w", 1, Columns)
	_, ey := intIn(d, "y", 0, MaxY)
	_, eh := intIn(d, "h", 1, MaxH)
	if err := errors.Join(ex, ew, ey, eh); err != nil {
		return err
	}
	if x+w > Columns {
		return fmt.Errorf("thẻ vượt quá %d cột", Columns)
	}
	if raw, ok := d["title"]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil || utf8.RuneCountInString(s) > MaxTitleRunes {
			return fmt.Errorf("tiêu đề tối đa %d ký tự", MaxTitleRunes)
		}
	}
	if raw, ok := d["by"]; ok {
		var n int64
		if json.Unmarshal(raw, &n) != nil || n < 0 {
			return errors.New("by không hợp lệ")
		}
	}
	_, hasBody := d["body"]
	_, hasSource := d["source"]
	if typ == "text" {
		if hasSource {
			return errors.New("thẻ chữ không có nguồn dữ liệu")
		}
		return validBody(d["body"])
	}
	if hasBody {
		return errors.New("chỉ thẻ chữ có nội dung chữ")
	}
	if !hasSource {
		return nil
	}
	return validSource(typ, d["source"])
}

func validBody(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	var runs []map[string]json.RawMessage
	if json.Unmarshal(raw, &runs) != nil || len(runs) > MaxBodyRuns {
		return fmt.Errorf("nội dung là danh sách tối đa %d đoạn chữ", MaxBodyRuns)
	}
	total := 0
	for _, r := range runs {
		var t string
		if json.Unmarshal(r["t"], &t) != nil {
			return errors.New("đoạn chữ thiếu nội dung")
		}
		total += utf8.RuneCountInString(t)
		for k, v := range r {
			switch k {
			case "t":
			case "b", "i", "c":
				if string(v) != "1" {
					return fmt.Errorf("%s chỉ nhận giá trị 1", k)
				}
			case "a":
				var h string
				if json.Unmarshal(v, &h) != nil || !doc.ValidHref(h) {
					return errors.New("liên kết chỉ nhận http, https hoặc mailto")
				}
			default:
				return fmt.Errorf("định dạng %s không được hỗ trợ", k)
			}
		}
	}
	if total > MaxBodyRunes {
		return fmt.Errorf("nội dung tối đa %d ký tự", MaxBodyRunes)
	}
	return nil
}

func validSource(typ string, raw json.RawMessage) error {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return errors.New("nguồn dữ liệu không hợp lệ")
	}
	if err := onlyKeys(m, srcKeys); err != nil {
		return err
	}
	var s Source
	if json.Unmarshal(raw, &s) != nil {
		return errors.New("nguồn dữ liệu không hợp lệ")
	}
	if !pages.ValidPageID(s.Page) {
		return errors.New("nguồn thiếu mã trang")
	}
	col := func(c string) bool { return c == "" || colRe.MatchString(c) }
	switch s.Kind {
	case "sheet":
		if s.View != "" || !ValidRange(s.Range) {
			return errors.New("nguồn bảng tính cần vùng dạng A1:C10 hoặc Trang!A1:C10")
		}
	case "db":
		col = func(c string) bool { return c == "" || c == "title" || live.ValidID(c) }
		if s.Range != "" || s.At != nil || (s.View != "" && !live.ValidID(s.View)) {
			return errors.New("nguồn cơ sở dữ liệu chỉ chọn theo dạng xem")
		}
	default:
		return errors.New("nguồn chỉ là bảng tính hoặc cơ sở dữ liệu")
	}
	if err := validPin(m["at"]); err != nil {
		return err
	}
	if !col(s.Col) || !col(s.Label) || len(s.Series) > MaxSeries || slices.ContainsFunc(s.Series, func(c string) bool { return c == "" || !col(c) }) {
		return errors.New("cột của nguồn không hợp lệ")
	}
	if (typ == "kpi") != (s.Agg != "") || (s.Agg != "" && !slices.Contains(Aggs, s.Agg)) {
		return errors.New("thẻ số cần phép tính sum, avg, count, min hoặc max")
	}
	if (typ == "chart") != (s.Chart != "") || (s.Chart != "" && !slices.Contains(Charts, s.Chart)) {
		return errors.New("thẻ biểu đồ cần kiểu bar, line hoặc pie")
	}
	return nil
}

func validPin(raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	bad := errors.New("vị trí ghim của vùng không hợp lệ")
	var m map[string]json.RawMessage
	var p *Pin
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(raw, &p) != nil || p == nil || onlyKeys(m, pinKeys) != nil || !live.ValidID(p.Tab) || len(p.Cols) > MaxSeries+2 || !live.ValidID(p.Page) || !ValidRange(p.Range) || min(p.OverR, p.OverC) < 0 {
		return bad
	}
	for _, id := range []string{p.R0, p.R1, p.C0, p.C1} {
		if !live.ValidID(id) {
			return bad
		}
	}
	for letters, id := range p.Cols {
		if !colRe.MatchString(letters) || !live.ValidID(id) {
			return bad
		}
	}
	return nil
}

// ValidRange reports whether s names cells of a sheet, such as B2, A1:C10 or Tab!A1:C10.
func ValidRange(s string) bool {
	m := rangeRe.FindStringSubmatch(s)
	return m != nil && (m[1] == "" || sheet.ValidTabName(m[1]))
}

func sameSource(a, b json.RawMessage) bool {
	var x, y *Source
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && equalSource(x, y)
}

func equalSource(a, b *Source) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.Series, y.Series = append([]string{}, x.Series...), append([]string{}, y.Series...)
	return reflect.DeepEqual(x, y)
}

// Binds lists the source pages the batch newly points cards at; a card that keeps its source binds nothing.
func Binds(read func(coll string) ([]live.Record, error), ops []live.Op) ([]string, error) {
	recs, err := read("cards")
	if err != nil {
		return nil, err
	}
	bound := map[string]json.RawMessage{}
	source := func(raw json.RawMessage) json.RawMessage {
		var c struct{ Source json.RawMessage }
		_ = json.Unmarshal(raw, &c)
		return c.Source
	}
	for _, r := range recs {
		bound[r.ID] = source(r.Data)
	}
	var out []string
	for _, o := range ops {
		if o.Coll != "cards" {
			continue
		}
		next := bound[o.ID]
		switch o.Op {
		case "delete":
			next = nil
		case "set":
			next = source(o.Data)
		case "patch":
			if raw, ok := o.Fields["source"]; ok {
				next = raw
			}
		}
		var s *Source
		if json.Unmarshal(next, &s) == nil && s != nil && !sameSource(bound[o.ID], next) && !slices.Contains(out, s.Page) {
			out = append(out, s.Page)
		}
		bound[o.ID] = next
	}
	return out, nil
}

// Stamp records who last pointed a card at its source, so every read can require that person's access too. A write that
// keeps the source keeps the binder, and a restore brings back the binder of its snapshot.
func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, _ time.Time) (map[string]json.RawMessage, error) {
	if merged == nil || op.Coll != "cards" || a.System() {
		return merged, nil
	}
	out := maps.Clone(merged)
	delete(out, "by")
	switch {
	case out["source"] == nil:
	case old != nil && sameSource(old["source"], out["source"]):
		if old["by"] != nil {
			out["by"] = old["by"]
		}
	case a.Restore:
		if merged["by"] != nil {
			out["by"] = merged["by"]
		}
	default:
		out["by"] = json.RawMessage(fmt.Sprint(a.ID))
	}
	return out, nil
}

// OwnerOnly keeps the "show data publicly" switch with the page owner.
func OwnerOnly(ops []live.Op) error {
	for _, o := range ops {
		if o.Coll == "settings" {
			return &live.RefusedError{IDs: []string{o.ID}, Reason: "chỉ chủ bảng điều khiển được bật hay tắt hiển thị dữ liệu công khai"}
		}
	}
	return nil
}

// PublicRecord hides where a card's numbers come from from public-link viewers; only how they are drawn stays.
func PublicRecord(r live.Record) live.Record {
	if r.Coll != "cards" || r.Deleted {
		return r
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(r.Data, &m) != nil {
		return r
	}
	var look struct {
		Chart string `json:"chart,omitempty"`
		Agg   string `json:"agg,omitempty"`
	}
	_ = json.Unmarshal(m["source"], &look)
	delete(m, "source")
	delete(m, "by")
	if look.Chart != "" || look.Agg != "" {
		b, err := json.Marshal(look)
		if err != nil {
			return r
		}
		m["source"] = b
	}
	b, err := json.Marshal(m)
	if err != nil {
		return r
	}
	r.Data = b
	return r
}

// Load reads a snapshot; cards come in reading order (top to bottom, left to right).
func Load(recs []live.Record) *Dashboard {
	d := &Dashboard{}
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		switch r.Coll {
		case "cards":
			var c Card
			if json.Unmarshal(r.Data, &c) == nil {
				c.ID = r.ID
				d.Cards = append(d.Cards, c)
			}
		case "settings":
			var s struct{ Public int }
			_ = json.Unmarshal(r.Data, &s)
			d.Public = r.ID == "main" && s.Public == 1
		}
	}
	slices.SortFunc(d.Cards, func(a, b Card) int {
		return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X), cmp.Compare(a.ID, b.ID))
	})
	return d
}

func Text(recs []live.Record) string {
	var parts []string
	for _, c := range Load(recs).Cards {
		parts = append(parts, c.Title, doc.PlainText(c.Body))
	}
	return live.JoinText(parts)
}

type seedCard struct {
	Card
	Text string `json:"text,omitempty"`
}

// ParseSeed reads dashboard.json: {"cards": [{type, x, y, w, h, title?, text? (inline Markdown for text cards)}]}.
func ParseSeed(b []byte) ([]live.Op, error) {
	var file struct {
		Cards []seedCard `json:"cards"`
	}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &file); err != nil {
			log.Printf("dashboard.json: %v; seeding an empty dashboard", err)
			file.Cards = nil
		}
	}
	ops := []live.Op{}
	for i, sc := range file.Cards[:min(len(file.Cards), MaxCards)] {
		c := sc.Card
		c.By, c.Source = 0, nil
		if c.Type == "text" && strings.TrimSpace(sc.Text) != "" {
			c.Body = doc.ParseInline(sc.Text)
		}
		data, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: fmt.Sprint("c", i+1), Data: data})
	}
	return ops, nil
}

package sheet

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	defaultChartW = 480
	defaultChartH = 300
)

type ChartSpec struct {
	Type  string `json:"type" jsonschema:"bar, line or pie"`
	Range string `json:"range" jsonschema:"cells such as A1:C9"`
	At    string `json:"at,omitempty" jsonschema:"top-left cell of the chart; default two columns right of the range"`
	W     int    `json:"w,omitempty" jsonschema:"width in px, 120-1600; default 480"`
	H     int    `json:"h,omitempty" jsonschema:"height in px, 120-1000; default 300"`
	Title string `json:"title,omitempty" jsonschema:"up to 100 characters"`
}

type ListSpec struct {
	Range string   `json:"range" jsonschema:"cells such as C2:C50"`
	List  []string `json:"list" jsonschema:"1-100 choices, each 1-100 characters"`
}

type CondSpec struct {
	Range  string `json:"range" jsonschema:"cells such as B2:B50"`
	Rule   string `json:"rule" jsonschema:"gt, lt, between, eq, text (contains, ignoring case) or scale (colour scale from white to style)"`
	Value  any    `json:"value,omitempty" jsonschema:"number for gt, lt and between; number or text for eq; text for text; none for scale"`
	Value2 any    `json:"value2,omitempty" jsonschema:"upper number for between"`
	Style  string `json:"style" jsonschema:"red, orange, yellow, green, blue, purple or gray"`
}

type SortSpec struct {
	Range string `json:"range" jsonschema:"rows to sort, such as A2:D40 or 2:40; whole rows move"`
	By    string `json:"by" jsonschema:"column letter of the sort key, such as B"`
	Desc  bool   `json:"desc,omitempty" jsonschema:"largest first; empty cells always go last"`
}

type ObjectOut struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind" jsonschema:"chart, validation or cond_format"`
	Tab    string   `json:"tab"`
	Range  string   `json:"range"`
	Type   string   `json:"type,omitempty"`
	At     string   `json:"at,omitempty"`
	W      int      `json:"w,omitempty"`
	H      int      `json:"h,omitempty"`
	Title  string   `json:"title,omitempty"`
	List   []string `json:"list,omitempty"`
	Rule   string   `json:"rule,omitempty"`
	Value  any      `json:"value,omitempty"`
	Value2 any      `json:"value2,omitempty"`
	Style  string   `json:"style,omitempty"`
}

var objectKinds = map[string]string{"charts": "chart", "validations": "validation", "condfmts": "cond_format"}

func (e *expander) cellRef(tab, s string, rangeOK bool) (string, int, int, error) {
	r0, c0, r1, c1, err := parseRange(s)
	if err == nil && (r0 == 0 || c0 == 0 || !rangeOK && (r0 != r1 || c0 != c1)) {
		err = fmt.Errorf("cần ô hoặc vùng ô như A1:C9, không nhận %q", s)
	}
	if err != nil {
		return "", 0, 0, err
	}
	if err := e.grow(tab, r1, c1); err != nil {
		return "", 0, 0, err
	}
	id, err := ToIDForm(e.g, tab, "="+strings.TrimSpace(s))
	if err == nil && strings.Contains(id, "t:") {
		err = errors.New("vùng ô phải nằm trên trang tính của thao tác")
	}
	return strings.TrimPrefix(id, "="), r0, c1, err
}

func (e *expander) addObject(coll string, m map[string]json.RawMessage) error {
	if err := validObject(coll, m); err != nil {
		return err
	}
	id, err := e.id()
	if err != nil {
		return err
	}
	return e.put(coll, id, m)
}

func (e *expander) addChart(tab string, sp ChartSpec) error {
	rng, r0, c1, err := e.cellRef(tab, sp.Range, true)
	if err != nil {
		return err
	}
	at := sp.At
	if at == "" {
		at = a1(r0, c1+2)
	}
	atID, _, _, err := e.cellRef(tab, at, false)
	if err != nil {
		return err
	}
	m := map[string]json.RawMessage{"tab": js(tab), "type": js(sp.Type), "range": js(rng), "at": js(atID),
		"w": js(cmp.Or(sp.W, defaultChartW)), "h": js(cmp.Or(sp.H, defaultChartH))}
	if sp.Title != "" {
		m["title"] = js(sp.Title)
	}
	return e.addObject("charts", m)
}

func (e *expander) addList(tab string, sp ListSpec) error {
	rng, _, _, err := e.cellRef(tab, sp.Range, true)
	if err != nil {
		return err
	}
	return e.addObject("validations", map[string]json.RawMessage{"tab": js(tab), "range": js(rng), "list": js(sp.List)})
}

func (e *expander) addCondFmt(tab string, sp CondSpec) error {
	rng, _, _, err := e.cellRef(tab, sp.Range, true)
	if err != nil {
		return err
	}
	m := map[string]json.RawMessage{"tab": js(tab), "range": js(rng), "rule": js(sp.Rule), "style": js(sp.Style)}
	if sp.Value != nil {
		m["a"] = js(sp.Value)
	}
	if sp.Value2 != nil {
		m["b"] = js(sp.Value2)
	}
	return e.addObject("condfmts", m)
}

func (e *expander) deleteObject(id string) error {
	for coll := range objectCaps {
		if m := e.get(coll, id); m != nil && !isOne(m["gone"]) {
			m["gone"] = js(1)
			return e.put(coll, id, m)
		}
	}
	return fmt.Errorf("không có biểu đồ, danh sách hay quy tắc nào mã %q", id)
}

func (g *Grid) objects() []ObjectOut {
	names := map[string]string{}
	for _, t := range g.tabs {
		names[t.ID] = t.Name
	}
	out := []ObjectOut{}
	for k, raw := range g.raw {
		kind, ok := objectKinds[k.coll]
		if !ok {
			continue
		}
		var d map[string]json.RawMessage
		if json.Unmarshal(raw, &d) != nil || isOne(d["gone"]) || names[str(d["tab"])] == "" {
			continue
		}
		tab := str(d["tab"])
		o := ObjectOut{ID: k.id, Kind: kind, Tab: names[tab], Range: strings.TrimPrefix(ToA1Form(g, tab, "="+str(d["range"])), "="),
			Type: str(d["type"]), Title: str(d["title"]), Rule: str(d["rule"]), Style: str(d["style"])}
		if at := str(d["at"]); at != "" {
			o.At = strings.TrimPrefix(ToA1Form(g, tab, "="+at), "=")
		}
		_ = json.Unmarshal(d["w"], &o.W)
		_ = json.Unmarshal(d["h"], &o.H)
		_ = json.Unmarshal(d["list"], &o.List)
		_ = json.Unmarshal(d["a"], &o.Value)
		_ = json.Unmarshal(d["b"], &o.Value2)
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b ObjectOut) int { return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.ID, b.ID)) })
	return out
}

var rowRefRe = regexp.MustCompile(`([{,]r:)([^,}]+)`)

func remapRows(cell json.RawMessage, to map[string]string) json.RawMessage {
	var c map[string]json.RawMessage
	var in string
	if json.Unmarshal(cell, &c) != nil || json.Unmarshal(c["in"], &in) != nil || !strings.HasPrefix(in, "=") {
		return cell
	}
	c["in"] = js(rowRefRe.ReplaceAllStringFunc(in, func(m string) string {
		p := rowRefRe.FindStringSubmatch(m)
		if id, ok := to[p[2]]; ok {
			return p[1] + id
		}
		return m
	}))
	return js(c)
}

func (e *expander) sortRows(tab string, sp SortSpec) error {
	r0, _, r1, _, _, err := e.area(tab, sp.Range)
	if err != nil {
		return err
	}
	col, row, ok := parseEnd(strings.TrimSpace(sp.By))
	colID, inside := e.g.ColID(tab, col)
	if !ok || row != 0 || !inside {
		return fmt.Errorf("cột sắp xếp %q không hợp lệ", sp.By)
	}
	n, _ := e.g.Extent(tab)
	if r1 = min(r1, n); r0 >= r1 {
		return nil
	}
	ids := slices.Clone(e.g.rows[tab].ids[r0-1 : r1])
	vals, err := evalBudget(context.Background(), e.g, time.Now())
	if err != nil {
		return err
	}
	src := slices.Clone(ids)
	slices.SortStableFunc(src, func(a, b string) int {
		return sortCmp(vals[CellKey{tab, a, colID}], vals[CellKey{tab, b, colID}], sp.Desc)
	})
	to, cells := map[string]string{}, map[string]map[string]json.RawMessage{}
	for i, id := range ids {
		to[src[i]] = id
		cells[id] = map[string]json.RawMessage{}
		for k, v := range e.get("rows", id) {
			if !rowFields[k] {
				cells[id][k] = v
			}
		}
	}
	for i, id := range ids {
		if src[i] == id {
			continue
		}
		row := e.get("rows", id)
		e.g.inputs[id] = map[string]any{}
		for k := range row {
			if !rowFields[k] {
				delete(row, k)
			}
		}
		for k, v := range cells[src[i]] {
			row[k] = remapRows(v, to)
			var c struct{ In any }
			if json.Unmarshal(row[k], &c) == nil && c.In != nil {
				e.g.inputs[id][k] = c.In
			}
		}
		if err := e.put("rows", id, row); err != nil {
			return err
		}
	}
	return nil
}

func sortCmp(a, b Value, desc bool) int {
	rank := func(v Value) int {
		return map[ValueKind]int{KindNum: 0, KindStr: 1, KindBool: 2, KindErr: 3}[v.Kind] + 4*boolInt(v.Kind == "" || v.Kind == KindEmpty)
	}
	if ra, rb := rank(a), rank(b); ra != rb || ra >= 4 {
		return cmp.Compare(ra, rb)
	}
	c := 0
	switch a.Kind {
	case KindNum:
		c = cmp.Compare(a.Num, b.Num)
	case KindStr:
		c = compareVietnamese(a.Str, b.Str)
	case KindBool:
		c = boolInt(a.Bool) - boolInt(b.Bool)
	default:
		c = strings.Compare(a.Err, b.Err)
	}
	if desc {
		return -c
	}
	return c
}

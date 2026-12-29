package sheet

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"teampages/internal/live"
)

// Kind is the spreadsheet live kind.
var Kind = live.Kind{Name: "sheet", Marker: "_rt/sheet@1.js", SeedFile: "sheet.json", Label: "Bảng tính",
	Colls:    []string{"meta", "tabs", "cols", "rows", "charts", "validations", "condfmts", "names", "protections", "pivots"},
	Validate: Validate, Limits: live.Limits{MaxRecords: MaxRecords, MaxBytes: 8 << 20}, Check: Check, ParseSeed: parseSeed,
	Reclaim: reclaimOps, Text: Text, Import: Import, OwnerOnly: OwnerOnly, Protected: Protected, Copy: copyRules,
	Reveals: reveals, Beside: beside, Shown: shownRecords}

// ErrOutside means an address is well formed but beyond the tab's extent.
var ErrOutside = errors.New("ô nằm ngoài phạm vi trang tính")

// place is the shape shared by tabs, cols and rows that the grid and Check need.
type place struct {
	name, tab, at string
	gone, frozen  bool
}

// decode reads exact keys, as Validate and the browser do; struct decoding would also match "Gone".
func decode(r live.Record) place {
	var d map[string]json.RawMessage
	_ = json.Unmarshal(r.Data, &d) // records passed Validate; a bad one reads as empty
	return place{str(d["name"]), str(d["tab"]), str(d["at"]), isOne(d["gone"]), isOne(d["frozen"])}
}

// nameKey makes tab names compare case-insensitively, as Excel does.
func nameKey(name string) string { return strings.ToLower(name) }

// Check enforces the page-level sheet rules on the merged batch; it reads only collections the batch touches.
func Check(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	colOps, tabOps, nameOps := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, o := range ops {
		switch o.Coll {
		case "tabs":
			tabOps[o.ID] = true
		case "cols":
			colOps[o.ID] = true
		case "names":
			nameOps[o.ID] = true
		}
	}
	if err := checkObjectCaps(read, ops); err != nil {
		return err
	}
	if err := checkNames(read, nameOps); err != nil {
		return err
	}
	if len(tabOps) > 0 {
		tabs, err := read("tabs")
		if err != nil {
			return err
		}
		names := map[string]string{}
		for _, r := range tabs {
			p := decode(r)
			if p.gone {
				continue
			}
			key := nameKey(p.name)
			if other, dup := names[key]; dup {
				return &live.RefusedError{IDs: batchIDs(tabOps, other, r.ID), Reason: fmt.Sprintf("tên trang tính %q đã có", p.name)}
			}
			names[key] = r.ID
		}
		if len(names) > MaxTabs {
			return fmt.Errorf("%w: tối đa %d trang tính", live.ErrLimit, MaxTabs)
		}
	}
	if len(colOps) > 0 {
		cols, err := read("cols")
		if err != nil {
			return err
		}
		count, touched := map[string]int{}, map[string]bool{}
		for _, r := range cols {
			p := decode(r)
			if p.gone {
				continue
			}
			count[p.tab]++
			if colOps[r.ID] {
				touched[p.tab] = true
			}
		}
		for tab := range touched {
			if count[tab] > MaxCols {
				return fmt.Errorf("%w: tối đa %d cột mỗi trang tính", live.ErrLimit, MaxCols)
			}
		}
	}
	return nil
}

func checkNames(read func(coll string) ([]live.Record, error), nameOps map[string]bool) error {
	if len(nameOps) == 0 {
		return nil
	}
	recs, err := read("names")
	if err != nil {
		return err
	}
	seen := map[string]string{}
	for _, r := range recs {
		var d map[string]json.RawMessage
		if r.Deleted || json.Unmarshal(r.Data, &d) != nil || isOne(d["gone"]) {
			continue
		}
		name := str(d["name"])
		key := strings.ToUpper(name)
		if other, dup := seen[key]; dup {
			return &live.RefusedError{IDs: batchIDs(nameOps, other, r.ID), Reason: fmt.Sprintf("tên vùng %q đã có", name)}
		}
		seen[key] = r.ID
	}
	return nil
}

// batchIDs keeps the ids the batch wrote, so the client rolls back only its own ops.
func batchIDs(inBatch map[string]bool, ids ...string) []string {
	out := slices.DeleteFunc(ids, func(id string) bool { return !inBatch[id] })
	if len(out) == 0 { // an old duplicate: blame the whole batch
		return slices.Sorted(maps.Keys(inBatch))
	}
	return out
}

// Tab is a non-gone tab.
type Tab struct {
	ID, Name string
	Frozen   bool
}

// Grid is a read-only view of a sheet: tab order and row/column ranks, gone records excluded.
type Grid struct {
	tabs               []Tab
	rows, cols         map[string]*axis          // by tab id
	inputs             map[string]map[string]any // row id -> col id -> cell "in"
	goneRows, goneCols map[string]entry          // kept so a range can shrink past them
	tz                 string
	raw                map[rkey]json.RawMessage // every live record's data, for edits
	names              map[string]*refTok
	nameIDs            map[string]string
}

type rkey struct{ coll, id string }

// axis holds one tab's rows or columns in rank order.
type axis struct {
	ids  []string
	ats  []string
	rank map[string]int // id -> 1-based rank
}

type entry struct{ id, at, tab string }

// Load builds a grid from a snapshot; deleted records are ignored.
func Load(records []live.Record) *Grid { return load(records, true) }

func load(records []live.Record, withInputs bool) *Grid {
	var order []string
	tabs := map[string]Tab{}
	ents := map[string]map[string][]entry{"rows": {}, "cols": {}}
	g := &Grid{rows: map[string]*axis{}, cols: map[string]*axis{}, inputs: map[string]map[string]any{},
		goneRows: map[string]entry{}, goneCols: map[string]entry{}, raw: map[rkey]json.RawMessage{},
		names: map[string]*refTok{}, nameIDs: map[string]string{}}
	gone := map[string]map[string]entry{"rows": g.goneRows, "cols": g.goneCols}
	for _, r := range records {
		if r.Deleted {
			continue
		}
		g.raw[rkey{r.Coll, r.ID}] = r.Data
		switch r.Coll {
		case "meta":
			var m map[string]json.RawMessage
			if r.ID == "sheet" && json.Unmarshal(r.Data, &m) == nil {
				_ = json.Unmarshal(m["tabs"], &order)
				_ = json.Unmarshal(m["tz"], &g.tz)
			}
		case "tabs":
			if p := decode(r); !p.gone {
				tabs[r.ID] = Tab{ID: r.ID, Name: p.name, Frozen: p.frozen}
			}
		case "names":
			g.addName(r)
		case "rows", "cols":
			p := decode(r)
			if p.gone {
				gone[r.Coll][r.ID] = entry{r.ID, p.at, p.tab}
				continue
			}
			ents[r.Coll][p.tab] = append(ents[r.Coll][p.tab], entry{r.ID, p.at, p.tab})
			if withInputs && r.Coll == "rows" {
				g.inputs[r.ID] = rowInputs(r.Data)
			}
		}
	}

	listed := map[string]bool{}
	for _, id := range order {
		if t, ok := tabs[id]; ok && !listed[id] {
			g.tabs = append(g.tabs, t)
			listed[id] = true
		}
	}
	// Tabs missing from meta.tabs (a concurrent add) go last, by id.
	for _, id := range slices.Sorted(maps.Keys(tabs)) {
		if !listed[id] {
			g.tabs = append(g.tabs, tabs[id])
		}
	}
	for _, t := range g.tabs {
		g.rows[t.ID] = newAxis(ents["rows"][t.ID])
		g.cols[t.ID] = newAxis(ents["cols"][t.ID])
	}
	return g
}

// addName keeps the lowest record id when two live names collide.
func (g *Grid) addName(r live.Record) {
	var d map[string]json.RawMessage
	if json.Unmarshal(r.Data, &d) != nil || isOne(d["gone"]) {
		return
	}
	key := strings.ToUpper(str(d["name"]))
	toks, err := lex("="+str(d["range"]), true)
	if err != nil || len(toks) != 2 || toks[0].kind != tRef || toks[0].ref.hasTab {
		return
	}
	if id, ok := g.nameIDs[key]; ok && id < r.ID {
		return
	}
	ref := toks[0].ref
	ref.sheet, ref.hasTab = str(d["tab"]), true
	g.names[key], g.nameIDs[key] = ref, r.ID
}

// newAxis ranks by at, ties broken by id.
func newAxis(es []entry) *axis {
	slices.SortFunc(es, func(a, b entry) int { return cmp.Or(strings.Compare(a.at, b.at), strings.Compare(a.id, b.id)) })
	a := &axis{ids: make([]string, len(es)), ats: make([]string, len(es)), rank: make(map[string]int, len(es))}
	for i, e := range es {
		a.ids[i], a.ats[i], a.rank[e.id] = e.id, e.at, i+1
	}
	return a
}

// rowInputs reads each cell's "in" by exact key, as decode does.
func rowInputs(data json.RawMessage) map[string]any {
	var d map[string]json.RawMessage
	_ = json.Unmarshal(data, &d)
	out := make(map[string]any, len(d))
	for k, raw := range d {
		if k == "tab" || k == "at" || k == "h" || k == "gone" {
			continue
		}
		var c map[string]json.RawMessage
		var in any
		if json.Unmarshal(raw, &c) == nil && c["in"] != nil && json.Unmarshal(c["in"], &in) == nil && in != nil {
			out[k] = in
		}
	}
	return out
}

// Tabs returns the non-gone tabs in meta.tabs order, unlisted ones last.
func (g *Grid) Tabs() []Tab { return slices.Clone(g.tabs) }

// TabByName finds a non-gone tab, ignoring case as Check does.
func (g *Grid) TabByName(name string) (Tab, bool) {
	for _, t := range g.tabs {
		if nameKey(t.Name) == nameKey(name) {
			return t, true
		}
	}
	return Tab{}, false
}

// Extent is the number of rows and columns of a tab; 0, 0 for an unknown or gone tab.
func (g *Grid) Extent(tab string) (rows, cols int) {
	if r, ok := g.rows[tab]; ok {
		return len(r.ids), len(g.cols[tab].ids)
	}
	return 0, 0
}

// RowID returns the id of the row at 1-based rank n.
func (g *Grid) RowID(tab string, n int) (string, bool) { return at(g.rows[tab], n) }

// ColID returns the id of the column at 1-based rank n.
func (g *Grid) ColID(tab string, n int) (string, bool) { return at(g.cols[tab], n) }

func at(a *axis, n int) (string, bool) {
	if a == nil || n < 1 || n > len(a.ids) {
		return "", false
	}
	return a.ids[n-1], true
}

// A1 returns a cell's address such as "B2", or "" when the row or column is gone or unknown.
func (g *Grid) A1(tab, rowID, colID string) string {
	r, c := g.rows[tab], g.cols[tab]
	if r == nil || r.rank[rowID] == 0 || c.rank[colID] == 0 {
		return ""
	}
	return fmt.Sprintf("%s%d", colName(c.rank[colID]), r.rank[rowID])
}

// Parse resolves a single-cell address ("B2", "$B$2", "aa10") to ids; ErrOutside when beyond the extent.
func (g *Grid) Parse(tab, a1 string) (rowID, colID string, err error) {
	col, row, ok := parseA1(a1)
	if !ok {
		return "", "", fmt.Errorf("địa chỉ ô %q không hợp lệ", a1)
	}
	if g.rows[tab] == nil {
		return "", "", errors.New("không có trang tính này")
	}
	r, okR := g.RowID(tab, row)
	c, okC := g.ColID(tab, col)
	if !okR || !okC {
		return "", "", fmt.Errorf("%w: %s", ErrOutside, a1)
	}
	return r, c, nil
}

// colName turns 1 into "A" and 27 into "AA".
func colName(n int) string {
	var b []byte
	for ; n > 0; n = (n - 1) / 26 {
		b = append(b, byte('A'+(n-1)%26))
	}
	slices.Reverse(b)
	return string(b)
}

// parseA1 reads [$]letters[$]digits; up to 3 letters and 7 digits keep the numbers small.
func parseA1(s string) (col, row int, ok bool) {
	i := 0
	if i < len(s) && s[i] == '$' {
		i++
	}
	start := i
	for i < len(s) && i-start < 4 && isLetter(s[i]) {
		col = col*26 + int(s[i]|0x20-'a') + 1
		i++
	}
	if i == start || i-start > 3 {
		return 0, 0, false
	}
	if i < len(s) && s[i] == '$' {
		i++
	}
	start = i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		row = row*10 + int(s[i]-'0')
		i++
	}
	if i != len(s) || i == start || i-start > 7 || row == 0 {
		return 0, 0, false
	}
	return col, row, true
}

func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

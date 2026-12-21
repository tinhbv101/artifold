package sheet

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
)

const (
	maxPivotRows    = 1000
	maxPivotColKeys = 50
	pivotTotal      = "Tổng cộng"
	pivotBlank      = "(trống)"
)

var pivotFnLabels = map[string]string{"sum": "Tổng", "count": "Số lượng", "avg": "Trung bình", "min": "Nhỏ nhất", "max": "Lớn nhất"}

type pivotAcc struct {
	records, filled, nums int
	sum, lo, hi           float64
}

func (a *pivotAcc) add(v Value) {
	a.records++
	if v.Kind != KindEmpty && v.Kind != "" {
		a.filled++
	}
	if v.Kind == KindNum {
		if a.nums == 0 {
			a.lo, a.hi = v.Num, v.Num
		}
		a.nums++
		a.sum += v.Num
		a.lo, a.hi = math.Min(a.lo, v.Num), math.Max(a.hi, v.Num)
	}
}

func (a *pivotAcc) value(fn string) Value {
	if a == nil || a.records == 0 {
		return empty
	}
	switch fn {
	case "sum":
		return numV(a.sum)
	case "count":
		return numV(float64(a.filled))
	}
	if a.nums == 0 {
		return empty
	}
	switch fn {
	case "avg":
		return numV(a.sum / float64(a.nums))
	case "min":
		return numV(a.lo)
	}
	return numV(a.hi)
}

type pivotKey struct {
	key  string
	vals []Value
}

// PivotTable computes a pivot record from computed values: a header row, one row per row key sorted in Vietnamese
// order, and totals; nil when its range or every value field is gone.
func (g *Grid) PivotTable(vals map[CellKey]Value, d map[string]json.RawMessage) [][]Value {
	tab := str(d["tab"])
	toks, err := lex("="+str(d["range"]), true)
	if err != nil || len(toks) != 2 || toks[0].kind != tRef {
		return nil
	}
	s, ok := g.resolve(tab, toks[0].ref)
	if !ok {
		return nil
	}
	inRange := func(id string) int {
		if n := g.cols[tab].rank[id]; n >= s.c0 && n <= s.c1 {
			return n
		}
		return 0
	}
	fields := func(f string) []int {
		var ids []string
		_ = json.Unmarshal(d[f], &ids)
		var out []int
		for _, id := range ids {
			if n := inRange(id); n > 0 {
				out = append(out, n)
			}
		}
		return out
	}
	rowF, colF := fields("rows"), fields("cols")
	var raw []struct{ C, Fn string }
	_ = json.Unmarshal(d["vals"], &raw)
	type valF struct {
		col int
		fn  string
	}
	var valFs []valF
	for _, v := range raw {
		if n := inRange(v.C); n > 0 && pivotFnLabels[v.Fn] != "" {
			valFs = append(valFs, valF{n, v.Fn})
		}
	}
	if len(valFs) == 0 {
		return nil
	}
	at := func(r, c int) Value {
		rid, _ := g.RowID(tab, r)
		cid, _ := g.ColID(tab, c)
		if v, ok := vals[CellKey{tab, rid, cid}]; ok {
			return v
		}
		return empty
	}
	label := func(c int) string {
		if t := toStr(at(s.r0, c)); t != "" {
			return t
		}
		return "Cột " + colName(c)
	}
	keyOf := func(r int, cols []int) pivotKey {
		k := pivotKey{}
		var b strings.Builder
		for _, c := range cols {
			v := at(r, c)
			k.vals = append(k.vals, v)
			b.WriteString(uniqueKey(v))
			b.WriteByte(0)
		}
		k.key = b.String()
		return k
	}
	rowKeys, colKeys := map[string]pivotKey{}, map[string]pivotKey{}
	accs := map[[3]string]*pivotAcc{}
	acc := func(rk, ck string, vi int) *pivotAcc {
		k := [3]string{rk, ck, string(rune('0' + vi))}
		if accs[k] == nil {
			accs[k] = &pivotAcc{}
		}
		return accs[k]
	}
	for r := s.r0 + 1; r <= s.r1; r++ {
		blank := true
		for c := s.c0; c <= s.c1 && blank; c++ {
			blank = at(r, c).Kind == KindEmpty
		}
		if blank {
			continue
		}
		rk, ck := keyOf(r, rowF), keyOf(r, colF)
		rowKeys[rk.key], colKeys[ck.key] = rk, ck
		for vi, v := range valFs {
			x := at(r, v.col)
			for _, rkey := range []string{rk.key, "*"} {
				for _, ckey := range []string{ck.key, "*"} {
					acc(rkey, ckey, vi).add(x)
				}
			}
		}
	}
	rks, cks := sortedPivotKeys(rowKeys, maxPivotRows), sortedPivotKeys(colKeys, maxPivotColKeys)
	if len(rowF) == 0 {
		rks = []pivotKey{{}}
	}
	if len(colF) == 0 {
		cks = []pivotKey{{}}
	}
	valLabel := func(v valF) string { return pivotFnLabels[v.fn] + " " + label(v.col) }
	var header []Value
	for _, c := range rowF {
		header = append(header, strV(label(c)))
	}
	type column struct {
		ck string
		vi int
	}
	var columns []column
	for _, ck := range cks {
		for vi, v := range valFs {
			name := valLabel(v)
			if len(colF) > 0 {
				parts := make([]string, len(ck.vals))
				for i, x := range ck.vals {
					parts[i] = toStr(keyCell(x))
				}
				name = strings.Join(parts, " / ")
				if len(valFs) > 1 {
					name += " · " + valLabel(v)
				}
			}
			header = append(header, strV(name))
			columns = append(columns, column{ck.key, vi})
		}
	}
	if len(colF) > 0 {
		for vi, v := range valFs {
			name := pivotTotal
			if len(valFs) > 1 {
				name += " · " + valLabel(v)
			}
			header = append(header, strV(name))
			columns = append(columns, column{"*", vi})
		}
	}
	out := [][]Value{header}
	line := func(lead []Value, rk string) []Value {
		row := slices.Clone(lead)
		for _, col := range columns {
			row = append(row, accs[[3]string{rk, col.ck, string(rune('0' + col.vi))}].value(valFs[col.vi].fn))
		}
		return row
	}
	for _, rk := range rks {
		lead := make([]Value, len(rk.vals))
		for i, x := range rk.vals {
			lead[i] = keyCell(x)
		}
		key := rk.key
		if len(rowF) == 0 {
			key = "*"
		}
		out = append(out, line(lead, key))
	}
	if len(rowF) > 0 {
		lead := make([]Value, len(rowF))
		lead[0] = strV(pivotTotal)
		for i := 1; i < len(lead); i++ {
			lead[i] = empty
		}
		out = append(out, line(lead, "*"))
	}
	return out
}

func keyCell(v Value) Value {
	if v.Kind == KindEmpty || v.Kind == "" {
		return strV(pivotBlank)
	}
	return v
}

func sortedPivotKeys(m map[string]pivotKey, limit int) []pivotKey {
	out := make([]pivotKey, 0, len(m))
	for _, k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b pivotKey) int {
		for i := range a.vals {
			if c := sortValCmp(a.vals[i], b.vals[i], false); c != 0 {
				return c
			}
		}
		return strings.Compare(a.key, b.key)
	})
	return out[:min(len(out), limit)]
}

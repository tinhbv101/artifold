package sheet

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// array is a rows × cols block of values, row by row.
type array struct {
	rows, cols int
	v          []Value
}

func (a array) at(r, c int) Value { return a.v[r*a.cols+c] }

func scalar(v Value) array { return array{1, 1, []Value{v}} }

type arrayFunction struct {
	min, max int
	f        func(ev *evaluator, args []*node) (array, Value)
}

// arrayFuncs spill when they are a formula's root; elsewhere only array functions and aggregates take them, else #VALUE!.
var arrayFuncs map[string]arrayFunction

func init() {
	arrayFuncs = map[string]arrayFunction{
		"FILTER": {2, 3, fnFilter},
		"SORT":   {1, 4, fnSort},
		"UNIQUE": {1, 3, fnUnique},
	}
}

func sortAnchors(as []*cell) {
	slices.SortFunc(as, func(a, b *cell) int { return cmp.Or(cmp.Compare(a.r, b.r), cmp.Compare(a.c, b.c)) })
}

// anchorEdges adds, for each range a formula reads, every other anchor at or above-left of the range's bottom-right
// corner: its spill may land inside, so it is computed first and a loop through it is a cycle.
func anchorEdges(c *cell) []*rangeRef {
	out := c.refs
	seen := map[*cell]bool{}
	for _, rr := range c.refs {
		for _, a := range rr.sc.anchors {
			if a.r > rr.r1 {
				break
			}
			if a != c && a.c <= rr.c1 && !seen[a] {
				seen[a] = true
				out = append(out, &rangeRef{sc: a.sc, r0: a.r, r1: a.r, c0: a.c, c1: a.c, ok: true})
			}
		}
	}
	return out
}

// anchorValue computes an anchor's array and spills it, or gives #SPILL! when another input or the tab's edge is in the way.
func (ev *evaluator) anchorValue(c *cell) Value {
	a, e := ev.callArray(c.f)
	if isErr(e) {
		return e
	}
	sc := c.sc
	if c.r+a.rows > len(sc.rowIDs) || c.c+a.cols > len(sc.colIDs) {
		return errV("#SPILL!")
	}
	for r := c.r; r < c.r+a.rows; r++ {
		for k := c.c; k < c.c+a.cols; k++ {
			ev.tick()
			if d := sc.at(r, k); d != nil && d != c && (d.f != nil || d.val.Kind != KindEmpty) {
				return errV("#SPILL!")
			}
		}
	}
	c.spill = &a
	return a.at(0, 0)
}

// spillAt is the value a spill puts in an inputless cell; the first anchor in row-major order wins.
func (ev *evaluator) spillAt(sc *sheetCells, r, c int) Value {
	for _, a := range sc.anchors {
		if a.r > r {
			break
		}
		if a.c > c || a.state == 1 {
			continue
		}
		ev.value(a)
		if s := a.spill; s != nil && r < a.r+s.rows && c < a.c+s.cols {
			return spilled(s.at(r-a.r, c-a.c))
		}
	}
	return empty
}

func spilled(v Value) Value {
	if v.Kind == KindEmpty {
		return numV(0)
	}
	return v
}

// spills adds each spilled cell to out, the first anchor in row-major order winning an overlap.
func (ev *evaluator) spills(sc *sheetCells, out map[CellKey]Value) {
	taken := map[[2]int]bool{}
	for _, a := range sc.anchors {
		s := a.spill
		if s == nil {
			continue
		}
		for r := 0; r < s.rows; r++ {
			for k := 0; k < s.cols; k++ {
				pos := [2]int{a.r + r, a.c + k}
				if (r == 0 && k == 0) || taken[pos] {
					continue
				}
				taken[pos] = true
				out[CellKey{sc.id, sc.rowIDs[pos[0]], sc.colIDs[pos[1]]}] = spilled(s.at(r, k))
			}
		}
	}
}

// isArrayCall reports whether n calls FILTER, SORT or UNIQUE; aggregate functions read such an argument like a range.
func isArrayCall(n *node) bool { return n.kind == nCall && arrayFuncs[n.str].f != nil }

func (ev *evaluator) callArray(n *node) (array, Value) {
	fn := arrayFuncs[n.str]
	if len(n.args) < fn.min || len(n.args) > fn.max {
		return array{}, errV("#VALUE!")
	}
	return fn.f(ev, n.args)
}

// arr evaluates a node as an array: ranges, array functions, and element-wise operators over them.
func (ev *evaluator) arr(n *node) (array, Value) {
	ev.tick()
	switch n.kind {
	case nRef:
		rr := n.res
		if !rr.ok {
			return array{}, errV("#REF!")
		}
		a := array{rows: rr.rows(), cols: rr.cols(), v: make([]Value, 0, rr.rows()*rr.cols())}
		ev.each(rr, func(v Value) bool {
			a.v = append(a.v, v)
			return true
		})
		return a, Value{}
	case nCall:
		if arrayFuncs[n.str].f != nil {
			return ev.callArray(n)
		}
	case nBin:
		l, e := ev.arr(n.args[0])
		if isErr(e) {
			return l, e
		}
		r, e := ev.arr(n.args[1])
		if isErr(e) {
			return r, e
		}
		return ev.broadcast(n.str, l, r)
	case nNeg, nPct, nPlus:
		a, e := ev.arr(n.args[0])
		if isErr(e) {
			return a, e
		}
		out := array{a.rows, a.cols, make([]Value, len(a.v))}
		for i, v := range a.v {
			out.v[i] = unaryValue(n.kind, v)
		}
		return out, Value{}
	}
	return scalar(ev.eval(n)), Value{}
}

func unaryValue(kind nodeKind, v Value) Value {
	if kind == nPlus {
		return v
	}
	x, e := toNum(v)
	if isErr(e) {
		return e
	}
	if kind == nNeg {
		return numV(-x)
	}
	return numV(x / 100)
}

// broadcast applies op element-wise; a 1×1 side repeats, other shapes must match.
func (ev *evaluator) broadcast(op string, l, r array) (array, Value) {
	rows, cols := l.rows, l.cols
	if l.rows*l.cols == 1 {
		rows, cols = r.rows, r.cols
	} else if r.rows*r.cols != 1 && (r.rows != l.rows || r.cols != l.cols) {
		return array{}, errV("#VALUE!")
	}
	out := array{rows, cols, make([]Value, rows*cols)}
	pick := func(a array, i int) Value {
		if len(a.v) == 1 {
			return a.v[0]
		}
		return a.v[i]
	}
	for i := range out.v {
		out.v[i] = ev.bin(op, pick(l, i), pick(r, i))
	}
	return out, Value{}
}

// optBool reads an optional TRUE/FALSE argument; missing is false.
func (ev *evaluator) optBool(args []*node, i int) (bool, Value) {
	if i >= len(args) || args[i].kind == nMissing {
		return false, Value{}
	}
	return toBool(ev.eval(args[i]))
}

// optInt reads an optional whole-number argument.
func (ev *evaluator) optInt(args []*node, i, def int) (int, Value) {
	if i >= len(args) || args[i].kind == nMissing {
		return def, Value{}
	}
	return ev.int(args[i])
}

func fnFilter(ev *evaluator, args []*node) (array, Value) {
	a, e := ev.arr(args[0])
	if isErr(e) {
		return a, e
	}
	inc, e := ev.arr(args[1])
	if isErr(e) {
		return inc, e
	}
	byRow := inc.cols == 1 && inc.rows == a.rows
	if !byRow && (inc.rows != 1 || inc.cols != a.cols) {
		return array{}, errV("#VALUE!")
	}
	var keep []int
	for i, v := range inc.v {
		b, e := toBool(v)
		if isErr(e) {
			return array{}, e
		}
		if b {
			keep = append(keep, i)
		}
	}
	if len(keep) == 0 {
		if len(args) == 3 && args[2].kind != nMissing {
			return ev.arr(args[2])
		}
		return array{}, errV("#CALC!")
	}
	if byRow {
		return pickRows(a, keep), Value{}
	}
	return transpose(pickRows(transpose(a), keep)), Value{}
}

func pickRows(a array, rows []int) array {
	out := array{len(rows), a.cols, make([]Value, 0, len(rows)*a.cols)}
	for _, r := range rows {
		out.v = append(out.v, a.v[r*a.cols:(r+1)*a.cols]...)
	}
	return out
}

func transpose(a array) array {
	out := array{a.cols, a.rows, make([]Value, len(a.v))}
	for r := 0; r < a.rows; r++ {
		for c := 0; c < a.cols; c++ {
			out.v[c*a.rows+r] = a.v[r*a.cols+c]
		}
	}
	return out
}

func fnSort(ev *evaluator, args []*node) (array, Value) {
	a, e := ev.arr(args[0])
	if isErr(e) {
		return a, e
	}
	idx, e := ev.optInt(args, 1, 1)
	if isErr(e) {
		return array{}, e
	}
	order, e := ev.optInt(args, 2, 1)
	if isErr(e) {
		return array{}, e
	}
	byCol, e := ev.optBool(args, 3)
	if isErr(e) {
		return array{}, e
	}
	if byCol {
		a = transpose(a)
	}
	if idx < 1 || idx > a.cols || order != 1 && order != -1 {
		return array{}, errV("#VALUE!")
	}
	rows := make([]int, a.rows)
	for i := range rows {
		rows[i] = i
	}
	ev.charge(a.rows * compareCost)
	slices.SortStableFunc(rows, func(x, y int) int { return sortValCmp(a.at(x, idx-1), a.at(y, idx-1), order == -1) })
	out := pickRows(a, rows)
	if byCol {
		out = transpose(out)
	}
	return out, Value{}
}

var sortRank = map[ValueKind]int{KindNum: 0, KindStr: 1, KindBool: 2, KindErr: 3}

// sortValCmp orders numbers, text (Vietnamese), booleans, errors; descending reverses that, and empty is always last.
func sortValCmp(a, b Value, desc bool) int {
	ea, eb := a.Kind == KindEmpty, b.Kind == KindEmpty
	if ea || eb {
		return boolInt(ea) - boolInt(eb)
	}
	c := sortRank[a.Kind] - sortRank[b.Kind]
	if c == 0 {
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
	}
	if desc {
		return -c
	}
	return c
}

func fnUnique(ev *evaluator, args []*node) (array, Value) {
	a, e := ev.arr(args[0])
	if isErr(e) {
		return a, e
	}
	byCol, e := ev.optBool(args, 1)
	if isErr(e) {
		return array{}, e
	}
	once, e := ev.optBool(args, 2)
	if isErr(e) {
		return array{}, e
	}
	if byCol {
		a = transpose(a)
	}
	keys := make([]string, a.rows)
	count := map[string]int{}
	for r := range keys {
		var b strings.Builder
		for c := 0; c < a.cols; c++ {
			b.WriteString(uniqueKey(a.at(r, c)))
			b.WriteByte(0)
		}
		keys[r] = b.String()
		count[keys[r]]++
	}
	ev.charge(len(a.v) * compareCost)
	var rows []int
	seen := map[string]bool{}
	for r, k := range keys {
		if !seen[k] && (!once || count[k] == 1) {
			rows = append(rows, r)
		}
		seen[k] = true
	}
	if len(rows) == 0 {
		return array{}, errV("#CALC!")
	}
	out := pickRows(a, rows)
	if byCol {
		out = transpose(out)
	}
	return out, Value{}
}

// uniqueKey is equal for values UNIQUE treats as one: numbers to 15 digits, text ignoring case.
func uniqueKey(v Value) string {
	switch v.Kind {
	case KindNum:
		x := round15(v.Num)
		if x == 0 {
			x = 0
		}
		return "n" + strconv.FormatFloat(x, 'g', -1, 64)
	case KindStr:
		return "s" + strings.ToLower(v.Str)
	case KindBool:
		return "b" + toStr(v)
	case KindErr:
		return "e" + v.Err
	}
	return "z"
}

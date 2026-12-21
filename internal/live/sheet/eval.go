package sheet

import (
	"context"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8" // TODAY() must agree with the browser even where the host has no zoneinfo
)

// DefaultTZ is used when meta.tz is absent or unknown.
const DefaultTZ = "Asia/Ho_Chi_Minh"

// ValueKind is the type of a computed cell value.
type ValueKind string

const (
	KindNum   ValueKind = "num"
	KindStr   ValueKind = "str"
	KindBool  ValueKind = "bool"
	KindErr   ValueKind = "err"
	KindEmpty ValueKind = "empty"
)

// Value is a computed cell value; Err holds an error code such as "#REF!".
type Value struct {
	Kind ValueKind
	Num  float64
	Str  string
	Bool bool
	Err  string
}

// CellKey addresses a cell by ids.
type CellKey struct{ Tab, Row, Col string }

func numV(x float64) Value {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return errV("#NUM!")
	}
	return Value{Kind: KindNum, Num: x}
}
func strV(s string) Value    { return Value{Kind: KindStr, Str: s} }
func boolV(b bool) Value     { return Value{Kind: KindBool, Bool: b} }
func errV(code string) Value { return Value{Kind: KindErr, Err: code} }

var empty = Value{Kind: KindEmpty}

type cell struct {
	in        any
	f         *node
	val       Value
	state     uint8 // 0 pending, 1 evaluating, 2 done
	r, c      int   // 0-based ranks
	sc        *sheetCells
	refs      []*rangeRef // resolved references, walked lazily by markCycles
	index     int         // Tarjan
	low       int
	onStack   bool
	selfCycle bool
	anchor    bool
	spill     *array
}

// sheetCells holds one tab's cells by 0-based rank.
type sheetCells struct {
	id             string
	rowIDs, colIDs []string
	cells          [][]*cell
	formulas       []*cell
	anchors        []*cell
}

func (sc *sheetCells) at(r, c int) *cell {
	if r < len(sc.cells) && sc.cells[r] != nil && c < len(sc.cells[r]) {
		return sc.cells[r][c]
	}
	return nil
}

// rangeRef is a reference resolved to 0-based inclusive ranks.
type rangeRef struct {
	sc             *sheetCells
	r0, r1, c0, c1 int
	ok             bool
}

func (rr *rangeRef) rows() int { return rr.r1 - rr.r0 + 1 }
func (rr *rangeRef) cols() int { return rr.c1 - rr.c0 + 1 }

type evaluator struct {
	g      *Grid
	sheets map[string]*sheetCells
	now    time.Time
	ctx    context.Context
	steps  int // work done: cell visits, nodes, weighted comparisons
	next   int // steps at which to check the limit and ctx again
	limit  int
}

// maxEvalSteps bounds one server-side evaluation: ~10 ns a step at worst, so ~1.5 s; a 10k-row running total needs 100M.
var maxEvalSteps = 150_000_000 // a var so tests can lower it

// ErrHeavy means a server-side evaluation ran past maxEvalSteps.
var ErrHeavy = errors.New("Bảng tính quá nặng để tính trên máy chủ — hãy thu hẹp các vùng công thức tham chiếu (như cả cột trong SUMIF) rồi thử lại")

// abort carries an error out of the evaluator's recursion; evalBudget recovers it.
type abort struct{ err error }

// compareCost weighs one criterion or lookup comparison (round15 on both sides) against a plain cell visit.
const compareCost = 30

func (ev *evaluator) tick() { ev.charge(1) }

// charge stays small enough to inline; the check runs every 64k steps.
func (ev *evaluator) charge(n int) {
	ev.steps += n
	if ev.steps >= ev.next {
		ev.check()
	}
}

func (ev *evaluator) check() {
	ev.next = ev.steps + 1<<16
	if ev.steps > ev.limit {
		panic(abort{ErrHeavy})
	}
	if err := ev.ctx.Err(); err != nil {
		panic(abort{err})
	}
}

// Location returns the sheet's time zone, falling back to DefaultTZ.
func location(tz string) *time.Location {
	if tz != "" && tz != "Local" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	loc, _ := time.LoadLocation(DefaultTZ)
	return loc
}

// Eval computes every cell that has an input, with no work limit. Cycles are found on the static reference
// graph, so a cell in a cycle is #CYCLE! whatever branch an IF or IFERROR takes.
func Eval(g *Grid, now time.Time) map[CellKey]Value {
	return eval(context.Background(), g, now, math.MaxInt)
}

// evalBudget is Eval for the server: it stops with ErrHeavy past maxEvalSteps, or with ctx's error.
func evalBudget(ctx context.Context, g *Grid, now time.Time) (out map[CellKey]Value, err error) {
	defer func() {
		if r := recover(); r != nil {
			a, ok := r.(abort)
			if !ok {
				panic(r)
			}
			out, err = nil, a.err
		}
	}()
	return eval(ctx, g, now, maxEvalSteps), nil
}

func eval(ctx context.Context, g *Grid, now time.Time, limit int) map[CellKey]Value {
	ev := &evaluator{g: g, sheets: map[string]*sheetCells{}, now: now.In(location(g.tz)), ctx: ctx, limit: limit}
	var all []*cell
	for _, t := range g.tabs {
		rows, cols := g.rows[t.ID], g.cols[t.ID]
		sc := &sheetCells{id: t.ID, rowIDs: rows.ids, colIDs: cols.ids, cells: make([][]*cell, len(rows.ids))}
		for i, rid := range rows.ids {
			for cid, in := range g.inputs[rid] {
				j := cols.rank[cid]
				if j == 0 {
					continue
				}
				if sc.cells[i] == nil {
					sc.cells[i] = make([]*cell, len(cols.ids))
				}
				c := &cell{in: in, r: i, c: j - 1, sc: sc}
				sc.cells[i][j-1] = c
				all = append(all, c)
			}
		}
		ev.sheets[t.ID] = sc
	}
	for _, c := range all {
		ev.prepare(c)
	}
	var formulas []*cell
	for _, sc := range ev.sheets {
		sortAnchors(sc.anchors)
		for _, c := range sc.formulas {
			c.refs = collectRefs(c.refs, c.f)
			formulas = append(formulas, c)
		}
	}
	for _, c := range formulas {
		c.refs = anchorEdges(c)
	}
	ev.markCycles(formulas)
	out := make(map[CellKey]Value, len(all))
	for _, c := range all {
		out[CellKey{c.sc.id, c.sc.rowIDs[c.r], c.sc.colIDs[c.c]}] = ev.value(c)
	}
	for _, t := range g.tabs {
		ev.spills(ev.sheets[t.ID], out)
	}
	return out
}

// prepare reads a literal or parses and binds a formula.
func (ev *evaluator) prepare(c *cell) {
	c.state = 2
	switch v := c.in.(type) {
	case float64:
		c.val = numV(v)
	case bool:
		c.val = boolV(v)
	case string:
		switch {
		case v == "":
			c.val = empty
		case v[0] == '\'':
			c.val = strV(v[1:])
		case v[0] == '=':
			n, _, err := parse(v, true)
			if err != nil {
				c.val = errV("#NAME?")
				return
			}
			ev.bind(n, c.sc.id)
			c.f, c.state = n, 0
			c.sc.formulas = append(c.sc.formulas, c)
			if n.kind == nCall && arrayFuncs[n.str].f != nil {
				c.anchor = true
				c.sc.anchors = append(c.sc.anchors, c)
			}
		default:
			c.val = strV(v)
		}
	default:
		c.val = empty
	}
}

// bind resolves every reference once, so evaluation indexes slices instead of maps.
func (ev *evaluator) bind(n *node, home string) {
	if d, ok := ev.g.names[n.str]; ok && n.kind == nName {
		n.kind, n.ref = nRef, d
	}
	if n.kind == nRef {
		s, ok := ev.g.resolve(home, n.ref)
		n.res = &rangeRef{sc: ev.sheets[s.tab], r0: s.r0 - 1, r1: s.r1 - 1, c0: s.c0 - 1, c1: s.c1 - 1, ok: ok}
	}
	for _, a := range n.args {
		ev.bind(a, home)
	}
	// SUMIF reads sum_range in range's shape; widen it so the cycle check sees those cells.
	if n.kind == nCall && n.str == "SUMIF" && len(n.args) == 3 && n.args[0].kind == nRef && n.args[2].kind == nRef {
		if rr, sr := n.args[0].res, n.args[2].res; rr.ok && sr.ok {
			w := *sr
			w.r1, w.c1 = w.r0+rr.rows()-1, w.c0+rr.cols()-1
			n.args[2].res = &w
		}
	}
}

func collectRefs(out []*rangeRef, n *node) []*rangeRef {
	if n.kind == nRef && n.res.ok {
		out = append(out, n.res)
	}
	for _, a := range n.args {
		out = collectRefs(out, a)
	}
	return out
}

// eachFormula calls f for each formula cell inside rr, walking whichever is smaller: the area or the tab's formulas.
func (ev *evaluator) eachFormula(rr *rangeRef, f func(*cell)) {
	if rr.rows()*rr.cols() <= len(rr.sc.formulas) {
		for r := rr.r0; r <= rr.r1; r++ {
			for k := rr.c0; k <= rr.c1; k++ {
				ev.tick()
				if d := rr.sc.at(r, k); d != nil && d.f != nil {
					f(d)
				}
			}
		}
		return
	}
	for _, d := range rr.sc.formulas {
		ev.tick()
		if d.r >= rr.r0 && d.r <= rr.r1 && d.c >= rr.c0 && d.c <= rr.c1 {
			f(d)
		}
	}
}

// markCycles sets #CYCLE! on every cell of a strongly connected component of size > 1 or with a self-reference.
// Edges are walked from the references on the fly, so memory stays linear in the number of formulas.
func (ev *evaluator) markCycles(formulas []*cell) {
	idx := 0
	var stack []*cell
	var strong func(v *cell)
	strong = func(v *cell) {
		idx++
		v.index, v.low, v.onStack = idx, idx, true
		stack = append(stack, v)
		for _, rr := range v.refs {
			ev.eachFormula(rr, func(w *cell) {
				if w == v {
					v.selfCycle = true
				}
				if w.index == 0 {
					strong(w)
					v.low = min(v.low, w.low)
				} else if w.onStack {
					v.low = min(v.low, w.index)
				}
			})
		}
		if v.low != v.index {
			return
		}
		i := len(stack) - 1
		for stack[i] != v { // from the top: O(component), not O(stack)
			i--
		}
		comp := stack[i:]
		stack = stack[:i]
		for _, w := range comp {
			w.onStack = false
			if len(comp) > 1 || v.selfCycle {
				w.val, w.state = errV("#CYCLE!"), 2
			}
		}
	}
	for _, c := range formulas {
		if c.index == 0 {
			strong(c)
		}
	}
}

func (ev *evaluator) value(c *cell) Value {
	switch c.state {
	case 2:
		return c.val
	case 1:
		return errV("#CYCLE!") // unreachable: cycles are marked before evaluation
	}
	c.state = 1
	var v Value
	if c.anchor {
		v = ev.anchorValue(c)
	} else {
		v = ev.eval(c.f)
	}
	if v.Kind == KindEmpty {
		v = numV(0)
	}
	c.val, c.state = v, 2
	return v
}

func (ev *evaluator) cellAt(sc *sheetCells, r, c int) Value {
	ev.tick()
	if cl := sc.at(r, c); cl != nil && (cl.f != nil || cl.val.Kind != KindEmpty) {
		return ev.value(cl)
	}
	if len(sc.anchors) > 0 {
		return ev.spillAt(sc, r, c)
	}
	return empty
}

// each visits a range row by row, empty cells included; f returns false to stop.
func (ev *evaluator) each(rr *rangeRef, f func(Value) bool) {
	for r := rr.r0; r <= rr.r1; r++ {
		for c := rr.c0; c <= rr.c1; c++ {
			if !f(ev.cellAt(rr.sc, r, c)) {
				return
			}
		}
	}
}

// eval computes a node as a single value; a multi-cell range here is #VALUE!.
func (ev *evaluator) eval(n *node) Value {
	ev.tick()
	switch n.kind {
	case nNum:
		return numV(n.num)
	case nStr:
		return strV(n.str)
	case nBool:
		return boolV(n.num == 1)
	case nErr:
		return errV(n.str)
	case nName:
		return errV("#NAME?")
	case nMissing:
		return empty
	case nRef:
		rr := n.res
		if !rr.ok {
			return errV("#REF!")
		}
		if rr.r0 != rr.r1 || rr.c0 != rr.c1 {
			return errV("#VALUE!")
		}
		return ev.cellAt(rr.sc, rr.r0, rr.c0)
	case nNeg, nPct:
		x, e := toNum(ev.eval(n.args[0]))
		if e.Kind == KindErr {
			return e
		}
		if n.kind == nNeg {
			return numV(-x)
		}
		return numV(x / 100)
	case nPlus:
		return ev.eval(n.args[0])
	case nBin:
		return ev.bin(n.str, ev.eval(n.args[0]), ev.eval(n.args[1]))
	case nCall:
		fn, ok := funcs[n.str]
		if !ok {
			if arrayFuncs[n.str].f != nil {
				return errV("#VALUE!")
			}
			return errV("#NAME?")
		}
		if len(n.args) < fn.min || fn.max >= 0 && len(n.args) > fn.max {
			return errV("#VALUE!")
		}
		return fn.f(ev, n.args)
	}
	return errV("#VALUE!")
}

func (ev *evaluator) bin(op string, l, r Value) Value {
	if op == "&" && !isErr(l) && !isErr(r) {
		return ev.join(toStr(l), toStr(r))
	}
	return binary(op, l, r)
}

// MaxTextRunes is Excel's cell text limit; a longer built string is #VALUE!.
const MaxTextRunes = 32767

// join concatenates within MaxTextRunes, checked before allocating; the budget is charged per byte.
func (ev *evaluator) join(parts ...string) Value {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n > MaxTextRunes { // bytes >= runes, so short results skip the count
		runes := 0
		for _, p := range parts {
			if runes += utf8.RuneCountInString(p); runes > MaxTextRunes {
				return errV("#VALUE!")
			}
		}
	}
	ev.charge(n)
	return strV(strings.Join(parts, ""))
}

// binary coerces the left operand first, so its error wins.
func binary(op string, l, r Value) Value {
	switch op {
	case "&":
		if l.Kind == KindErr {
			return l
		}
		if r.Kind == KindErr {
			return r
		}
		return strV(toStr(l) + toStr(r))
	case "=", "<>", "<", "<=", ">", ">=":
		if l.Kind == KindErr {
			return l
		}
		if r.Kind == KindErr {
			return r
		}
		c := compare(l, r)
		return boolV(map[string]bool{"=": c == 0, "<>": c != 0, "<": c < 0, "<=": c <= 0, ">": c > 0, ">=": c >= 0}[op])
	}
	x, e := toNum(l)
	if e.Kind == KindErr {
		return e
	}
	y, e := toNum(r)
	if e.Kind == KindErr {
		return e
	}
	switch op {
	case "+":
		return numV(x + y)
	case "-":
		return numV(x - y)
	case "*":
		return numV(x * y)
	case "/":
		if y == 0 {
			return errV("#DIV/0!")
		}
		return numV(x / y)
	default: // ^
		if x == 0 && y == 0 {
			return errV("#NUM!")
		}
		if x == 0 && y < 0 {
			return errV("#DIV/0!")
		}
		return numV(math.Pow(x, y))
	}
}

// toNum coerces for arithmetic: empty is 0, TRUE is 1, numeric text is parsed; the second result is an error value.
func toNum(v Value) (float64, Value) {
	switch v.Kind {
	case KindNum:
		return v.Num, Value{}
	case KindBool:
		if v.Bool {
			return 1, Value{}
		}
		return 0, Value{}
	case KindStr:
		if n, ok := parseNumber(v.Str); ok {
			return n, Value{}
		}
		return 0, errV("#VALUE!")
	case KindErr:
		return 0, v
	}
	return 0, Value{}
}

func toBool(v Value) (bool, Value) {
	switch v.Kind {
	case KindBool:
		return v.Bool, Value{}
	case KindNum:
		return v.Num != 0, Value{}
	case KindStr:
		return false, errV("#VALUE!")
	case KindErr:
		return false, v
	}
	return false, Value{}
}

func toStr(v Value) string {
	switch v.Kind {
	case KindStr:
		return v.Str
	case KindNum:
		return fmtGeneral(v.Num)
	case KindBool:
		if v.Bool {
			return "TRUE"
		}
		return "FALSE"
	}
	return ""
}

// round15 keeps 15 significant digits, as Excel compares and rounds; JS: Number(x.toPrecision(15)).
func round15(x float64) float64 {
	// Go breaks an exact tie at the 16th digit to even; toPrecision and Excel break it away from zero.
	s := strconv.FormatFloat(math.Abs(x), 'e', -1, 64)
	if mant, _, _ := strings.Cut(s, "e"); len(mant) == 17 && mant[16] == '5' {
		if r, ok := new(big.Rat).SetString(s); ok && r.Cmp(new(big.Rat).SetFloat64(math.Abs(x))) == 0 {
			x = math.Nextafter(x, math.Copysign(math.Inf(1), x))
		}
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'g', 15, 64), 64)
	return r
}

// fmtGeneral writes a number as text with a vi-VN decimal comma and no grouping, like Excel's General:
// 15 significant digits, E notation (1,5E+15, 1E-07) from 1e15 up and below 1e-6.
func fmtGeneral(x float64) string {
	r := round15(x)
	if r == 0 {
		return "0"
	}
	f := byte('f')
	if a := math.Abs(r); a >= 1e15 || a < 1e-6 {
		f = 'E'
	}
	return strings.Replace(strconv.FormatFloat(r, f, -1, 64), ".", ",", 1)
}

var kindRank = map[ValueKind]int{KindNum: 0, KindStr: 1, KindBool: 2}

// compare orders number < text < boolean; empty takes the other side's type; text ignores case.
func compare(a, b Value) int {
	if a.Kind == KindEmpty && b.Kind == KindEmpty {
		return 0
	}
	if a.Kind == KindEmpty {
		a = Value{Kind: b.Kind}
	}
	if b.Kind == KindEmpty {
		b = Value{Kind: a.Kind}
	}
	if a.Kind != b.Kind {
		return kindRank[a.Kind] - kindRank[b.Kind]
	}
	switch a.Kind {
	case KindNum:
		x, y := round15(a.Num), round15(b.Num)
		return cmpFloat(x, y)
	case KindStr:
		return strings.Compare(strings.ToLower(a.Str), strings.ToLower(b.Str))
	}
	return boolInt(a.Bool) - boolInt(b.Bool)
}

func cmpFloat(x, y float64) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

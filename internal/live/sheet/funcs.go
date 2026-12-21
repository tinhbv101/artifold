package sheet

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type function struct {
	min, max int // max -1: any number of arguments
	f        func(ev *evaluator, args []*node) Value
}

var funcs map[string]function

// init fills funcs; a literal would be an initialization cycle through eval.
func init() {
	funcs = map[string]function{
		"SUM":        {1, -1, fnSum},
		"AVERAGE":    {1, -1, fnAverage},
		"MIN":        {1, -1, func(ev *evaluator, a []*node) Value { return ev.extreme(a, -1) }},
		"MAX":        {1, -1, func(ev *evaluator, a []*node) Value { return ev.extreme(a, 1) }},
		"COUNT":      {1, -1, fnCount},
		"COUNTA":     {1, -1, fnCountA},
		"COUNTIF":    {2, 2, fnCountIf},
		"SUMIF":      {2, 3, fnSumIf},
		"SUMIFS":     {3, -1, fnSumIfs},
		"COUNTIFS":   {2, -1, fnCountIfs},
		"AVERAGEIFS": {3, -1, fnAverageIfs},
		"IF":         {2, 3, fnIf},
		"IFERROR":    {2, 2, fnIfError},
		"AND":        {1, -1, func(ev *evaluator, a []*node) Value { return ev.logical(a, true) }},
		"OR":         {1, -1, func(ev *evaluator, a []*node) Value { return ev.logical(a, false) }},
		"NOT":        {1, 1, fnNot},
		"ROUND":      {2, 2, func(ev *evaluator, a []*node) Value { return ev.round(a, roundHalf) }},
		"ROUNDUP":    {2, 2, func(ev *evaluator, a []*node) Value { return ev.round(a, roundUp) }},
		"ROUNDDOWN":  {2, 2, func(ev *evaluator, a []*node) Value { return ev.round(a, roundDown) }},
		"ABS":        {1, 1, func(ev *evaluator, a []*node) Value { return ev.math1(a, math.Abs) }},
		"INT":        {1, 1, func(ev *evaluator, a []*node) Value { return ev.math1(a, math.Floor) }},
		"MOD":        {2, 2, fnMod},
		"VLOOKUP":    {3, 4, fnVLookup},
		"XLOOKUP":    {3, 4, fnXLookup},
		"MATCH":      {2, 3, fnMatch},
		"INDEX":      {2, 3, fnIndex},
		"CONCAT":     {1, -1, fnConcat},
		"LEN":        {1, 1, fnLen},
		"LEFT":       {1, 2, func(ev *evaluator, a []*node) Value { return ev.cut(a, 'L') }},
		"RIGHT":      {1, 2, func(ev *evaluator, a []*node) Value { return ev.cut(a, 'R') }},
		"MID":        {3, 3, func(ev *evaluator, a []*node) Value { return ev.cut(a, 'M') }},
		"UPPER":      {1, 1, func(ev *evaluator, a []*node) Value { return ev.text1(a, strings.ToUpper) }},
		"LOWER":      {1, 1, func(ev *evaluator, a []*node) Value { return ev.text1(a, strings.ToLower) }},
		"TRIM":       {1, 1, func(ev *evaluator, a []*node) Value { return ev.text1(a, trimSpaces) }},
		"TEXT":       {2, 2, fnText},
		"TODAY":      {0, 0, func(ev *evaluator, _ []*node) Value { return numV(serialOf(ev.now)) }},
		"NOW":        {0, 0, fnNow},
		"DATE":       {3, 3, fnDate},
		"YEAR":       {1, 1, func(ev *evaluator, a []*node) Value { return ev.datePart(a, 'Y') }},
		"MONTH":      {1, 1, func(ev *evaluator, a []*node) Value { return ev.datePart(a, 'M') }},
		"DAY":        {1, 1, func(ev *evaluator, a []*node) Value { return ev.datePart(a, 'D') }},
	}
}

func isErr(v Value) bool { return v.Kind == KindErr }

// num evaluates an argument as a number.
func (ev *evaluator) num(n *node) (float64, Value) { return toNum(ev.eval(n)) }

// int evaluates an argument as a number truncated toward zero.
func (ev *evaluator) int(n *node) (int, Value) {
	x, e := ev.num(n)
	if math.Abs(x) > 1e9 {
		x = math.Copysign(1e9, x)
	}
	return int(x), e
}

// refArg returns a reference argument: #VALUE! when not a reference, #REF! when it does not resolve.
func refArg(n *node) (*rangeRef, Value) {
	if n.kind != nRef {
		return nil, errV("#VALUE!")
	}
	if !n.res.ok {
		return nil, errV("#REF!")
	}
	return n.res, Value{}
}

// numbers feeds SUM-like arguments to f: references give only their numbers, other arguments are coerced.
func (ev *evaluator) numbers(args []*node, f func(float64)) Value {
	for _, a := range args {
		if isArrayCall(a) {
			arr, e := ev.callArray(a)
			if isErr(e) {
				return e
			}
			for _, v := range arr.v {
				switch v.Kind {
				case KindNum:
					f(v.Num)
				case KindErr:
					return v
				}
			}
			continue
		}
		if a.kind == nRef {
			rr, e := refArg(a)
			if isErr(e) {
				return e
			}
			ev.each(rr, func(v Value) bool {
				switch v.Kind {
				case KindNum:
					f(v.Num)
				case KindErr:
					e = v
					return false
				}
				return true
			})
			if isErr(e) {
				return e
			}
			continue
		}
		x, e := ev.num(a)
		if isErr(e) {
			return e
		}
		f(x)
	}
	return Value{}
}

func fnSum(ev *evaluator, args []*node) Value {
	s := 0.0
	if e := ev.numbers(args, func(x float64) { s += x }); isErr(e) {
		return e
	}
	return numV(s)
}

func fnAverage(ev *evaluator, args []*node) Value {
	s, n := 0.0, 0
	if e := ev.numbers(args, func(x float64) { s += x; n++ }); isErr(e) {
		return e
	}
	if n == 0 {
		return errV("#DIV/0!")
	}
	return numV(s / float64(n))
}

// extreme is MIN (sign -1) or MAX (sign 1); no numbers gives 0.
func (ev *evaluator) extreme(args []*node, sign float64) Value {
	best, seen := 0.0, false
	e := ev.numbers(args, func(x float64) {
		if !seen || x*sign > best*sign {
			best, seen = x, true
		}
	})
	if isErr(e) {
		return e
	}
	return numV(best)
}

// fnCount counts numbers in references and arguments that coerce to a number; errors are skipped.
func fnCount(ev *evaluator, args []*node) Value {
	n := 0
	for _, a := range args {
		if isArrayCall(a) {
			if arr, e := ev.callArray(a); !isErr(e) {
				for _, v := range arr.v {
					if v.Kind == KindNum {
						n++
					}
				}
			}
			continue
		}
		if a.kind == nRef {
			if a.res.ok {
				ev.each(a.res, func(v Value) bool {
					if v.Kind == KindNum {
						n++
					}
					return true
				})
			}
			continue
		}
		if v := ev.eval(a); !isErr(v) {
			if _, e := toNum(v); !isErr(e) {
				n++
			}
		}
	}
	return numV(float64(n))
}

// fnCountA counts non-empty cells (errors and "" results included) and every other argument.
func fnCountA(ev *evaluator, args []*node) Value {
	n := 0
	for _, a := range args {
		if isArrayCall(a) {
			arr, e := ev.callArray(a)
			if isErr(e) {
				n++
				continue
			}
			for _, v := range arr.v {
				if v.Kind != KindEmpty {
					n++
				}
			}
			continue
		}
		if a.kind != nRef {
			n++
			continue
		}
		if a.res.ok {
			ev.each(a.res, func(v Value) bool {
				if v.Kind != KindEmpty {
					n++
				}
				return true
			})
		}
	}
	return numV(float64(n))
}

// criterion builds a COUNTIF/SUMIF test: a value, or text with an optional operator (= <> < <= > >=) and
// * ? wildcards for = and <>. Error cells never match.
func criterion(c Value) func(Value) bool {
	switch c.Kind {
	case KindEmpty: // a reference to an empty cell counts as 0, as Excel documents for COUNTIFS
		c = numV(0)
		fallthrough
	case KindNum:
		want := round15(c.Num)
		return func(v Value) bool { return v.Kind == KindNum && round15(v.Num) == want }
	case KindBool:
		return func(v Value) bool { return v.Kind == KindBool && v.Bool == c.Bool }
	}
	s, op, explicit := c.Str, "=", false
	for _, p := range []string{"<=", ">=", "<>", "<", ">", "="} {
		if strings.HasPrefix(s, p) {
			s, op, explicit = s[len(p):], p, true
			break
		}
	}
	n, isNum := parseNumber(s)
	isNum = isNum && s != ""
	n = round15(n)
	p := compilePattern(s)
	eq := func(v Value) bool {
		switch {
		case isNum:
			return v.Kind == KindNum && round15(v.Num) == n
		case s == "" && explicit: // "=" and "<>" test blank cells only
			return v.Kind == KindEmpty
		case s == "":
			return v.Kind == KindEmpty || v.Kind == KindStr && v.Str == ""
		}
		return v.Kind == KindStr && p.match(v.Str)
	}
	return func(v Value) bool {
		if v.Kind == KindErr {
			return false
		}
		switch op {
		case "=":
			return eq(v)
		case "<>":
			return !eq(v)
		}
		var c int
		switch {
		case isNum && v.Kind == KindNum:
			c = cmpFloat(round15(v.Num), n)
		case !isNum && v.Kind == KindStr:
			c = strings.Compare(strings.ToLower(v.Str), strings.ToLower(s))
		default:
			return false
		}
		return op == "<" && c < 0 || op == "<=" && c <= 0 || op == ">" && c > 0 || op == ">=" && c >= 0
	}
}

// pat is a compiled Excel wildcard pattern: * any run, ? one character, ~ escapes * ? ~.
type pat []patTok

type patTok struct {
	r    rune
	kind byte // 'c' literal, '*', '?'
}

// compilePattern lowercases, so matching ignores case.
func compilePattern(p string) pat {
	rs := []rune(strings.ToLower(p))
	var out pat
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; {
		case r == '~' && i+1 < len(rs) && strings.ContainsRune("*?~", rs[i+1]):
			out = append(out, patTok{rs[i+1], 'c'})
			i++
		case r == '*' || r == '?':
			out = append(out, patTok{r, byte(r)})
		default:
			out = append(out, patTok{r, 'c'})
		}
	}
	return out
}

// match tests the lowercased text against the pattern, backtracking to the last *.
func (p pat) match(text string) bool {
	s := []rune(strings.ToLower(text))
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(s) {
		switch {
		case pi < len(p) && (p[pi].kind == '?' || p[pi].kind == 'c' && p[pi].r == s[si]):
			pi, si = pi+1, si+1
		case pi < len(p) && p[pi].kind == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi, mark = star+1, mark+1
			si = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi].kind == '*' {
		pi++
	}
	return pi == len(p)
}

func fnCountIf(ev *evaluator, args []*node) Value {
	rr, e := refArg(args[0])
	if isErr(e) {
		return e
	}
	c := ev.eval(args[1])
	if isErr(c) {
		return c
	}
	match, n := criterion(c), 0
	ev.charge(rr.rows() * rr.cols() * compareCost)
	ev.each(rr, func(v Value) bool {
		if match(v) {
			n++
		}
		return true
	})
	return numV(float64(n))
}

// fnSumIf sums sum_range cells at the matching positions; sum_range takes the shape of range from its top-left.
func fnSumIf(ev *evaluator, args []*node) Value {
	rr, e := refArg(args[0])
	if isErr(e) {
		return e
	}
	sum := rr
	if len(args) == 3 {
		if sum, e = refArg(args[2]); isErr(e) {
			return e
		}
	}
	c := ev.eval(args[1])
	if isErr(c) {
		return c
	}
	match, s := criterion(c), 0.0
	ev.charge(rr.rows() * rr.cols() * compareCost)
	for r := 0; r < rr.rows(); r++ {
		for k := 0; k < rr.cols(); k++ {
			if !match(ev.cellAt(rr.sc, rr.r0+r, rr.c0+k)) {
				continue
			}
			v := ev.cellAt(sum.sc, sum.r0+r, sum.c0+k)
			if isErr(v) {
				return v
			}
			if v.Kind == KindNum {
				s += v.Num
			}
		}
	}
	return numV(s)
}

func fnIf(ev *evaluator, args []*node) Value {
	b, e := toBool(ev.eval(args[0]))
	if isErr(e) {
		return e
	}
	switch {
	case b:
		return ev.eval(args[1])
	case len(args) == 3:
		return ev.eval(args[2])
	}
	return boolV(false)
}

func fnIfError(ev *evaluator, args []*node) Value {
	if v := ev.eval(args[0]); !isErr(v) {
		return v
	}
	return ev.eval(args[1])
}

// logical is AND or OR: references give their booleans and numbers, text and empty are skipped; none is #VALUE!.
func (ev *evaluator) logical(args []*node, and bool) Value {
	acc, seen := and, false
	use := func(b bool) {
		seen = true
		if and {
			acc = acc && b
		} else {
			acc = acc || b
		}
	}
	for _, a := range args {
		if a.kind == nRef {
			rr, e := refArg(a)
			if isErr(e) {
				return e
			}
			ev.each(rr, func(v Value) bool {
				switch v.Kind {
				case KindBool:
					use(v.Bool)
				case KindNum:
					use(v.Num != 0)
				case KindErr:
					e = v
					return false
				}
				return true
			})
			if isErr(e) {
				return e
			}
			continue
		}
		v := ev.eval(a)
		if v.Kind == KindEmpty {
			continue
		}
		b, e := toBool(v)
		if isErr(e) {
			return e
		}
		use(b)
	}
	if !seen {
		return errV("#VALUE!")
	}
	return boolV(acc)
}

func fnNot(ev *evaluator, args []*node) Value {
	b, e := toBool(ev.eval(args[0]))
	if isErr(e) {
		return e
	}
	return boolV(!b)
}

const (
	roundHalf = iota
	roundUp
	roundDown
)

// roundTo rounds the 15-digit decimal value of x to d digits: half away from zero, or up/down away from/toward zero.
// Negative d divides by 10^-d rather than multiplying by an inexact 10^d.
func roundTo(x float64, d, mode int) float64 {
	if d > 15 {
		return x
	}
	if d < -308 {
		return 0
	}
	scale := math.Pow(10, math.Abs(float64(d)))
	v := x / scale
	if d >= 0 {
		v = x * scale
	}
	if math.IsInf(v, 0) {
		return x // already whole at that many digits
	}
	a := math.Abs(round15(v))
	switch mode {
	case roundHalf:
		a = math.Floor(a + 0.5)
	case roundUp:
		a = math.Ceil(a)
	default:
		a = math.Floor(a)
	}
	r := math.Copysign(a, v)
	if d >= 0 {
		return r / scale
	}
	return r * scale
}

func (ev *evaluator) round(args []*node, mode int) Value {
	x, e := ev.num(args[0])
	if isErr(e) {
		return e
	}
	d, e := ev.int(args[1])
	if isErr(e) {
		return e
	}
	return numV(roundTo(x, d, mode))
}

func (ev *evaluator) math1(args []*node, f func(float64) float64) Value {
	x, e := ev.num(args[0])
	if isErr(e) {
		return e
	}
	return numV(f(x))
}

// fnMod takes the divisor's sign, as Excel does.
func fnMod(ev *evaluator, args []*node) Value {
	a, e := ev.num(args[0])
	if isErr(e) {
		return e
	}
	b, e := ev.num(args[1])
	if isErr(e) {
		return e
	}
	if b == 0 {
		return errV("#DIV/0!")
	}
	return numV(a - b*math.Floor(a/b))
}

// sameKey is exact lookup equality: same type, text ignoring case, numbers to 15 digits.
func sameKey(a, b Value) bool {
	return a.Kind == b.Kind && a.Kind != KindEmpty && a.Kind != KindErr && compare(a, b) == 0
}

// exactWild is exact match where text lookup values are wildcard patterns (MATCH 0, VLOOKUP FALSE).
func exactWild(v Value, keys []Value) int {
	if v.Kind != KindStr {
		return find(v, keys, 0)
	}
	p := compilePattern(v.Str)
	for i, k := range keys {
		if k.Kind == KindStr && p.match(k.Str) {
			return i
		}
	}
	return -1
}

// find returns the 0-based index of v in keys: exact (mode 0), largest <= v in ascending keys (1), or
// smallest >= v in descending keys (-1); approximate scans stop at the first key past v. -1 when not found.
func find(v Value, keys []Value, mode int) int {
	found := -1
	for i, k := range keys {
		if mode == 0 {
			if sameKey(k, v) {
				return i
			}
			continue
		}
		if k.Kind != v.Kind || (k.Kind != KindNum && k.Kind != KindStr) {
			continue
		}
		if c := compare(k, v) * mode; c <= 0 {
			found = i
		} else {
			break
		}
	}
	return found
}

// line lists a one-row or one-column range; ok is false for a block.
func (ev *evaluator) line(rr *rangeRef) ([]Value, bool) {
	if rr.rows() != 1 && rr.cols() != 1 {
		return nil, false
	}
	var out []Value
	ev.each(rr, func(v Value) bool { out = append(out, v); return true })
	return out, true
}

func fnVLookup(ev *evaluator, args []*node) Value {
	v := ev.eval(args[0])
	if isErr(v) {
		return v
	}
	rr, e := refArg(args[1])
	if isErr(e) {
		return e
	}
	col, e := ev.int(args[2])
	if isErr(e) {
		return e
	}
	approx := true
	if len(args) == 4 {
		if approx, e = toBool(ev.eval(args[3])); isErr(e) {
			return e
		}
	}
	if col < 1 {
		return errV("#VALUE!")
	}
	if col > rr.cols() {
		return errV("#REF!")
	}
	keys := make([]Value, rr.rows())
	ev.charge(len(keys) * compareCost)
	for r := range keys {
		keys[r] = ev.cellAt(rr.sc, rr.r0+r, rr.c0)
	}
	var i int
	if approx {
		i = find(v, keys, 1)
	} else {
		i = exactWild(v, keys)
	}
	if i < 0 {
		return errV("#N/A")
	}
	return ev.cellAt(rr.sc, rr.r0+i, rr.c0+col-1)
}

func fnMatch(ev *evaluator, args []*node) Value {
	v := ev.eval(args[0])
	if isErr(v) {
		return v
	}
	rr, e := refArg(args[1])
	if isErr(e) {
		return e
	}
	mode := 1
	if len(args) == 3 {
		t, e := ev.num(args[2])
		if isErr(e) {
			return e
		}
		mode = cmpFloat(t, 0) // any positive type is 1, any negative -1, as Excel
	}
	keys, ok := ev.line(rr)
	if !ok {
		return errV("#N/A")
	}
	ev.charge(len(keys) * compareCost)
	var i int
	if mode == 0 {
		i = exactWild(v, keys)
	} else {
		i = find(v, keys, mode)
	}
	if i < 0 {
		return errV("#N/A")
	}
	return numV(float64(i + 1))
}

// fnXLookup is exact match only, without wildcards (Excel's default match_mode 0).
func fnXLookup(ev *evaluator, args []*node) Value {
	v := ev.eval(args[0])
	if isErr(v) {
		return v
	}
	look, e := refArg(args[1])
	if isErr(e) {
		return e
	}
	ret, e := refArg(args[2])
	if isErr(e) {
		return e
	}
	keys, ok1 := ev.line(look)
	vals, ok2 := ev.line(ret)
	if !ok1 || !ok2 || len(keys) != len(vals) {
		return errV("#VALUE!")
	}
	ev.charge(len(keys) * compareCost)
	if i := find(v, keys, 0); i >= 0 {
		return vals[i]
	}
	if len(args) == 4 {
		return ev.eval(args[3])
	}
	return errV("#N/A")
}

func fnIndex(ev *evaluator, args []*node) Value {
	rr, e := refArg(args[0])
	if isErr(e) {
		return e
	}
	r, e := ev.int(args[1])
	if isErr(e) {
		return e
	}
	c := 1
	switch {
	case len(args) == 3:
		if c, e = ev.int(args[2]); isErr(e) {
			return e
		}
	case rr.rows() == 1:
		r, c = 1, r
	case rr.cols() != 1:
		return errV("#VALUE!")
	}
	if r < 1 || c < 1 {
		return errV("#VALUE!")
	}
	if r > rr.rows() || c > rr.cols() {
		return errV("#REF!")
	}
	return ev.cellAt(rr.sc, rr.r0+r-1, rr.c0+c-1)
}

func fnConcat(ev *evaluator, args []*node) Value {
	var parts []string
	runes := 0
	add := func(s string) bool {
		parts = append(parts, s)
		runes += utf8.RuneCountInString(s)
		return runes <= MaxTextRunes
	}
	for _, a := range args {
		if a.kind == nRef {
			rr, e := refArg(a)
			if isErr(e) {
				return e
			}
			ev.charge(rr.rows() * rr.cols() * compareCost) // toStr of a number costs about a comparison
			ev.each(rr, func(v Value) bool {
				if isErr(v) {
					e = v
					return false
				}
				if !add(toStr(v)) {
					e = errV("#VALUE!")
					return false
				}
				return true
			})
			if isErr(e) {
				return e
			}
			continue
		}
		v := ev.eval(a)
		if isErr(v) {
			return v
		}
		if !add(toStr(v)) {
			return errV("#VALUE!")
		}
	}
	return ev.join(parts...)
}

// text evaluates an argument as text.
func (ev *evaluator) text(n *node) (string, Value) {
	v := ev.eval(n)
	if isErr(v) {
		return "", v
	}
	return toStr(v), Value{}
}

// fnLen counts code points; JS must use Array.from, not .length.
func fnLen(ev *evaluator, args []*node) Value {
	s, e := ev.text(args[0])
	if isErr(e) {
		return e
	}
	return numV(float64(utf8.RuneCountInString(s)))
}

// cut is LEFT, RIGHT or MID on code points.
func (ev *evaluator) cut(args []*node, which byte) Value {
	s, e := ev.text(args[0])
	if isErr(e) {
		return e
	}
	rs := []rune(s)
	start, n := 1, 1
	switch {
	case which == 'M':
		if start, e = ev.int(args[1]); isErr(e) {
			return e
		}
		if n, e = ev.int(args[2]); isErr(e) {
			return e
		}
		if start < 1 {
			return errV("#VALUE!")
		}
	case len(args) == 2:
		if n, e = ev.int(args[1]); isErr(e) {
			return e
		}
	}
	if n < 0 {
		return errV("#VALUE!")
	}
	n = min(n, len(rs))
	switch which {
	case 'L':
		return strV(string(rs[:n]))
	case 'R':
		return strV(string(rs[len(rs)-n:]))
	}
	if start > len(rs) {
		return strV("")
	}
	return strV(string(rs[start-1 : min(start-1+n, len(rs))]))
}

func (ev *evaluator) text1(args []*node, f func(string) string) Value {
	s, e := ev.text(args[0])
	if isErr(e) {
		return e
	}
	return strV(f(s))
}

// trimSpaces drops leading and trailing spaces and collapses inner runs, spaces only, as Excel's TRIM.
func trimSpaces(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' }), " ")
}

// Dates are Excel 1900-system serials, Excel's 1900 leap-year bug included: 1 is 1900-01-01, 60 is the
// nonexistent 1900-02-29, 61 is 1900-03-01, and from then on days since 1899-12-30. 0 reads as 1900-01-00.
const (
	unixEpochSerial = 25569
	maxSerial       = 2958466 // 10000-01-01
)

// serialOf is the serial of t's calendar date in t's location.
func serialOf(t time.Time) float64 {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	s := d.Unix()/86400 + unixEpochSerial
	if s < 61 {
		s-- // before 1900-03-01 Excel counts from 1899-12-31
	}
	return float64(s)
}

// fnNow is serial + ((h*60+m)*60+s)*1000+ms over 86,400,000, in that order, for parity with JS.
func fnNow(ev *evaluator, _ []*node) Value {
	t := ev.now
	ms := ((t.Hour()*60+t.Minute())*60+t.Second())*1000 + t.Nanosecond()/1e6
	return numV(serialOf(t) + float64(ms)/86400000)
}

// fnDate truncates its arguments and normalizes month and day overflow; years 0-1899 add 1900.
func fnDate(ev *evaluator, args []*node) Value {
	var p [3]int
	for i := range p {
		x, e := ev.num(args[i])
		if isErr(e) {
			return e
		}
		if math.Abs(x) > 1e6 {
			return errV("#NUM!")
		}
		p[i] = int(x)
	}
	if p[0] >= 0 && p[0] < 1900 {
		p[0] += 1900
	}
	if p[0] < 0 || p[0] > 9999 {
		return errV("#NUM!")
	}
	// Add the days to the month's first serial, so Excel's 1900-02-29 (60) is reachable.
	s := serialOf(time.Date(p[0], time.Month(p[1]), 1, 0, 0, 0, 0, time.UTC)) + float64(p[2]-1)
	if s < 0 || s >= maxSerial {
		return errV("#NUM!")
	}
	return numV(s)
}

// stamp is a calendar date and time of day as Excel reads a serial.
type stamp struct{ y, mo, d, h, mi, s int }

// dateAt reads a serial, rounded to the second.
func dateAt(serial float64) (stamp, bool) {
	if serial < 0 || serial >= maxSerial {
		return stamp{}, false
	}
	days := int64(math.Floor(serial))
	secs := int64(math.Round((serial - float64(days)) * 86400))
	if secs == 86400 {
		days, secs = days+1, 0
	}
	st := stamp{h: int(secs / 3600), mi: int(secs / 60 % 60), s: int(secs % 60)}
	switch {
	case days == 0:
		st.y, st.mo, st.d = 1900, 1, 0
	case days == 60:
		st.y, st.mo, st.d = 1900, 2, 29
	default:
		if days < 60 {
			days++ // shift onto the 1899-12-30 base
		}
		t := time.Unix((days-unixEpochSerial)*86400, 0).UTC()
		st.y, st.mo, st.d = t.Year(), int(t.Month()), t.Day()
	}
	return st, true
}

func (ev *evaluator) datePart(args []*node, part byte) Value {
	x, e := ev.num(args[0])
	if isErr(e) {
		return e
	}
	t, ok := dateAt(math.Floor(x))
	if !ok {
		return errV("#NUM!")
	}
	switch part {
	case 'Y':
		return numV(float64(t.y))
	case 'M':
		return numV(float64(t.mo))
	}
	return numV(float64(t.d))
}

// fnText formats a number; text that is not numeric is returned unchanged.
func fnText(ev *evaluator, args []*node) Value {
	v := ev.eval(args[0])
	if isErr(v) {
		return v
	}
	f, e := ev.text(args[1])
	if isErr(e) {
		return e
	}
	switch v.Kind {
	case KindBool:
		return strV(toStr(v))
	case KindStr:
		if _, ok := parseNumber(v.Str); !ok {
			return v
		}
	}
	x, e := toNum(v)
	if isErr(e) {
		return e
	}
	ev.charge(len(f)) // format parsing walks every byte of f
	s, ok := formatText(x, f)
	if !ok {
		return errV("#VALUE!")
	}
	return ev.join(s)
}

// fmtItem is a literal or a format code: one of 0 # , . % or a run of one date letter (d m y h s).
type fmtItem struct {
	lit, code string
}

func fmtItems(f string) (items []fmtItem, isDate bool) {
	rs := []rune(f)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		lr := r | 0x20
		switch {
		case r == '"':
			j := i + 1
			for j < len(rs) && rs[j] != '"' {
				j++
			}
			items = append(items, fmtItem{lit: string(rs[i+1 : min(j, len(rs))])})
			i = j
		case r == '\\' && i+1 < len(rs):
			items = append(items, fmtItem{lit: string(rs[i+1])})
			i++
		case strings.ContainsRune("0#,.%", r):
			items = append(items, fmtItem{code: string(r)})
		case r < 128 && strings.ContainsRune("dmyhs", lr):
			j := i
			for j < len(rs) && rs[j]|0x20 == lr {
				j++
			}
			items = append(items, fmtItem{code: strings.Repeat(string(lr), j-i)})
			isDate = true
			i = j - 1
		default:
			items = append(items, fmtItem{lit: string(r)})
		}
	}
	return items, isDate
}

// formatText applies a TEXT format code (en-style codes, vi-VN output: "." groups, "," decimals).
func formatText(x float64, f string) (string, bool) {
	items, isDate := fmtItems(f)
	if isDate {
		return formatDate(x, items)
	}
	var prefix, suffix, pat strings.Builder
	pct := false
	for _, it := range items {
		switch {
		case it.code == "%":
			pct = true
			it.lit = "%"
		case it.code != "":
			pat.WriteString(it.code)
			continue
		}
		if pat.Len() == 0 {
			prefix.WriteString(it.lit)
		} else {
			suffix.WriteString(it.lit)
		}
	}
	if pat.Len() == 0 && !pct {
		return prefix.String(), true // no digit codes: the format is literal text
	}
	intPat, decPat, _ := strings.Cut(pat.String(), ".")
	// Commas right before the decimal point or at the end scale by 1,000 each: "#,##0," shows thousands.
	ti, td := strings.TrimRight(intPat, ","), strings.TrimRight(decPat, ",")
	x /= math.Pow(1000, float64(len(intPat)-len(ti)+len(decPat)-len(td)))
	intPat, decPat = ti, strings.ReplaceAll(td, ",", "")
	decMin := strings.Count(decPat, "0")
	decMax := decMin + strings.Count(decPat, "#")
	if pct {
		x *= 100
	}
	r := roundTo(x, decMax, roundHalf)
	ip, dp, _ := strings.Cut(strconv.FormatFloat(math.Abs(r), 'f', decMax, 64), ".")
	for len(dp) > decMin && dp[len(dp)-1] == '0' {
		dp = dp[:len(dp)-1]
	}
	ip = strings.TrimLeft(ip, "0")
	if n := strings.Count(intPat, "0"); len(ip) < n {
		ip = strings.Repeat("0", n-len(ip)) + ip
	}
	if strings.Contains(intPat, ",") {
		ip = group(ip)
	}
	out := prefix.String() + ip
	if dp != "" {
		out += "," + dp
	}
	if r < 0 {
		out = "-" + out
	}
	return out + suffix.String(), true
}

// group inserts "." every three digits from the right.
func group(digits string) string {
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// formatDate renders y m d h s codes; m/mm means minutes right after an hour code or right before a seconds code.
func formatDate(x float64, items []fmtItem) (string, bool) {
	t, ok := dateAt(x)
	if !ok {
		return "", false
	}
	var codes []int
	for i, it := range items {
		if it.code != "" {
			codes = append(codes, i)
		}
	}
	var b strings.Builder
	ci := 0
	for _, it := range items {
		if it.code == "" {
			b.WriteString(it.lit)
			continue
		}
		prev, next := "", ""
		if ci > 0 {
			prev = items[codes[ci-1]].code
		}
		if ci+1 < len(codes) {
			next = items[codes[ci+1]].code
		}
		ci++
		n := len(it.code)
		pad := func(v int) string {
			if n == 1 {
				return strconv.Itoa(v)
			}
			return fmt.Sprintf("%02d", v)
		}
		switch it.code[0] {
		case 'y':
			if n <= 2 {
				b.WriteString(fmt.Sprintf("%02d", t.y%100))
			} else {
				b.WriteString(fmt.Sprintf("%04d", t.y))
			}
		case 'm':
			if strings.HasPrefix(prev, "h") || strings.HasPrefix(next, "s") {
				b.WriteString(pad(t.mi))
			} else {
				b.WriteString(pad(t.mo))
			}
		case 'd':
			b.WriteString(pad(t.d))
		case 'h':
			b.WriteString(pad(t.h))
		case 's':
			b.WriteString(pad(t.s))
		}
	}
	return b.String(), true
}

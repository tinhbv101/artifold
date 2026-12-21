package sheet

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
)

// Stored formulas use id-form references instead of A1 addresses:
//
//	ref   = token [":" token]
//	token = "{" part *("," part) "}"
//	part  = "t:" id | "r:" id | "c:" id | "$r" | "$c"
//	id    = 1*40 ( ALPHA / DIGIT / "_" / "." / "~" / ":" / "@" / "+" / "-" )
//
// Ids never contain "," or "}", so a token is split on "," and each part's key is its first two characters.
// Written order is t, r, c, $r, $c. A cell has r and c; a whole column is {c:…}:{c:…}, a whole row {r:…}:{r:…}.
// Both ends of a range have the same shape and either both carry the same t or neither does.
// $r / $c keep the A1 absolute markers; they do not change evaluation.

// ErrSyntax means a formula cannot be parsed.
var ErrSyntax = errors.New("công thức không hợp lệ")

// maxNesting is the limit on nested parentheses and function calls.
const maxNesting = 64

var errorCodes = []string{"#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#N/A", "#NUM!", "#CYCLE!", "#SPILL!", "#CALC!"}

var (
	reNum   = regexp.MustCompile(`^([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?`)
	reIdent = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_.]*`)
	reCell  = regexp.MustCompile(`^(\$?)([A-Za-z]{1,3})(\$?)([0-9]{1,7})`)
	reCol   = regexp.MustCompile(`^(\$?)([A-Za-z]{1,3})`)
	reRow   = regexp.MustCompile(`^(\$?)([0-9]{1,7})`)
	reAfter = regexp.MustCompile(`^[\p{L}\p{N}_.$(!]`)
)

type tokKind int

const (
	tEOF tokKind = iota
	tNum
	tStr
	tErr
	tRef
	tIdent
	tOp
	tLParen
	tRParen
	tSep
)

type token struct {
	kind       tokKind
	start, end int    // byte span in the source
	text       string // source text
	val        string // string literal value
	num        float64
	ref        *refTok
}

// refEnd is one end of a reference: ids in id form, 1-based ranks in A1 form.
type refEnd struct {
	row, col   string
	rowN, colN int
	hasR, hasC bool
	absR, absC bool
	tab        string // id form only
	hasTab     bool
}

type refTok struct {
	a, b    refEnd
	isRange bool
	sheet   string // A1 form: tab name; id form: tab id
	hasTab  bool
}

func syntaxErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSyntax, fmt.Sprintf(format, args...))
}

// lex splits a formula (with its leading "=") into tokens; idForm selects which reference syntax is read.
func lex(src string, idForm bool) ([]token, error) {
	var toks []token
	i := 1
	for {
		for i < len(src) && strings.IndexByte(" \t\r\n", src[i]) >= 0 {
			i++
		}
		if i >= len(src) {
			return append(toks, token{kind: tEOF, start: i, end: i}), nil
		}
		t, err := lexOne(src, i, idForm)
		if err != nil {
			return nil, err
		}
		t.text = src[t.start:t.end]
		toks = append(toks, t)
		i = t.end
	}
}

func lexOne(src string, i int, idForm bool) (token, error) {
	rest := src[i:]
	c := rest[0]
	switch {
	case c == '"':
		var b strings.Builder
		for j := 1; j < len(rest); j++ {
			if rest[j] != '"' {
				b.WriteByte(rest[j])
			} else if j+1 < len(rest) && rest[j+1] == '"' {
				b.WriteByte('"')
				j++
			} else {
				return token{kind: tStr, start: i, end: i + j + 1, val: b.String()}, nil
			}
		}
		return token{}, syntaxErr("thiếu dấu \" đóng")
	case c == '#':
		for _, code := range errorCodes {
			if len(rest) >= len(code) && strings.EqualFold(rest[:len(code)], code) {
				return token{kind: tErr, start: i, end: i + len(code)}, nil
			}
		}
		return token{}, syntaxErr("mã lỗi không hợp lệ")
	case c == '{':
		if !idForm {
			return token{}, syntaxErr("không hỗ trợ dấu {")
		}
		return lexIDRef(src, i)
	case c == '(':
		return token{kind: tLParen, start: i, end: i + 1}, nil
	case c == ')':
		return token{kind: tRParen, start: i, end: i + 1}, nil
	case c == ',' || c == ';':
		return token{kind: tSep, start: i, end: i + 1}, nil
	case strings.HasPrefix(rest, "<>") || strings.HasPrefix(rest, "<=") || strings.HasPrefix(rest, ">="):
		return token{kind: tOp, start: i, end: i + 2}, nil
	case strings.IndexByte("+-*/^&=<>%", c) >= 0:
		return token{kind: tOp, start: i, end: i + 1}, nil
	}
	if !idForm {
		if t, ok, err := lexA1Ref(src, i); ok || err != nil {
			return t, err
		}
	}
	if m := reNum.FindString(rest); m != "" {
		n, err := strconv.ParseFloat(m, 64)
		if err != nil {
			return token{}, syntaxErr("số không hợp lệ")
		}
		return token{kind: tNum, start: i, end: i + len(m), num: n}, nil
	}
	if m := reIdent.FindString(rest); m != "" {
		return token{kind: tIdent, start: i, end: i + len(m)}, nil
	}
	return token{}, syntaxErr("ký tự không hợp lệ %q", rest[:1])
}

// lexA1Ref reads an optional sheet prefix and a cell, cell range, column range or row range.
func lexA1Ref(src string, i int) (token, bool, error) {
	j, ref := i, &refTok{}
	if src[j] == '\'' {
		var name strings.Builder
		k := j + 1
		for ; k < len(src); k++ { // "''" inside quotes is one "'"
			if src[k] == '\'' {
				if k+1 >= len(src) || src[k+1] != '\'' {
					break
				}
				k++
			}
			name.WriteByte(src[k])
		}
		if name.Len() == 0 || k+1 >= len(src) || src[k+1] != '!' {
			return token{}, false, syntaxErr("tên trang tính không hợp lệ")
		}
		ref.sheet, ref.hasTab, j = name.String(), true, k+2
	} else if m := reIdent.FindString(src[j:]); m != "" && j+len(m) < len(src) && src[j+len(m)] == '!' {
		ref.sheet, ref.hasTab, j = m, true, j+len(m)+1
	}
	end, ok := a1Ends(src, j, ref)
	if !ok {
		if ref.hasTab {
			return token{}, false, syntaxErr("địa chỉ sau tên trang tính không hợp lệ")
		}
		return token{}, false, nil
	}
	return token{kind: tRef, start: i, end: end, ref: ref}, true, nil
}

func a1Ends(src string, j int, ref *refTok) (int, bool) {
	rest := src[j:]
	bounded := func(end int) bool { return !reAfter.MatchString(src[end:]) }
	if m := reCell.FindStringSubmatch(rest); m != nil {
		end := j + len(m[0])
		ref.a = cellEnd(m)
		if end < len(src) && src[end] == ':' {
			if m2 := reCell.FindStringSubmatch(src[end+1:]); m2 != nil && bounded(end+1+len(m2[0])) {
				ref.b, ref.isRange = cellEnd(m2), true
				return end + 1 + len(m2[0]), true
			}
		}
		return end, bounded(end)
	}
	for _, re := range []*regexp.Regexp{reCol, reRow} {
		m := re.FindStringSubmatch(rest)
		if m == nil {
			continue
		}
		colon := j + len(m[0])
		if colon >= len(src) || src[colon] != ':' {
			continue
		}
		m2 := re.FindStringSubmatch(src[colon+1:])
		if m2 == nil || !bounded(colon+1+len(m2[0])) {
			continue
		}
		end := colon + 1 + len(m2[0])
		ref.a, ref.b, ref.isRange = lineEnd(m, re == reCol), lineEnd(m2, re == reCol), true
		return end, true
	}
	return 0, false
}

func cellEnd(m []string) refEnd {
	col, row, _ := parseA1(m[2] + m[4])
	return refEnd{colN: col, rowN: row, hasR: true, hasC: true, absC: m[1] == "$", absR: m[3] == "$"}
}

func lineEnd(m []string, isCol bool) refEnd {
	if isCol {
		col, _, _ := parseA1(m[2] + "1")
		return refEnd{colN: col, hasC: true, absC: m[1] == "$"}
	}
	row, _ := strconv.Atoi(m[2])
	return refEnd{rowN: row, hasR: true, absR: m[1] == "$"}
}

// lexIDRef reads "{…}" or "{…}:{…}" at i.
func lexIDRef(src string, i int) (token, error) {
	a, end, err := idEnd(src, i)
	if err != nil {
		return token{}, err
	}
	ref := &refTok{a: a, sheet: a.tab, hasTab: a.hasTab}
	if end+1 < len(src) && src[end] == ':' && src[end+1] == '{' {
		b, end2, err := idEnd(src, end+1)
		if err != nil {
			return token{}, err
		}
		if a.hasR != b.hasR || a.hasC != b.hasC || a.hasTab != b.hasTab || a.tab != b.tab {
			return token{}, syntaxErr("hai đầu vùng không khớp")
		}
		ref.b, ref.isRange, end = b, true, end2
	} else if !a.hasR || !a.hasC {
		return token{}, syntaxErr("tham chiếu thiếu dòng hoặc cột")
	}
	return token{kind: tRef, start: i, end: end, ref: ref}, nil
}

func idEnd(src string, i int) (refEnd, int, error) {
	k := strings.IndexByte(src[i:], '}')
	if k < 0 {
		return refEnd{}, 0, syntaxErr("thiếu dấu }")
	}
	var e refEnd
	seen := map[string]bool{}
	for _, part := range strings.Split(src[i+1:i+k], ",") {
		key := part
		if len(part) > 2 && part[1] == ':' {
			key = part[:2]
		}
		if seen[key] {
			return refEnd{}, 0, syntaxErr("tham chiếu lặp %q", key)
		}
		seen[key] = true
		id := part[min(2, len(part)):]
		switch key {
		case "$r":
			e.absR = true
		case "$c":
			e.absC = true
		case "t:", "r:", "c:":
			if !live.ValidID(id) {
				return refEnd{}, 0, syntaxErr("mã không hợp lệ %q", id)
			}
			switch key[0] {
			case 't':
				e.tab, e.hasTab = id, true
			case 'r':
				e.row, e.hasR = id, true
			default:
				e.col, e.hasC = id, true
			}
		default:
			return refEnd{}, 0, syntaxErr("phần tham chiếu không hợp lệ %q", part)
		}
	}
	if !e.hasR && !e.hasC {
		return refEnd{}, 0, syntaxErr("tham chiếu rỗng")
	}
	return e, i + k + 1, nil
}

// node is a parsed formula expression.
type node struct {
	kind nodeKind
	num  float64
	str  string // string value, operator, function name (upper case) or error code
	args []*node
	ref  *refTok
	res  *rangeRef // set by the evaluator
}

type nodeKind int

const (
	nNum nodeKind = iota
	nStr
	nBool
	nErr
	nRef
	nName // unknown bare name: #NAME?
	nCall
	nBin
	nNeg
	nPlus
	nPct
	nMissing // an empty argument, as in IF(x,,1)
)

type parser struct {
	toks  []token
	i     int
	depth int
}

// parse reads a whole formula (with its leading "=").
func parse(src string, idForm bool) (*node, []token, error) {
	toks, err := lex(src, idForm)
	if err != nil {
		return nil, nil, err
	}
	p := &parser{toks: toks}
	n, err := p.expr()
	if err != nil {
		return nil, nil, err
	}
	if p.peek().kind != tEOF {
		return nil, nil, syntaxErr("thừa %q", p.peek().text)
	}
	return n, toks, nil
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) isOp(ops ...string) (string, bool) {
	t := p.peek()
	if t.kind == tOp {
		for _, o := range ops {
			if t.text == o {
				p.i++
				return o, true
			}
		}
	}
	return "", false
}

func (p *parser) binary(next func() (*node, error), ops ...string) (*node, error) {
	left, err := next()
	if err != nil {
		return nil, err
	}
	for {
		op, ok := p.isOp(ops...)
		if !ok {
			return left, nil
		}
		right, err := next()
		if err != nil {
			return nil, err
		}
		left = &node{kind: nBin, str: op, args: []*node{left, right}}
	}
}

// Precedence, loosest first: comparison, &, + -, * /, ^, %, unary - +.
func (p *parser) expr() (*node, error) {
	return p.binary(p.concat, "=", "<>", "<", "<=", ">", ">=")
}
func (p *parser) concat() (*node, error) { return p.binary(p.additive, "&") }
func (p *parser) additive() (*node, error) {
	return p.binary(p.mult, "+", "-")
}
func (p *parser) mult() (*node, error)  { return p.binary(p.power, "*", "/") }
func (p *parser) power() (*node, error) { return p.binary(p.postfix, "^") }

func (p *parser) postfix() (*node, error) {
	n, err := p.unary()
	for err == nil {
		if _, ok := p.isOp("%"); !ok {
			break
		}
		n = &node{kind: nPct, args: []*node{n}}
	}
	return n, err
}

func (p *parser) unary() (*node, error) {
	if op, ok := p.isOp("-", "+"); ok {
		n, err := p.unary()
		if err != nil {
			return nil, err
		}
		if op == "-" {
			return &node{kind: nNeg, args: []*node{n}}, nil
		}
		return &node{kind: nPlus, args: []*node{n}}, nil
	}
	return p.primary()
}

func (p *parser) primary() (*node, error) {
	t := p.peek()
	p.i++
	switch t.kind {
	case tNum:
		return &node{kind: nNum, num: t.num}, nil
	case tStr:
		return &node{kind: nStr, str: t.val}, nil
	case tErr:
		return &node{kind: nErr, str: strings.ToUpper(t.text)}, nil
	case tRef:
		return &node{kind: nRef, ref: t.ref}, nil
	case tLParen:
		if err := p.enter(); err != nil {
			return nil, err
		}
		n, err := p.expr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tRParen {
			return nil, syntaxErr("thiếu dấu )")
		}
		p.i++
		p.depth--
		return n, nil
	case tIdent:
		name := strings.ToUpper(t.text)
		if p.peek().kind == tLParen {
			p.i++
			return p.call(name)
		}
		switch name {
		case "TRUE", "FALSE":
			return &node{kind: nBool, num: map[bool]float64{true: 1}[name == "TRUE"]}, nil
		}
		return &node{kind: nName, str: name}, nil
	}
	return nil, syntaxErr("thiếu giá trị")
}

func (p *parser) enter() error {
	if p.depth++; p.depth > maxNesting {
		return syntaxErr("lồng quá %d tầng", maxNesting)
	}
	return nil
}

func (p *parser) call(name string) (*node, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	n := &node{kind: nCall, str: name}
	if p.peek().kind == tRParen {
		p.i++
		p.depth--
		return n, nil
	}
	for {
		if k := p.peek().kind; k == tSep || k == tRParen {
			n.args = append(n.args, &node{kind: nMissing})
		} else {
			a, err := p.expr()
			if err != nil {
				return nil, err
			}
			n.args = append(n.args, a)
		}
		switch p.peek().kind {
		case tSep:
			p.i++
		case tRParen:
			p.i++
			p.depth--
			return n, nil
		default:
			return nil, syntaxErr("thiếu dấu ) sau đối số")
		}
	}
}

// ErrUnknownTab means a formula names a tab that does not exist; UnknownTabError carries the name.
var ErrUnknownTab = errors.New("không có trang tính này")

type UnknownTabError struct{ Name string }

func (e *UnknownTabError) Error() string        { return fmt.Sprintf("không có trang tính %q", e.Name) }
func (e *UnknownTabError) Is(target error) bool { return target == ErrUnknownTab }

// OutsideError means a formula references beyond a tab's extent; Rows and Cols are the extent the tab needs.
type OutsideError struct {
	Tab        string // tab id
	Name       string // tab name, for messages
	Rows, Cols int
}

func (e *OutsideError) Error() string {
	return fmt.Sprintf("%v: trang tính %q cần %d dòng, %d cột", ErrOutside, e.Name, e.Rows, e.Cols)
}
func (e *OutsideError) Is(target error) bool { return target == ErrOutside }

// ErrTooLong means the stored (id-form) formula would exceed the cell input limit.
var ErrTooLong = fmt.Errorf("công thức quá dài (tối đa %d ký tự khi lưu)", MaxInputRunes)

// ToIDForm converts a typed formula to its stored id form; other input is returned as is.
// Errors: ErrSyntax; *UnknownTabError; *OutsideError (one per tab, errors.Join when several, in tab order)
// so the caller can create the missing rows/columns and retry; ErrTooLong.
func ToIDForm(g *Grid, tab, a1 string) (string, error) {
	if !strings.HasPrefix(a1, "=") {
		return a1, nil
	}
	_, toks, err := parse(a1, false)
	if err != nil {
		return "", err
	}
	need := map[string]*OutsideError{}
	var b strings.Builder
	prev := 0
	for _, t := range toks {
		b.WriteString(a1[prev:t.start])
		prev = t.end
		switch t.kind {
		case tRef:
			s, err := g.idRef(tab, t.ref, need)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
		case tSep:
			b.WriteByte(',')
		default:
			b.WriteString(t.text)
		}
	}
	var outside []error
	for _, t := range g.tabs {
		if e := need[t.ID]; e != nil {
			outside = append(outside, e)
		}
	}
	switch len(outside) {
	case 0:
	case 1:
		return "", outside[0]
	default:
		return "", errors.Join(outside...)
	}
	if utf8.RuneCountInString(b.String()) > MaxInputRunes {
		return "", ErrTooLong
	}
	return b.String(), nil
}

// idRef writes a reference in id form; ranks beyond the extent are recorded in need instead.
func (g *Grid) idRef(home string, r *refTok, need map[string]*OutsideError) (string, error) {
	tab, tabPart := home, ""
	if r.hasTab {
		t, ok := g.TabByName(r.sheet)
		if !ok {
			return "", &UnknownTabError{Name: r.sheet}
		}
		tab, tabPart = t.ID, "t:"+t.ID
	}
	name := ""
	for _, t := range g.tabs {
		if t.ID == tab {
			name = t.Name
		}
	}
	grow := func(rows, cols int) {
		e := need[tab]
		if e == nil {
			n, c := g.Extent(tab)
			e = &OutsideError{Tab: tab, Name: name, Rows: n, Cols: c}
			need[tab] = e
		}
		e.Rows, e.Cols = max(e.Rows, rows), max(e.Cols, cols)
	}
	end := func(e refEnd) string {
		parts := []string{}
		if tabPart != "" {
			parts = append(parts, tabPart)
		}
		if e.hasR {
			id, ok := g.RowID(tab, e.rowN)
			if !ok {
				grow(e.rowN, 0)
			}
			parts = append(parts, "r:"+id)
		}
		if e.hasC {
			id, ok := g.ColID(tab, e.colN)
			if !ok {
				grow(0, e.colN)
			}
			parts = append(parts, "c:"+id)
		}
		if e.hasR && e.absR {
			parts = append(parts, "$r")
		}
		if e.hasC && e.absC {
			parts = append(parts, "$c")
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if !r.isRange {
		return end(r.a), nil
	}
	return end(r.a) + ":" + end(r.b), nil
}

// ToA1Form shows a stored formula with A1 addresses; references to gone rows, columns or tabs show #REF!.
func ToA1Form(g *Grid, tab, id string) string {
	if !strings.HasPrefix(id, "=") {
		return id
	}
	toks, err := lex(id, true)
	if err != nil {
		return id
	}
	var b strings.Builder
	prev := 0
	for _, t := range toks {
		b.WriteString(id[prev:t.start])
		prev = t.end
		if t.kind == tRef {
			b.WriteString(g.a1Ref(tab, t.ref))
		} else {
			b.WriteString(t.text)
		}
	}
	return b.String()
}

func (g *Grid) a1Ref(home string, r *refTok) string {
	s, ok := g.resolve(home, r)
	if !ok {
		return "#REF!"
	}
	prefix := ""
	if r.hasTab {
		for _, t := range g.tabs {
			if t.ID == s.tab {
				prefix = "'" + strings.ReplaceAll(t.Name, "'", "''") + "'!"
			}
		}
	}
	end := func(e refEnd, row, col int) string {
		out := ""
		if e.hasC {
			out += dollar(e.absC) + colName(col)
		}
		if e.hasR {
			out += dollar(e.absR) + strconv.Itoa(row)
		}
		return out
	}
	if !r.isRange {
		return prefix + end(r.a, s.r0, s.c0)
	}
	// Ranks are normalized low..high; each $ flag stays with the end it was written on.
	// On an axis where both ends are the same row or column, flags follow the other axis's swap.
	lo, hi, rs, cs := r.a, r.b, s.rowSwap, s.colSwap
	if !r.a.hasR || r.a.row == r.b.row {
		rs = cs
	}
	if !r.a.hasC || r.a.col == r.b.col {
		cs = rs
	}
	if rs {
		lo.absR, hi.absR = hi.absR, lo.absR
	}
	if cs {
		lo.absC, hi.absC = hi.absC, lo.absC
	}
	return prefix + end(lo, s.r0, s.c0) + ":" + end(hi, s.r1, s.c1)
}

func dollar(abs bool) string {
	if abs {
		return "$"
	}
	return ""
}

// span is a resolved reference: 1-based inclusive ranks in one tab.
type span struct {
	tab              string
	r0, r1, c0, c1   int
	rowSwap, colSwap bool // the second end came first on that axis
}

// resolve maps a reference to ranks. A range end on a gone row or column shrinks to the nearest surviving
// one inside the range; a single reference to a gone cell, or an empty range, does not resolve.
func (g *Grid) resolve(home string, r *refTok) (span, bool) {
	s := span{tab: home}
	if r.hasTab {
		s.tab = r.sheet
	}
	rows, cols := g.rows[s.tab], g.cols[s.tab]
	if rows == nil {
		return s, false
	}
	if !r.isRange {
		s.r0, s.c0 = rows.rank[r.a.row], cols.rank[r.a.col]
		s.r1, s.c1 = s.r0, s.c0
		return s, s.r0 > 0 && s.c0 > 0
	}
	ok := true
	if r.a.hasR {
		s.r0, s.r1, s.rowSwap, ok = rows.span(g.goneRows, s.tab, r.a.row, r.b.row)
	} else {
		s.r0, s.r1 = 1, len(rows.ids)
	}
	if !ok {
		return s, false
	}
	if r.a.hasC {
		s.c0, s.c1, s.colSwap, ok = cols.span(g.goneCols, s.tab, r.a.col, r.b.col)
	} else {
		s.c0, s.c1 = 1, len(cols.ids)
	}
	return s, ok && s.r0 <= s.r1 && s.c0 <= s.c1
}

// span returns the ranks of the surviving entries between the positions of id1 and id2, inclusive.
func (a *axis) span(gone map[string]entry, tab, id1, id2 string) (lo, hi int, swapped, ok bool) {
	pos := func(id string) (entry, bool) {
		if n := a.rank[id]; n > 0 {
			return entry{id, a.ats[n-1], tab}, true
		}
		e, ok := gone[id]
		return e, ok && e.tab == tab
	}
	p, ok1 := pos(id1)
	q, ok2 := pos(id2)
	if !ok1 || !ok2 {
		return 0, 0, false, false
	}
	if swapped = less(q, p); swapped {
		p, q = q, p
	}
	at := func(i int) entry { return entry{a.ids[i], a.ats[i], tab} }
	lo = sort.Search(len(a.ids), func(i int) bool { return !less(at(i), p) })
	hi = sort.Search(len(a.ids), func(i int) bool { return less(q, at(i)) }) - 1
	return lo + 1, hi + 1, swapped, lo <= hi
}

// less orders by at, then id, as ranks do.
func less(x, y entry) bool { return x.at < y.at || x.at == y.at && x.id < y.id }

var (
	reStdNum   = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	reGroupNum = regexp.MustCompile(`^[+-]?[1-9][0-9]{0,2}(\.[0-9]{3})+(,[0-9]+)?$`)
	reCommaNum = regexp.MustCompile(`^[+-]?[0-9]*,[0-9]+$`)
)

// parseNumber reads numeric text: 12.5, 1e3, vi-VN 12,5 and 1.234.567,5, and a trailing %.
// Dots before groups of exactly three digits are grouping ("1.500" is 1500, money safety); "1.5" and "0.500" are decimals.
func parseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	div := 1.0
	if strings.HasSuffix(s, "%") {
		s, div = strings.TrimSpace(s[:len(s)-1]), 100
	}
	switch {
	case reGroupNum.MatchString(s):
		s = strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), ",", ".")
	case reStdNum.MatchString(s):
	case reCommaNum.MatchString(s):
		s = strings.Replace(s, ",", ".", 1)
	default:
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	return n / div, err == nil
}

// ParseInput turns text typed into a cell into the stored "in": a number, a bool, or the text unchanged
// (formulas and '-prefixed text included).
func ParseInput(typed string) any {
	if typed == "" || typed[0] == '=' || typed[0] == '\'' {
		return typed
	}
	switch strings.ToUpper(typed) {
	case "TRUE":
		return true
	case "FALSE":
		return false
	}
	if n, ok := parseNumber(typed); ok {
		return n
	}
	return typed
}

package doc

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// mergeSteps bounds the diff work of one merged field; past it the changed middle is replaced as a whole, which keeps both texts.
const mergeSteps = 500_000

type atom struct {
	t    string
	f    *Run
	word bool
}

func clings(r rune) bool {
	return r >= 0x300 && r <= 0x36F || r >= 0x1AB0 && r <= 0x1AFF || r >= 0x1DC0 && r <= 0x1DFF || r >= 0x20D0 && r <= 0x20FF ||
		r >= 0xFE00 && r <= 0xFE0F || r >= 0xFE20 && r <= 0xFE2F || r == zwj || r >= 0x1F3FB && r <= 0x1F3FF || r >= 0xE0020 && r <= 0xE007F
}

const zwj = 0x200D

func sameMark(a, b Run) bool {
	return a.B == b.B && a.I == b.I && a.C == b.C && a.A == b.A && sameSuggestion(a, b)
}

func sameSuggestion(a, b Run) bool { return a.S == b.S && a.K == b.K }

func joinRuns(runs []Run) []Run {
	out := []Run{}
	var text strings.Builder
	end := func() {
		if len(out) > 0 {
			out[len(out)-1].T = text.String()
		}
		text.Reset()
	}
	for _, r := range runs {
		if r.T == "" {
			continue
		}
		if len(out) == 0 || !sameMark(out[len(out)-1], r) {
			end()
			out = append(out, r)
		}
		text.WriteString(r.T)
	}
	end()
	return out
}

func atomsOf(runs []Run) []atom {
	runs = joinRuns(runs)
	size := 0
	for _, r := range runs {
		size += len(r.T)
	}
	out := make([]atom, 0, size)
	for _, r := range runs {
		f, start, joined := r, 0, false
		f.T = ""
		for i, c := range r.T {
			if i > 0 && !joined && !clings(c) {
				out = append(out, atom{t: r.T[start:i], f: &f})
				start = i
			}
			joined = c == zwj
		}
		out = append(out, atom{t: r.T[start:], f: &f})
	}
	digit := func(i int) bool { return i >= 0 && i < len(out) && isDigit(out[i]) }
	for i, a := range out {
		r, _ := utf8.DecodeRuneInString(a.t)
		out[i].word = wordy(r) || len(a.t) == 1 && strings.Contains(".,/:-", a.t) && digit(i-1) && digit(i+1)
	}
	return out
}

func isDigit(a atom) bool { return a.t[0] >= '0' && a.t[0] <= '9' }

func runsOf(atoms []atom) []Run {
	var runs []Run
	for i := 0; i < len(atoms); {
		var text strings.Builder
		f := atoms[i].f
		for ; i < len(atoms) && atoms[i].f == f; i++ {
			text.WriteString(atoms[i].t)
		}
		r := *f
		r.T = text.String()
		runs = append(runs, r)
	}
	return joinRuns(runs)
}

func unmatched(n int) []int { return slices.Repeat([]int{-1}, n) }

// matchAtoms pairs each atom of a with its atom in b, or -1 when b dropped it.
func matchAtoms(a, b []atom, left *int) []int {
	m := unmatched(len(a))
	lo, x, y := 0, len(a), len(b)
	for lo < x && lo < y && a[lo].t == b[lo].t && sameMark(*a[lo].f, *b[lo].f) {
		m[lo] = lo
		lo++
	}
	for x > lo && y > lo && a[x-1].t == b[y-1].t && sameMark(*a[x-1].f, *b[y-1].f) {
		x, y = x-1, y-1
		m[x] = y
	}
	if x > lo && y > lo {
		shortestEdit(a[lo:x], b[lo:y], m[lo:x], lo, left)
	}
	return m
}

// shortestEdit is Myers' greedy diff; it leaves m untouched when left runs out.
func shortestEdit(a, b []atom, m []int, shift int, left *int) {
	n, w, off := len(a), len(b), len(a)+len(b)+1
	v := make([]int32, 2*off+1)
	var trace [][]int32
	down := func(v []int32, mid, d, k int) bool { return k == -d || k != d && v[mid+k-1] < v[mid+k+1] }
	for d := 0; ; d++ {
		trace = append(trace, slices.Clone(v[off-d-1:off+d+2]))
		for k := -d; k <= d; k += 2 {
			x := int(v[off+k-1]) + 1
			if down(v, off, d, k) {
				x = int(v[off+k+1])
			}
			for *left--; x < n && x-k < w && a[x].t == b[x-k].t; x++ {
				*left--
			}
			v[off+k] = int32(x)
			if *left <= 0 {
				*left = 0
				return
			}
			if x < n || x-k < w {
				continue
			}
			for y := x - k; d >= 0; d-- {
				u, k := trace[d], x-y
				px := int(u[d+1+k-1]) + 1
				pk := k - 1
				if down(u, d+1, d, k) {
					px, pk = int(u[d+1+k+1]), k+1
				}
				for x > px {
					x, y = x-1, y-1
					m[x] = y + shift
				}
				if pk > k {
					y--
				} else {
					x--
				}
			}
			return
		}
	}
}

// slot is one place of a merged sequence: the index in base, ours and current, or -1.
type slot struct{ b, o, c int }

// weave orders both sides' additions around the base; at one place ours comes first, so a person's typing is never split by another's.
func weave(mo, mc []int, no, nc int) []slot {
	out := make([]slot, 0, len(mo)+no+nc+1)
	po, pc := 0, 0
	for i := 0; i <= len(mo); i++ {
		s := slot{i, no, nc}
		if i < len(mo) {
			s.o, s.c = mo[i], mc[i]
		}
		for ; po < s.o; po++ {
			out = append(out, slot{-1, po, -1})
		}
		for ; pc < s.c; pc++ {
			out = append(out, slot{-1, -1, pc})
		}
		if i < len(mo) {
			out = append(out, s)
			po, pc = max(po, s.o+1), max(pc, s.c+1)
		}
	}
	return out
}

func mergeMark(b, o, c Run) Run {
	f := c
	if o.B != b.B {
		f.B = o.B
	}
	if o.I != b.I {
		f.I = o.I
	}
	if o.C != b.C {
		f.C = o.C
	}
	if o.A != b.A {
		f.A = o.A
	}
	if !sameSuggestion(o, b) && sameSuggestion(c, b) {
		f.S, f.K, f.U, f.N, f.W = o.S, o.K, o.U, o.N, o.W
	}
	return f
}

func sameRuns(a, b []Run) bool { return slices.EqualFunc(joinRuns(a), joinRuns(b), sameText) }

func sameText(a, b Run) bool { return a.T == b.T && sameMark(a, b) }

func mergeRuns(base, ours, cur []Run, left *int) []Run {
	switch {
	case sameRuns(base, cur):
		return joinRuns(ours)
	case sameRuns(base, ours), sameRuns(ours, cur):
		return joinRuns(cur)
	}
	b, o, c := atomsOf(base), atomsOf(ours), atomsOf(cur)
	return weaveAtoms(b, o, c, matchWords(b, o, left), matchWords(b, c, left))
}

func width(rows [][][]Run) int {
	w := 0
	for _, r := range rows {
		w = max(w, len(r))
	}
	return w
}

func cellAt(rows [][][]Run, i, j int) []Run {
	if i < 0 || i >= len(rows) || j < 0 || j >= len(rows[i]) {
		return nil
	}
	return rows[i][j]
}

func lineKey(cells [][]Run) string {
	for len(cells) > 0 && len(joinRuns(cells[len(cells)-1])) == 0 {
		cells = cells[:len(cells)-1]
	}
	var b strings.Builder
	for _, c := range cells {
		for _, r := range joinRuns(c) {
			b.WriteString(r.T)
			b.WriteByte(1)
		}
		b.WriteByte(0)
	}
	return b.String()
}

// matchLines pairs the rows or columns of two versions: by place when the count is the same, else around the equal lines at both ends.
func matchLines(a, b []string) []int {
	m := unmatched(len(a))
	lo, x, y := 0, len(a), len(b)
	if x != y {
		for lo < x && lo < y && a[lo] == b[lo] {
			m[lo] = lo
			lo++
		}
		for x > lo && y > lo && a[x-1] == b[y-1] {
			x, y = x-1, y-1
			m[x] = y
		}
	}
	for ; lo < x && lo < y; lo++ {
		m[lo] = lo
	}
	return m
}

func matchTable(base, side [][][]Run) (rows, cols []int) {
	keys := func(t [][][]Run) []string {
		out := make([]string, len(t))
		for i, r := range t {
			out[i] = lineKey(r)
		}
		return out
	}
	rows = matchLines(keys(base), keys(side))
	colKeys := func(pick func(i, j int) []Run, n int) []string {
		out := make([]string, n)
		for j := range out {
			var cells [][]Run
			for i, k := range rows {
				if k >= 0 {
					cells = append(cells, pick(i, j))
				}
			}
			out[j] = lineKey(cells)
		}
		return out
	}
	return rows, matchLines(colKeys(func(i, j int) []Run { return cellAt(base, i, j) }, width(base)),
		colKeys(func(i, j int) []Run { return cellAt(side, rows[i], j) }, width(side)))
}

// mergeRows merges a table cell by cell; a row or column removed on one side stays only for text the other side added to it.
func mergeRows(base, ours, cur [][][]Run, left *int) [][][]Run {
	or, oc := matchTable(base, ours)
	cr, cc := matchTable(base, cur)
	rows, cols := weave(or, cr, len(ours), len(cur)), weave(oc, cc, width(ours), width(cur))
	gone := func(s slot) bool { return s.b >= 0 && (s.o < 0 || s.c < 0) }
	usedCol := make([]bool, len(cols))
	var kept [][][]Run
	for _, r := range rows {
		line, used := make([][]Run, len(cols)), !gone(r)
		for j, c := range cols {
			line[j] = mergeRuns(cellAt(base, r.b, c.b), cellAt(ours, r.o, c.o), cellAt(cur, r.c, c.c), left)
			used = used || len(line[j]) > 0
			usedCol[j] = usedCol[j] || !gone(c) || len(line[j]) > 0
		}
		if used {
			kept = append(kept, line)
		}
	}
	out := [][][]Run{}
	for _, line := range kept {
		var cells [][]Run
		for j, c := range line {
			if usedCol[j] {
				cells = append(cells, c)
			}
		}
		if len(cells) > 0 {
			out = append(out, cells)
		}
	}
	if len(out) == 0 && len(ours) > 0 {
		return [][][]Run{{{}}}
	}
	return out
}

// restoreRuns puts text back that was deleted: text that is already there stays as it is, so two people undoing one deletion restore it once.
func restoreRuns(ours, cur []Run, left *int) []Run {
	o, c := atomsOf(ours), atomsOf(cur)
	m := matchWords(o, c, left).m
	if words, found := counted(o, m); sameRuns(ours, cur) || words > 0 && found == words {
		return joinRuns(cur)
	}
	var there []atom
	for i, j := range m {
		if j >= 0 {
			there = append(there, o[i])
		}
	}
	return mergeRuns(runsOf(there), ours, cur, left)
}

// counted returns how many words atoms holds and how many of them are matched.
func counted(atoms []atom, m []int) (words, found int) {
	for _, t := range tokensOf(atoms) {
		if !t.word {
			continue
		}
		words++
		if m[t.at] >= 0 {
			found++
		}
	}
	return words, found
}

func restoreRows(ours, cur [][][]Run, left *int) [][][]Run {
	flat := func(rows [][][]Run) []atom {
		var out []atom
		for _, r := range rows {
			for _, c := range r {
				out = append(append(out, atomsOf(c)...), atom{t: "\n", f: &Run{}})
			}
		}
		return out
	}
	o := flat(ours)
	words, found := counted(o, matchWords(o, flat(cur), left).m)
	back := 2*found >= words
	if words == 0 {
		back = len(cur) >= len(ours) && width(cur) >= width(ours)
	}
	if back {
		return mergeRows(cur, cur, cur, left)
	}
	return mergeRows(nil, ours, cur, left)
}

// Merge is the doc kind's three-way merge of one field; ours nil stands for a deleted block, base null for text being put back.
func Merge(field string, base, ours, cur json.RawMessage, budget *int) (json.RawMessage, error) {
	left := min(*budget, mergeSteps)
	*budget -= left
	defer func() { *budget += left }()
	var out any
	var err error
	switch field {
	case "runs":
		out, err = mergeField(base, ours, cur, func(raw json.RawMessage) error { return validRuns(raw, true) },
			func(b, o, c []Run) any { return mergeRuns(b, o, c, &left) }, func(o, c []Run) any { return restoreRuns(o, c, &left) })
	case "rows":
		out, err = mergeField(base, ours, cur, validTable,
			func(b, o, c [][][]Run) any { return mergeRows(b, o, c, &left) }, func(o, c [][][]Run) any { return restoreRows(o, c, &left) })
	default:
		err = errors.New("trường này không gộp được")
	}
	if err != nil {
		return nil, err
	}
	return Marshal(out)
}

func mergeField[T any](base, ours, cur json.RawMessage, valid func(json.RawMessage) error, merge func(b, o, c T) any, restore func(o, c T) any) (any, error) {
	empty := isNull(base) || string(base) == "[]"
	if !empty {
		if err := valid(base); err != nil {
			return nil, err
		}
	}
	if ours != nil && !isNull(ours) {
		if err := valid(ours); err != nil {
			return nil, err
		}
	}
	var side [3]T
	for i, raw := range []json.RawMessage{base, ours, cur} {
		if raw == nil {
			continue
		}
		if err := json.Unmarshal(raw, &side[i]); err != nil {
			return nil, err
		}
	}
	if isNull(base) {
		return restore(side[1], side[2]), nil
	}
	return merge(side[0], side[1], side[2]), nil
}

package doc

import (
	"slices"
	"strings"
)

// wordy reports whether r belongs to a word by itself. Scripts written without spaces are left out, so there each character stands alone.
func wordy(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r == '_' || r >= 'a' && r <= 'z' || r >= 0xAC00 && r <= 0xD7A3 ||
		r >= 0xC0 && r <= 0x1FFF && r != 0xD7 && r != 0xF7 && !(r >= 0xE00 && r <= 0xEFF) && !(r >= 0x1000 && r <= 0x109F) && !(r >= 0x1780 && r <= 0x17FF)
}

// isWord also holds for a . , / : or - between two digits, so a number, a date or a time is one word.
func isWord(a atom) bool { return a.word }

func isGap(a atom) bool { return !isWord(a) }

// token is a word, or one character between words; at and end are its atoms.
type token struct {
	atom
	at, end int
	word    bool
}

func tokensOf(atoms []atom) []token {
	var out []token
	for i := 0; i < len(atoms); {
		word, j := isWord(atoms[i]), i+1
		for word && j < len(atoms) && isWord(atoms[j]) && sameSuggestion(*atoms[i].f, *atoms[j].f) {
			j++
		}
		var text strings.Builder
		for k := i; k < j; k++ {
			if k > i {
				text.WriteByte(0)
			}
			text.WriteString(atoms[k].t)
		}
		out = append(out, token{atom{t: text.String(), f: atoms[i].f}, i, j, word})
		i = j
	}
	return out
}

func atomsIn(ts []token) []atom {
	out := make([]atom, len(ts))
	for i, t := range ts {
		out[i] = t.atom
	}
	return out
}

// matchTokens pairs the words first and then, between two paired words, what separates them.
func matchTokens(a, b []token, left *int) []int {
	pick := func(ts []token) (at []int, words []atom) {
		for i, t := range ts {
			if t.word {
				at, words = append(at, i), append(words, t.atom)
			}
		}
		return at, words
	}
	m, x, y := unmatched(len(a)), 0, 0
	fill := func(i, j int) {
		for n, k := range matchAtoms(atomsIn(a[x:i]), atomsIn(b[y:j]), left) {
			if k >= 0 {
				m[x+n] = y + k
			}
		}
	}
	wa, as := pick(a)
	wb, bs := pick(b)
	for n, k := range matchAtoms(as, bs, left) {
		if k < 0 {
			continue
		}
		fill(wa[n], wb[k])
		m[wa[n]] = wb[k]
		x, y = wa[n]+1, wb[k]+1
	}
	fill(len(a), len(b))
	return m
}

// hunk is one changed place of a side. unit: its text was retyped, so it is kept or dropped whole. gap: where letters were added to a
// kept text, or -1. tok: the one base token it changes, or -1. whole: its added text belongs to a word.
type hunk struct {
	a0, a1, b0, b1, tok, gap int
	whole, unit              bool
}

func (h hunk) retyped() bool { return h.b1-h.b0 > 2*(h.a1-h.a0) }

type sideMatch struct {
	m     []int
	hunks []hunk
}

// matchWords pairs the atoms of a with those of b by whole words; letters are compared only inside one changed place.
func matchWords(a, b []atom, left *int) sideMatch {
	ta, tb, out := tokensOf(a), tokensOf(b), sideMatch{m: unmatched(len(a))}
	from := func(ts []token, i, end int) int {
		if i < len(ts) {
			return ts[i].at
		}
		return end
	}
	x, y := 0, 0
	for i, j := range append(matchTokens(ta, tb, left), len(tb)) {
		if j < 0 {
			continue
		}
		if i > x || j > y {
			h := hunk{a0: from(ta, x, len(a)), a1: from(ta, i, len(a)), b0: from(tb, y, len(b)), b1: from(tb, j, len(b)), tok: -1, gap: -1}
			if i == x+1 {
				h.tok = x
			}
			alignHunk(a, b, &h, out.m, left)
			switch {
			case j == y+1 || h.gap == h.a1:
				h.whole = tb[y].word
			case h.gap == h.a0:
				h.whole = tb[j-1].word
			}
			if n := len(out.hunks) - 1; h.unit && n >= 0 && out.hunks[n].unit && !slices.ContainsFunc(a[out.hunks[n].a1:h.a0], isWord) {
				last := &out.hunks[n]
				unpair(out.m[last.a1:h.a0])
				last.a1, last.b1, last.tok = h.a1, h.b1, -1
			} else {
				out.hunks = append(out.hunks, h)
			}
		}
		if i < len(ta) {
			for k := range ta[i].end - ta[i].at {
				out.m[ta[i].at+k] = tb[j].at + k
			}
		}
		x, y = i+1, j+1
	}
	return out
}

func unpair(m []int) {
	for i := range m {
		m[i] = -1
	}
}

func alignHunk(a, b []atom, h *hunk, m []int, left *int) {
	old, now := a[h.a0:h.a1], b[h.b0:h.b1]
	n, w := len(old), len(now)
	if n == 0 || w == 0 {
		return
	}
	other := func(x atom) bool { return !sameSuggestion(*x.f, *old[0].f) }
	if slices.ContainsFunc(old, other) || slices.ContainsFunc(now, other) {
		at, kept := matchAtoms(old, now, left), 0
		for _, j := range at {
			if j >= 0 {
				kept++
			}
		}
		if h.unit = kept < min(n, w); h.unit {
			return
		}
		for i, j := range at {
			if j >= 0 {
				m[h.a0+i] = h.b0 + j
			}
		}
		return
	}
	p, e := 0, 0
	for p < n && p < w && old[p].t == now[p].t {
		p++
	}
	for e < n-p && e < w-p && old[n-1-e].t == now[w-1-e].t {
		e++
	}
	mid := now[p : w-e]
	if n > w {
		mid = old[p : n-e]
	}
	acrossWords := p > 0 && e > 0 && isWord(old[p-1]) && isWord(old[n-e]) && slices.ContainsFunc(mid, isWord) && slices.ContainsFunc(mid, isGap)
	if p+e < n && p+e < w || acrossWords {
		h.unit = true
		return
	}
	for i := range p {
		m[h.a0+i] = h.b0 + i
	}
	for i := 1; i <= e; i++ {
		m[h.a1-i] = h.b1 - i
	}
	if p+e < w {
		h.gap = h.a0 + p
	}
}

func struck(f *Run) bool { return f.S != "" && f.K == "-" }

func textOf(atoms []atom) string {
	var b strings.Builder
	for _, a := range atoms {
		b.WriteString(a.t)
	}
	return b.String()
}

// keepWords makes a word that one side added letters to a unit when the other side removed it or changed it another way at the same
// place, so the new word stays whole instead of leaving its added letters behind. A number both sides changed is kept twice: any mix of
// the two is a number nobody typed.
func keepWords(base []atom, o, c *sideMatch, ours, cur []atom) {
	type found struct {
		side *sideMatch
		i    int
	}
	var out []found
	scan := func(side, other *sideMatch, mine, theirs []atom) {
		for i, h := range side.hunks {
			if h.gap < 0 || !h.whole {
				continue
			}
			gone := true
			for k := h.a0; k < h.a1; k++ {
				j := other.m[k]
				gone = gone && (j < 0 || struck(theirs[j].f) && !struck(base[k].f))
			}
			r := slices.IndexFunc(other.hunks, func(r hunk) bool {
				return r.gap >= 0 && r.a0 == h.a0 && r.a1 == h.a1 && r.whole && (r.gap == h.gap || r.retyped() || h.retyped())
			})
			if gone || r >= 0 && textOf(mine[h.b0:h.b1]) != textOf(theirs[other.hunks[r].b0:other.hunks[r].b1]) {
				out = append(out, found{side, i})
			}
		}
	}
	scan(o, c, ours, cur)
	scan(c, o, cur, ours)
	for i, h := range o.hunks {
		if h.tok < 0 || h.b0 == h.b1 || !slices.ContainsFunc(base[h.a0:h.a1], isDigit) {
			continue
		}
		j := slices.IndexFunc(c.hunks, func(r hunk) bool { return r.tok == h.tok && r.b1 > r.b0 })
		if j >= 0 && textOf(ours[h.b0:h.b1]) != textOf(cur[c.hunks[j].b0:c.hunks[j].b1]) {
			out = append(out, found{o, i}, found{c, j})
		}
	}
	for _, f := range out {
		h := &f.side.hunks[f.i]
		unpair(f.side.m[h.a0:h.a1])
		h.unit = true
	}
}

// placed is one atom of the merged text with where it came from; tok is the base token it belongs to, or -1.
type placed struct {
	slot
	a   atom
	tok int
}

func atomsAt(items []placed) []atom {
	out := make([]atom, len(items))
	for i, x := range items {
		out[i] = x.a
	}
	return out
}

// holds returns where in big the whole words of small stand, or -1.
func holds(big, small []atom) int {
	a, b := tokensOf(big), tokensOf(small)
	same := func(x, y token) bool { return x.t == y.t && sameSuggestion(*x.f, *y.f) }
	if !slices.ContainsFunc(b, func(t token) bool { return t.word }) {
		if slices.EqualFunc(a, b, same) {
			return 0
		}
		return -1
	}
	for i := 0; i+len(b) <= len(a); i++ {
		if slices.EqualFunc(a[i:i+len(b)], b, same) {
			return a[i].at
		}
	}
	return -1
}

// placeInserts counts an addition both sides made at one place once.
func placeInserts(added []placed) []placed {
	var o, c []placed
	for _, x := range added {
		if x.o >= 0 {
			o = append(o, x)
		} else {
			c = append(c, x)
		}
	}
	if len(o) == 0 || len(c) == 0 {
		return added
	}
	if at := holds(atomsAt(c), atomsAt(o)); at >= 0 {
		for i, x := range o {
			c[at+i].o = x.o
		}
		return c
	}
	if at := holds(atomsAt(o), atomsAt(c)); at >= 0 {
		for i, x := range c {
			o[at+i].c = x.c
		}
		return o
	}
	return added
}

// wordAt numbers the unbroken stretch of word letters each atom is in.
func wordAt(atoms []atom) []int {
	out, n := make([]int, len(atoms)), 0
	for i, a := range atoms {
		if out[i] = n; !isWord(a) {
			n++
		}
	}
	return out
}

// spaced puts a space between two words that end up side by side but were one word in neither version.
func spaced(items []placed, ours, cur []atom) []atom {
	wo, wc := wordAt(ours), wordAt(cur)
	together := func(at []int, i, j int) bool { return i >= 0 && j >= 0 && at[i] == at[j] }
	out := make([]atom, 0, len(items))
	note := func(p, q placed) *Run {
		for _, x := range []placed{p, q} {
			if x.b < 0 && x.o >= 0 && x.c < 0 {
				if f := x.a.f; f.S != "" && f.K == "+" {
					return &Run{S: f.S, K: f.K, U: f.U, N: f.N, W: f.W}
				}
				break
			}
		}
		return &Run{}
	}
	for i, q := range items {
		if i > 0 {
			p := items[i-1]
			if isWord(p.a) && isWord(q.a) && !(p.tok >= 0 && p.tok == q.tok) && !together(wo, p.o, q.o) && !together(wc, p.c, q.c) {
				out = append(out, atom{t: " ", f: note(p, q)})
			}
		}
		out = append(out, q.a)
	}
	return out
}

// tokenIds returns the base token each base atom is in, and the one each atom that side added letters to belongs to.
func tokenIds(base, side []atom, s sideMatch) (of, added []int) {
	of, added = unmatched(len(base)), unmatched(len(side))
	for i, t := range tokensOf(base) {
		for k := t.at; k < t.end; k++ {
			of[k] = i
		}
	}
	for _, h := range s.hunks {
		if h.gap >= 0 && !h.unit && h.tok >= 0 {
			for j := h.b0; j < h.b1; j++ {
				added[j] = h.tok
			}
		}
	}
	return of, added
}

func weaveAtoms(base, ours, cur []atom, o, c sideMatch) []Run {
	keepWords(base, &o, &c, ours, cur)
	of, addedO := tokenIds(base, ours, o)
	_, addedC := tokenIds(base, cur, c)
	items := make([]placed, 0, len(ours)+len(cur))
	var added []placed
	flush := func(next int) {
		last := -1
		if len(items) > 0 {
			last = items[len(items)-1].tok
		}
		var parts [3][]placed
		for _, x := range added {
			n := 1
			if x.tok >= 0 && x.tok == last {
				n = 0
			} else if x.tok >= 0 && x.tok == next {
				n = 2
			}
			parts[n] = append(parts[n], x)
		}
		items = append(items, placeInserts(slices.Concat(parts[0], parts[1], parts[2]))...)
		added = nil
	}
	for _, s := range weave(o.m, c.m, len(ours), len(cur)) {
		switch {
		case s.b < 0 && s.o >= 0:
			added = append(added, placed{s, ours[s.o], addedO[s.o]})
		case s.b < 0:
			added = append(added, placed{s, cur[s.c], addedC[s.c]})
		case s.o >= 0 && s.c >= 0:
			flush(of[s.b])
			a := cur[s.c]
			if !sameMark(*base[s.b].f, *ours[s.o].f) {
				f := mergeMark(*base[s.b].f, *ours[s.o].f, *a.f)
				a.f = &f
			}
			items = append(items, placed{s, a, of[s.b]})
		}
	}
	flush(-1)
	return runsOf(spaced(items, ours, cur))
}

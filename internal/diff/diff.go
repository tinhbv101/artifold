// Package diff compares text line by line (Myers) and within a line by words, with size caps.
package diff

import (
	"errors"
	"slices"
	"strings"
	"unicode"
)

const (
	MaxLines  = 20000
	MaxBytes  = 2 << 20
	context   = 3
	maxEdits  = 1000
	maxTokens = 5000
)

const (
	Same = "="
	Del  = "-"
	Add  = "+"
)

var ErrTooLarge = errors.New("tệp quá lớn để so sánh")

// Line is one line of a hunk; Old and New are 1-based line numbers, 0 on the side the line is absent from.
type Line struct {
	Op   string `json:"op"`
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

type Hunk struct {
	OldStart int    `json:"old_start"`
	OldLines int    `json:"old_lines"`
	NewStart int    `json:"new_start"`
	NewLines int    `json:"new_lines"`
	Lines    []Line `json:"lines"`
}

type Span struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func tooLarge(s string) bool {
	return len(s) > MaxBytes || strings.Count(s, "\n") > MaxLines
}

// Lines diffs a and b, CRLF read as LF, into unified hunks with three lines of context.
func Lines(a, b string) ([]Hunk, error) {
	if tooLarge(a) || tooLarge(b) {
		return nil, ErrTooLarge
	}
	return hunks(script(splitLines(a), splitLines(b))), nil
}

func hunks(ops []Line) []Hunk {
	var out []Hunk
	for i := 0; i < len(ops); {
		if ops[i].Op == Same {
			i++
			continue
		}
		start := max(0, i-context)
		end := i
		for j := i; j < len(ops); j++ {
			if ops[j].Op != Same {
				end = j + 1
			} else if j-end >= 2*context {
				break
			}
		}
		end = min(len(ops), end+context)
		out = append(out, newHunk(ops[start:end]))
		i = end
	}
	return out
}

func newHunk(ls []Line) Hunk {
	h := Hunk{Lines: slices.Clone(ls)}
	for _, l := range ls {
		if l.Op != Add {
			h.OldLines++
			if h.OldStart == 0 {
				h.OldStart = l.Old
			}
		}
		if l.Op != Del {
			h.NewLines++
			if h.NewStart == 0 {
				h.NewStart = l.New
			}
		}
	}
	return h
}

func script(a, b []string) []Line {
	ops := Edits(len(a), len(b), func(i, j int) bool { return a[i] == b[j] })
	out := make([]Line, 0, len(ops))
	i, j := 0, 0
	for _, op := range ops {
		switch op {
		case Same:
			out = append(out, Line{Same, i + 1, j + 1, a[i]})
			i, j = i+1, j+1
		case Del:
			out = append(out, Line{Del, i + 1, 0, a[i]})
			i++
		case Add:
			out = append(out, Line{Add, 0, j + 1, b[j]})
			j++
		}
	}
	return out
}

// Edits returns the shortest edit script from a to b, deletions before insertions in each change; past maxEdits
// the differing middle is replaced as a whole.
func Edits(n, m int, eq func(i, j int) bool) []string {
	pre := 0
	for pre < n && pre < m && eq(pre, pre) {
		pre++
	}
	suf := 0
	for suf < n-pre && suf < m-pre && eq(n-1-suf, m-1-suf) {
		suf++
	}
	mid := myers(n-pre-suf, m-pre-suf, func(i, j int) bool { return eq(pre+i, pre+j) })
	out := make([]string, 0, pre+len(mid)+suf)
	out = append(out, repeat(Same, pre)...)
	out = append(out, delsFirst(mid)...)
	return append(out, repeat(Same, suf)...)
}

func repeat(op string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = op
	}
	return out
}

func delsFirst(ops []string) []string {
	out := make([]string, 0, len(ops))
	for i := 0; i < len(ops); {
		if ops[i] == Same {
			out = append(out, Same)
			i++
			continue
		}
		j := i
		for j < len(ops) && ops[j] != Same {
			j++
		}
		run := ops[i:j]
		out = append(out, repeat(Del, count(run, Del))...)
		out = append(out, repeat(Add, count(run, Add))...)
		i = j
	}
	return out
}

func count(ops []string, op string) int {
	n := 0
	for _, o := range ops {
		if o == op {
			n++
		}
	}
	return n
}

func myers(n, m int, eq func(i, j int) bool) []string {
	whole := append(repeat(Del, n), repeat(Add, m)...)
	if n == 0 || m == 0 {
		return whole
	}
	limit := min(n+m, maxEdits)
	off := limit + 1
	v := make([]int32, 2*limit+3)
	var trace [][]int32
	for d := 0; d <= limit; d++ {
		trace = append(trace, slices.Clone(v[off-d-1:off+d+2]))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = int(v[off+k+1])
			} else {
				x = int(v[off+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && eq(x, y) {
				x, y = x+1, y+1
			}
			v[off+k] = int32(x)
			if x >= n && y >= m {
				return backtrack(trace, n, m)
			}
		}
	}
	return whole
}

func backtrack(trace [][]int32, n, m int) []string {
	var rev []string
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d]
		at := func(k int) int { return int(prev[k+d+1]) }
		k := x - y
		var pk int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			rev = append(rev, Same)
			x, y = x-1, y-1
		}
		if x == px {
			rev = append(rev, Add)
		} else {
			rev = append(rev, Del)
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		rev = append(rev, Same)
		x, y = x-1, y-1
	}
	slices.Reverse(rev)
	return rev
}

func tokens(s string) []string {
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); {
		j := i + 1
		if word(rs[i]) {
			for j < len(rs) && word(rs[j]) {
				j++
			}
		}
		out = append(out, string(rs[i:j]))
		i = j
	}
	return out
}

func word(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) }

// Inline diffs two short texts word by word; spans of the same op are merged.
func Inline(a, b string) []Span {
	ta, tb := tokens(a), tokens(b)
	if len(ta) > maxTokens || len(tb) > maxTokens {
		return merge([]Span{{Del, a}, {Add, b}})
	}
	var out []Span
	i, j := 0, 0
	for _, op := range Edits(len(ta), len(tb), func(i, j int) bool { return ta[i] == tb[j] }) {
		switch op {
		case Same:
			out = append(out, Span{Same, ta[i]})
			i, j = i+1, j+1
		case Del:
			out = append(out, Span{Del, ta[i]})
			i++
		case Add:
			out = append(out, Span{Add, tb[j]})
			j++
		}
	}
	return merge(out)
}

func merge(spans []Span) []Span {
	var out []Span
	for _, s := range spans {
		if s.Text == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Op == s.Op {
			out[n-1].Text += s.Text
			continue
		}
		out = append(out, s)
	}
	return out
}

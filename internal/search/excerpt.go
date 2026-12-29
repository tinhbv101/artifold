package search

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	excerptRunes = 160
	excerptWords = 16
	maxWordBytes = 64
)

type word struct {
	n, start, end int
	whole         bool
}

// eachWord calls fn with every word of s, its marks dropped, until fn returns false. text is reused between calls.
func eachWord(s string, fn func(w word, text []byte) bool) {
	var buf []byte
	w := word{start: -1}
	flush := func(end int) bool {
		if w.start < 0 {
			return true
		}
		w.end = end
		more := fn(w, buf)
		w, buf = word{n: w.n + 1, start: -1}, buf[:0]
		return more
	}
	for i, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if w.start < 0 {
				w.start = i
			}
			if len(buf) < maxWordBytes {
				buf = utf8.AppendRune(buf, indexRune(r))
			}
		case w.start >= 0 && unicode.Is(unicode.Mn, r):
		default:
			if !flush(i) {
				return
			}
		}
	}
	flush(len(s))
}

var viBase = func() map[rune]rune {
	m := map[rune]rune{'đ': 'd'}
	for base, forms := range map[rune]string{
		'a': "àảãáạăằẳẵắặâầẩẫấậ", 'e': "èẻẽéẹêềểễếệ", 'i': "ìỉĩíị", 'o': "òỏõóọôồổỗốộơờởỡớợ",
		'u': "ùủũúụưừửữứự", 'y': "ỳỷỹýỵ",
	} {
		for _, r := range forms {
			m[r] = base
		}
	}
	return m
}()

// FoldRune lower-cases r and drops its Vietnamese marks.
func FoldRune(r rune) rune {
	r = unicode.ToLower(r)
	if b, ok := viBase[r]; ok {
		return b
	}
	return r
}

// indexRune is FoldRune without đ, which the index keeps apart from d.
func indexRune(r rune) rune {
	if r = unicode.ToLower(r); r == 'đ' {
		return r
	}
	return FoldRune(r)
}

// cutTerm returns what follows term at the start of word; a d that starts term also stands for đ.
func cutTerm(word, term []byte) (rest []byte, ok bool) {
	if stroked, ok := bytes.CutPrefix(word, []byte("đ")); ok && term[0] == 'd' {
		return bytes.CutPrefix(stroked, term[1:])
	}
	return bytes.CutPrefix(word, term)
}

// Excerpt cuts body around the first place that has the most of query's words close together, whole words before prefixes. match is the byte range
// of the first of them, and page counts the form feeds before it; both are zero when only the database sees a match.
// It reads body once, unlike FTS5's snippet(), whose time grows with the square of the matches.
func Excerpt(body, query string) (text string, match []int, page int) {
	var terms [][]byte
	eachWord(query, func(_ word, t []byte) bool {
		terms = append(terms, bytes.Clone(t))
		return len(terms) < excerptWords
	})
	last := make([]word, len(terms))
	seen := make([]bool, len(terms))
	perfect := len(terms) * (len(terms) + 2)
	var best word
	most := 0
	eachWord(body, func(w word, t []byte) bool {
		hit := false
		for k, term := range terms {
			rest, ok := cutTerm(t, term)
			if !ok {
				continue
			}
			w.whole = len(rest) == 0
			if w.whole || !seen[k] || !last[k].whole || w.n-last[k].n >= excerptWords {
				last[k], seen[k], hit = w, true, true
			}
		}
		if !hit {
			return true
		}
		score := 0
		var first word
		for k, l := range last {
			if !seen[k] || w.n-l.n >= excerptWords {
				continue
			}
			if score == 0 || (l.whole && !first.whole) || (l.whole == first.whole && l.start < first.start) {
				first = l
			}
			score += len(terms) + 1
			if l.whole {
				score++
			}
		}
		if score > most {
			most, best = score, first
		}
		return most < perfect
	})
	if most == 0 {
		text, _, _ = cutAround(body, word{})
		return text, nil, 0
	}
	text, from, to := cutAround(body, best)
	return text, []int{from, to}, 1 + strings.Count(body[:best.start], "\f")
}

// cutAround returns up to excerptRunes of body around w, and w's byte range in it.
func cutAround(body string, w word) (text string, from, to int) {
	start := w.start
	for i := 0; i < excerptRunes/3 && start > 0; i++ {
		_, n := utf8.DecodeLastRuneInString(body[:start])
		start -= n
	}
	end := start
	for i := 0; i < excerptRunes && end < len(body); i++ {
		_, n := utf8.DecodeRuneInString(body[end:])
		end += n
	}
	text = strings.ReplaceAll(body[start:end], "\f", " ")
	from, to = w.start-start, min(w.end, end)-start
	if start > 0 {
		text = "…" + text
		from, to = from+len("…"), to+len("…")
	}
	if end < len(body) {
		text += "…"
	}
	return text, from, to
}

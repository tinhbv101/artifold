package glossary

import (
	"strings"
	"unicode"
)

const (
	vowels = "aàáảãạ ăằắẳẵặ âầấẩẫậ eèéẻẽẹ êềếểễệ iìíỉĩị oòóỏõọ ôồốổỗộ ơờớởỡợ uùúủũụ ưừứửữự yỳýỷỹỵ"
	tones  = "\u0300\u0301\u0309\u0303\u0323"
)

type joint [2]rune

var joined = joinTable()

func joinTable() map[joint]rune {
	out, rows := map[joint]rune{}, map[rune][]rune{}
	put := func(base, mark, to rune) {
		out[joint{base, mark}] = to
		out[joint{unicode.ToUpper(base), mark}] = unicode.ToUpper(to)
	}
	for _, row := range strings.Fields(vowels) {
		r := []rune(row)
		rows[r[0]] = r
		for i, tone := range []rune(tones) {
			put(r[0], tone, r[i+1])
		}
	}
	for _, s := range []joint{{'a', 'ă'}, {'a', 'â'}, {'e', 'ê'}, {'o', 'ô'}, {'o', 'ơ'}, {'u', 'ư'}} {
		mark := map[rune]rune{'ă': 0x306, 'ơ': 0x31b, 'ư': 0x31b}[s[1]]
		if mark == 0 {
			mark = 0x302
		}
		for i, from := range rows[s[0]] {
			put(from, mark, rows[s[1]][i])
		}
	}
	return out
}

// Compose joins Vietnamese letters written as a base letter and combining marks.
func Compose(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if n := len(out); n > 0 {
			if to, ok := joined[joint{out[n-1], r}]; ok {
				out[n-1] = to
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}

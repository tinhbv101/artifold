package sheet

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

const viAlphabet = "aăâbcdđeêfghijklmnoôơpqrstuưvwxyz"

var viToned = map[rune]string{
	'a': "aàảãáạ", 'ă': "ăằẳẵắặ", 'â': "âầẩẫấậ", 'e': "eèẻẽéẹ", 'ê': "êềểễếệ", 'i': "iìỉĩíị",
	'o': "oòỏõóọ", 'ô': "ôồổỗốộ", 'ơ': "ơờởỡớợ", 'u': "uùủũúụ", 'ư': "ưừửữứự", 'y': "yỳỷỹýỵ",
}

type viKey struct {
	primary []int
	tone    []int
	upper   []int
}

var viLetters = func() map[rune][2]int {
	m := map[rune][2]int{}
	for i, r := range []rune(viAlphabet) {
		m[r] = [2]int{i, 0}
	}
	for base, forms := range viToned {
		for tone, r := range []rune(forms) {
			if r != base {
				m[r] = [2]int{m[base][0], tone}
			}
		}
	}
	return m
}()

func viCollationKey(s string) viKey {
	var k viKey
	for _, r := range s {
		low := unicode.ToLower(r)
		up := 0
		if low != r {
			up = 1
		}
		prim, tone := 0, 0
		switch l, ok := viLetters[low]; {
		case ok:
			prim, tone = 3_000_000+l[0], l[1]
		case unicode.IsLetter(low):
			prim = 3_000_100 + int(low)
		case unicode.IsDigit(low):
			prim = 2_000_000 + int(low)
		default:
			prim = 1_000_000 + int(low)
		}
		k.primary, k.tone, k.upper = append(k.primary, prim), append(k.tone, tone), append(k.upper, up)
	}
	return k
}

// CompareVietnamese orders text by the Vietnamese alphabet, as sorted sheets and databases show it.
func CompareVietnamese(a, b string) int { return compareVietnamese(a, b) }

// compareVietnamese orders text the way the browser's Intl.Collator("vi") does for Vietnamese and ASCII text:
// letters by the Vietnamese alphabet, then tone marks, then lower case before upper case.
func compareVietnamese(a, b string) int {
	if a == b {
		return 0
	}
	ka, kb := viCollationKey(a), viCollationKey(b)
	return cmp.Or(slices.Compare(ka.primary, kb.primary), slices.Compare(ka.tone, kb.tone), slices.Compare(ka.upper, kb.upper), strings.Compare(a, b))
}

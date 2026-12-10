package search

import (
	"reflect"
	"testing"
)

func TestSplitSnippet(t *testing.T) {
	cases := []struct {
		in, plain string
		match     []int
	}{
		{"", "", nil},
		{"no marks", "no marks", nil},
		{"a \x02khám\x03 b \x02x\x03", "a khám b x", []int{2, 7}},
		{"\x02open", "open", nil},
	}
	for _, c := range cases {
		plain, match := SplitSnippet(c.in)
		if plain != c.plain || !reflect.DeepEqual(match, c.match) {
			t.Errorf("SplitSnippet(%q) = %q %v, want %q %v", c.in, plain, match, c.plain, c.match)
		}
	}
}

package pages

import "testing"

func TestMatchText(t *testing.T) {
	for _, c := range []struct {
		title, body, q, snippet string
		inTitle, ok             bool
	}{
		{"Bảng tính", "Mở một ô", "bang TINH", "", true, true},
		{"Khác", "Mở bảng tính", "bảng tính", "Mở bảng tính", false, true},
		{"Khác", "Mở bảng tính", "bảng xyz", "", false, false},
		{"Khác", "Mở", "  ", "", false, false},
	} {
		snippet, inTitle, ok := MatchText(c.title, c.body, c.q)
		if snippet != c.snippet || inTitle != c.inTitle || ok != c.ok {
			t.Errorf("%q: %q %v %v", c.q, snippet, inTitle, ok)
		}
	}
}

package search

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExcerpt(t *testing.T) {
	long := strings.Repeat("chữ nghĩa ", 100)
	for _, c := range []struct {
		name, body, query, has, mark string
		page                         int
	}{
		{"accents", "Điều khoản nghiệm thu", "NGHIEM", "Điều khoản nghiệm thu", "nghiệm", 1},
		{"prefix", "xin chào", "cha", "xin chào", "chào", 1},
		{"whole phrase of a joined word", "tệp so-lieu.csv", "so-lieu", "tệp so-lieu.csv", "so", 1},
		{"combining marks", "bie\u0302n ba\u0309n", "biên", "bie\u0302n ba\u0309n", "bie\u0302n", 1},
		{"words together beat the first word", "thu\f" + long + "\fbiên bản nghiệm thu đợt", "nghiệm thu", "biên bản nghiệm thu đợt", "nghiệm", 3},
		{"page of the match", "một\fhai\fba bốn", "bốn", "hai ba bốn", "bốn", 3},
		{"middle of a word is no match", "xin chào", "hao", "xin chào", "", 0},
		{"whole word beats an earlier prefix", "thuật toán " + long + "\fbiên bản thu tiền", "thu", "biên bản thu tiền", "thu", 2},
		{"whole word beside a prefix", "thu thuật", "thu", "thu thuật", "thu", 1},
		{"all words beat one whole word", "thu\f" + long + "\fthuật toán hay", "thu toan", "thuật toán hay", "toán", 3},
		{"a plain d is also đ", "đa dang", "da", "đa dang", "đa", 1},
		{"broken text", "a\xffb zebra", "zebra", "zebra", "zebra", 1},
		{"one endless word", "z" + strings.Repeat("ê", 5000), "z", "zê", "", 1},
	} {
		got, mark, page := Excerpt(c.body, c.query)
		if !strings.Contains(got, c.has) || page != c.page || strings.Contains(got, "\f") || utf8.RuneCountInString(got) > excerptRunes+2 {
			t.Errorf("%s: %q page %d", c.name, got, page)
		}
		if c.mark != "" && (len(mark) != 2 || got[mark[0]:mark[1]] != c.mark) {
			t.Errorf("%s: mark %v in %q", c.name, mark, got)
		}
		if len(mark) == 2 && (mark[0] < 0 || mark[1] > len(got) || mark[0] > mark[1]) {
			t.Errorf("%s: mark %v outside %d bytes", c.name, mark, len(got))
		}
	}
	if got, _, _ := Excerpt(long+"zebra "+long, "zebra"); !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Errorf("cut text = %q", got)
	}
}

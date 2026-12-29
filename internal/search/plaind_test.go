package search

import (
	"context"
	"testing"
)

func TestADTypedWithoutItsStrokeFindsWordsWithIt(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "Hợp đồng lao động", "Điều khoản thanh toán của bên thuê")
	put(t, ix, "p2", "Danh sách", "bảng dữ liệu")
	for q, want := range map[string]string{"hop dong": "p1", "HOP DONG": "p1", "dieu khoan": "p1", "đồng": "p1", "danh": "p2", "du lieu": "p2", "(dong": "p1"} {
		hits, err := ix.Search(context.Background(), q, 10)
		if err != nil || len(hits) != 1 || hits[0].PageID != want {
			t.Errorf("%q = %+v %v, want %s", q, hits, err, want)
		}
	}
	if hits, err := ix.Search(context.Background(), "đanh", 10); err != nil || len(hits) != 0 {
		t.Errorf("a typed đ must stay a đ: %+v %v", hits, err)
	}
}

func TestQueriesTryBothSpellingsOfAD(t *testing.T) {
	for q, want := range map[string]string{
		"hop dong":  `"hop"* AND ("dong"* OR "đong"*)`,
		"Dong":      `("Dong"* OR "Đong"*)`,
		"add":       `"add"*`,
		"đa":        `"đa"*`,
		"so-dong":   `("so-dong"* OR "so-đong"*)`,
		"d-d":       `("d-d"* OR "đ-d"* OR "d-đ"* OR "đ-đ"*)`,
		"d-d-d-d-d": `("d-d-d-d-d"* OR "đ-d-d-d-d"* OR "d-đ-d-d-d"* OR "đ-đ-d-d-d"*)`,
	} {
		if got := MatchQuery(q); got != want {
			t.Errorf("MatchQuery(%q) = %s, want %s", q, got, want)
		}
	}
	if got, want := WordQuery("dong a"), `("dong" OR "đong") AND "a"`; got != want {
		t.Errorf("WordQuery = %s, want %s", got, want)
	}
}

func TestExcerptMarksAWordWithAStrokeForAPlainD(t *testing.T) {
	for _, c := range []struct{ body, query, mark string }{
		{"ký hợp đồng thuê", "dong", "đồng"},
		{"dung sai, rồi đúng hạn", "dung han", "đúng"},
		{"Điều một", "di", "Điều"},
		{"đa dạng", "đang", ""},
		{"dạng", "đa", ""},
	} {
		got, mark, _ := Excerpt(c.body, c.query)
		if (mark == nil) != (c.mark == "") || mark != nil && got[mark[0]:mark[1]] != c.mark {
			t.Errorf("%q in %q: %v of %q, want %q", c.query, c.body, mark, got, c.mark)
		}
	}
}

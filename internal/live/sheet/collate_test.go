package sheet

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestTextSortMatchesBrowserVietnameseOrder(t *testing.T) {
	b, err := os.ReadFile("../../runtimes/testdata/vi_sort.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Sorted []string }
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	vals := make([]Value, 0, len(v.Sorted))
	for _, s := range slices.Backward(v.Sorted) {
		vals = append(vals, Value{Kind: KindStr, Str: s})
	}
	slices.SortStableFunc(vals, func(a, b Value) int { return sortCmp(a, b, false) })
	got := make([]string, len(vals))
	for i, x := range vals {
		got[i] = x.Str
	}
	if !slices.Equal(got, v.Sorted) {
		t.Errorf("Go order:\n%q\nbrowser order:\n%q", got, v.Sorted)
	}
}

func TestVietnameseToneOrder(t *testing.T) {
	for _, base := range []string{"aàảãáạ", "ôồổỗốộ", "ưừửữứự", "đĐ"} {
		rs := []rune(base)
		for i := 1; i < len(rs); i++ {
			if compareVietnamese(string(rs[i-1]), string(rs[i])) >= 0 {
				t.Errorf("%q should sort before %q", rs[i-1], rs[i])
			}
		}
	}
}

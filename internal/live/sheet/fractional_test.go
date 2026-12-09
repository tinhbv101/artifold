package sheet

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// kb is KeyBetween for inputs the test knows are valid.
func kb(t *testing.T, a, b string) string {
	t.Helper()
	k, err := KeyBetween(a, b)
	if err != nil {
		t.Fatalf("KeyBetween(%q, %q): %v", a, b, err)
	}
	return k
}

func TestKeyBetweenOrdered(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	keys := []string{}
	for i := 0; i < 10000; i++ {
		p := r.Intn(len(keys) + 1)
		a, b := "", ""
		if p > 0 {
			a = keys[p-1]
		}
		if p < len(keys) {
			b = keys[p]
		}
		k := kb(t, a, b)
		if !ValidKey(k) || (a != "" && k <= a) || (b != "" && k >= b) {
			t.Fatalf("KeyBetween(%q, %q) = %q", a, b, k)
		}
		keys = slices.Insert(keys, p, k)
	}

	// 50 inserts at one spot, both directions.
	lo := kb(t, "", "")
	hi := kb(t, lo, "")
	a, b := lo, hi
	for i := 0; i < 50; i++ {
		a = kb(t, a, b)
	}
	for i := 0; i < 50; i++ {
		b = kb(t, lo, b)
	}
	if len(a) > 40 || len(b) > 40 {
		t.Errorf("keys grew to %d and %d chars", len(a), len(b))
	}

	// Appends stay short.
	last := ""
	for i := 0; i < 10000; i++ {
		last = kb(t, last, "")
	}
	if len(last) > 4 {
		t.Errorf("10,000 appends gave %q", last)
	}
}

func TestKeyBetweenErrors(t *testing.T) {
	for _, c := range [][2]string{{"a5", "a5"}, {"a6", "a5"}, {"a00", ""}, {"", "b0"}, {"!", ""}, {"a0", "zz"}} {
		if k, err := KeyBetween(c[0], c[1]); err == nil {
			t.Errorf("KeyBetween(%q, %q) = %q, want error", c[0], c[1], k)
		}
	}
	if _, err := NKeysBetween("a5", "a5", 3); err == nil {
		t.Error("NKeysBetween on a tie: no error")
	}
}

// Newest-first inserts at one spot stay under the at cap, and Rekey makes them short again.
func TestRekeyAfterInsertsAtOneSpot(t *testing.T) {
	lo := kb(t, "", "")
	first := kb(t, lo, "")
	order := []string{first}
	for i := 0; i < 5000; i++ {
		k := kb(t, lo, order[0])
		if !ValidKey(k) {
			t.Fatalf("insert %d: key of %d chars is not valid", i, len(k))
		}
		order = slices.Insert(order, 0, k)
	}
	if len(order[0]) <= 200 {
		t.Fatalf("expected long keys, got %d chars", len(order[0]))
	}
	fresh := Rekey(len(order))
	if len(fresh) != len(order) {
		t.Fatalf("Rekey gave %d keys", len(fresh))
	}
	for i, k := range fresh {
		if !ValidKey(k) || len(k) > 4 || (i > 0 && k <= fresh[i-1]) {
			t.Fatalf("Rekey key %d = %q", i, k)
		}
	}
}

func TestNKeysBetween(t *testing.T) {
	for _, c := range [][2]string{{"", ""}, {"a0", ""}, {"", "a0"}, {"a0", "a1"}} {
		ks, err := NKeysBetween(c[0], c[1], 50)
		if err != nil || len(ks) != 50 {
			t.Fatalf("%v: %d keys, %v", c, len(ks), err)
		}
		prev := c[0]
		for _, k := range ks {
			if !ValidKey(k) || (prev != "" && k <= prev) || (c[1] != "" && k >= c[1]) || len(k) > 12 {
				t.Fatalf("%v: bad key %q after %q", c, k, prev)
			}
			prev = k
		}
	}
	if ks, err := NKeysBetween("", "", 0); ks != nil || err != nil {
		t.Error("n=0 not nil")
	}
}

func TestValidKey(t *testing.T) {
	for k, want := range map[string]bool{"a0": true, "a0V": true, "Zz": true, "b00": true, "": false, "a": false,
		"a00": false, "b0": false, "a0!": false, "A00000000000000000000000000": false,
		"a0" + strings.Repeat("V", 1022): true, "a0" + strings.Repeat("V", 1023): false} {
		if ValidKey(k) != want {
			t.Errorf("ValidKey(%q) = %v", k, !want)
		}
	}
}

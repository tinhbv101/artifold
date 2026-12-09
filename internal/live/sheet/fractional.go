// Package sheet is the spreadsheet live kind: record shapes, page rules, fractional row/column keys and A1 addressing.
package sheet

import (
	"errors"
	"strings"
)

// Keys follow rocicorp/fractional-indexing: a variable-length integer part (its head letter gives its length)
// plus a fraction with no trailing zero. Digits are in ASCII order, so plain string compare orders keys,
// and appends stay short (10,000 appends fit in 3 chars).
const (
	digits   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	minInt   = "A00000000000000000000000000" // smallest integer part; never a key on its own
	maxAtLen = 1024                          // ~6,000 inserts at one spot; compaction re-keys a tab past rekeyLen
	rekeyLen = 200
)

// ErrKey refuses a malformed key or a >= b; for tied keys, re-key one of the tied rows in the same batch.
var ErrKey = errors.New("vị trí không hợp lệ")

// KeyBetween returns a key strictly between a and b; "" is an open end.
func KeyBetween(a, b string) (string, error) {
	if err := checkBounds(a, b); err != nil {
		return "", err
	}
	return keyBetween(a, b), nil
}

// NKeysBetween returns n ordered keys strictly between a and b, spread by bisection so none grows long.
func NKeysBetween(a, b string, n int) ([]string, error) {
	if err := checkBounds(a, b); err != nil {
		return nil, err
	}
	return nKeysBetween(a, b, n), nil
}

// Rekey returns n fresh, short, ordered keys, for re-keying a tab whose keys grew past rekeyLen.
func Rekey(n int) []string { return nKeysBetween("", "", n) }

// NeedsRekey reports whether a key has grown long enough that its tab should be re-keyed.
func NeedsRekey(k string) bool { return len(k) > rekeyLen }

func checkBounds(a, b string) error {
	if (a != "" && !ValidKey(a)) || (b != "" && !ValidKey(b)) || (a != "" && b != "" && a >= b) {
		return ErrKey
	}
	return nil
}

func keyBetween(a, b string) string {
	if a == "" {
		if b == "" {
			return "a0"
		}
		ib := intPart(b)
		if ib == minInt {
			return ib + midpoint("", b[len(ib):])
		}
		if ib < b {
			return ib
		}
		d, _ := decInt(ib) // only minInt cannot decrement, handled above
		return d
	}
	ia := intPart(a)
	fa := a[len(ia):]
	if b == "" {
		if i, ok := incInt(ia); ok {
			return i
		}
		return ia + midpoint(fa, "")
	}
	ib := intPart(b)
	if ia == ib {
		return ia + midpoint(fa, b[len(ib):])
	}
	if i, ok := incInt(ia); ok && i < b {
		return i
	}
	return ia + midpoint(fa, "")
}

func nKeysBetween(a, b string, n int) []string {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []string{keyBetween(a, b)}
	}
	if b == "" {
		out := make([]string, n)
		for i, k := 0, a; i < n; i++ {
			k = keyBetween(k, "")
			out[i] = k
		}
		return out
	}
	if a == "" {
		out := make([]string, n)
		for i, k := n-1, b; i >= 0; i-- {
			k = keyBetween("", k)
			out[i] = k
		}
		return out
	}
	mid := n / 2
	c := keyBetween(a, b)
	return append(append(nKeysBetween(a, c, mid), c), nKeysBetween(c, b, n-mid-1)...)
}

// ValidKey reports whether k is a well-formed key of at most maxAtLen chars.
func ValidKey(k string) bool {
	if k == "" || len(k) > maxAtLen || strings.Trim(k, digits) != "" {
		return false
	}
	n := intLen(k[0])
	if n == 0 || n > len(k) || k[:n] == minInt {
		return false
	}
	return !strings.HasSuffix(k[n:], "0")
}

// intLen is the integer part's length from its head: a..z give 2..27, Z..A give 2..27.
func intLen(h byte) int {
	switch {
	case h >= 'a' && h <= 'z':
		return int(h-'a') + 2
	case h >= 'A' && h <= 'Z':
		return int('Z'-h) + 2
	}
	return 0
}

func intPart(k string) string { return k[:intLen(k[0])] }

// midpoint returns a fraction strictly between a and b ("" for b is 1); neither ends in "0".
func midpoint(a, b string) string {
	if b != "" {
		n := 0
		for n < len(b) && digitAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			return b[:n] + midpoint(a[min(n, len(a)):], b[n:])
		}
	}
	da := 0
	if a != "" {
		da = strings.IndexByte(digits, a[0])
	}
	db := len(digits)
	if b != "" {
		db = strings.IndexByte(digits, b[0])
	}
	if db-da > 1 {
		return string(digits[(da+db+1)/2])
	}
	if len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if a != "" {
		rest = a[1:]
	}
	return string(digits[da]) + midpoint(rest, "")
}

func digitAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return '0'
}

func incInt(x string) (string, bool) {
	head, ds := x[0], []byte(x[1:])
	for i := len(ds) - 1; i >= 0; i-- {
		if d := strings.IndexByte(digits, ds[i]) + 1; d < len(digits) {
			ds[i] = digits[d]
			return string(head) + string(ds), true
		}
		ds[i] = '0'
	}
	switch head {
	case 'Z':
		return "a0", true
	case 'z':
		return "", false
	}
	head++
	if head > 'a' {
		ds = append(ds, '0')
	} else {
		ds = ds[:len(ds)-1]
	}
	return string(head) + string(ds), true
}

func decInt(x string) (string, bool) {
	head, ds := x[0], []byte(x[1:])
	last := digits[len(digits)-1]
	for i := len(ds) - 1; i >= 0; i-- {
		if d := strings.IndexByte(digits, ds[i]) - 1; d >= 0 {
			ds[i] = digits[d]
			return string(head) + string(ds), true
		}
		ds[i] = last
	}
	switch head {
	case 'a':
		return "Z" + string(last), true
	case 'A':
		return "", false
	}
	head--
	if head < 'Z' {
		ds = append(ds, last)
	} else {
		ds = ds[:len(ds)-1]
	}
	return string(head) + string(ds), true
}

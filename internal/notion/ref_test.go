package notion

import "testing"

func TestParseRef(t *testing.T) {
	const want = "0123456789abcdef0123456789abcdef"
	for _, s := range []string{
		"0123456789abcdef0123456789abcdef",
		"0123456789ABCDEF0123456789ABCDEF",
		"01234567-89ab-cdef-0123-456789abcdef",
		"https://www.notion.so/x-0123456789abcdef0123456789abcdef?v=ffffffffffffffffffffffffffffffff",
		"https://notion.so/ws/Deadbeef-0123456789abcdef0123456789abcdef",
		"https://app.notion.com/p/0123456789abcdef0123456789abcdef",
		"https://team.notion.site/0123456789abcdef0123456789abcdef/",
		"https://www.notion.so/01234567-89ab-cdef-0123-456789abcdef",
	} {
		got, err := ParseRef(s)
		if err != nil || got != want {
			t.Errorf("ParseRef(%q) = %q, %v", s, got, err)
		}
	}
	for _, s := range []string{
		"javascript:alert(0123456789abcdef0123456789abcdef)",
		"0123456789abcdef0123456789abcde",
		"0123456789abcdef0123456789abcdeg",
		"http://www.notion.so/0123456789abcdef0123456789abcdef",
		"https://evil.test/0123456789abcdef0123456789abcdef",
		"https://notion.so.evil.test/0123456789abcdef0123456789abcdef",
		"https://www.notion.so/x?v=0123456789abcdef0123456789abcdef",
		"",
	} {
		if got, err := ParseRef(s); err == nil {
			t.Errorf("ParseRef(%q) = %q, want error", s, got)
		}
	}
}

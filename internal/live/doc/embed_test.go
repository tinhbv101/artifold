package doc

import "testing"

func TestEmbedMarkdown(t *testing.T) {
	got := ToMarkdown([]Block{{Type: "embed", Page: "0a1b2c3d-0000-4000-8000-00000000000a", Chart: "c1"}})
	if want := "[Trang nhúng](/a/0a1b2c3d-0000-4000-8000-00000000000a)\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

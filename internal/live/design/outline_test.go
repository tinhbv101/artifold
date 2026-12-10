package design

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOutline(t *testing.T) {
	doc := `<!doctype html><html><head><style>h1{color:red}</style><title>Bỏ qua</title></head><body>
<script>document.write("<h1>không</h1>")</script>
<!-- <h2>chú thích</h2> -->
<H1 class="x">Chào   mừng
  bạn</H1>
<nav><a href="#a">Trang <b>chủ</b></a><abbr>không</abbr></nav>
<h2>Giá &amp; gói</h2><p>đoạn văn</p>
<button type="button">  Đăng ký  </button><h3></h3>
<h4>không</h4><header>không</header>
<h3>` + strings.Repeat("ồ", 100) + `</h3>
</body></html>`
	got := Outline(doc)
	want := []string{"h1: Chào mừng bạn", "a: Trang chủ", "h2: Giá & gói", "button: Đăng ký"}
	if len(got) != 5 || !slices.Equal(got[:4], want) {
		t.Fatalf("outline = %q", got)
	}
	if n := utf8.RuneCountInString(got[4]); n != 80 || !strings.HasPrefix(got[4], "h3: ồ") || !strings.HasSuffix(got[4], "…") {
		t.Fatalf("long line = %q (%d runes)", got[4], n)
	}

	var many strings.Builder
	for i := range 30 {
		fmt.Fprintf(&many, "<button>B%d</button>", i)
	}
	if got := Outline(many.String()); len(got) != 20 || got[19] != "button: B19" {
		t.Fatalf("cap = %q", got)
	}
	if got := Outline(""); len(got) != 0 {
		t.Fatalf("empty = %q", got)
	}
}

package search

import (
	"strings"
	"testing"
	"time"
)

func TestHTMLText(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "hello   world", "hello world"},
		{"tags", "<html><body><h1>Title</h1><p>Body <b>bold</b> text</p></body></html>", "Title Body bold text"},
		{"script style", "<p>a</p><script>var s = '</div>'; if (a < b) {}</script><style>p{color:red}</style><p>b</p>", "a b"},
		{"script case", "x<SCRIPT type=x>alert(1)</ScRiPt >y", "x y"},
		{"comment", "a<!-- hidden <p>no</p> -->b", "a b"},
		{"entities", "Tom &amp; Jerry &lt;3 &nbsp;caf&eacute; &#273;", "Tom & Jerry <3 café đ"},
		{"nested", "<div><div><span>deep</span></div></div>", "deep"},
		{"unclosed tag", "before <div class=\"x", "before"},
		{"unclosed script", "a<script>never closed", "a"},
		{"unclosed comment", "a<!-- never closed", "a"},
		{"lt in text", "1 < 2 and 3 > 2", "1 < 2 and 3 > 2"},
		{"attr with gt", `<a title="x>y">link</a>`, "link"},
		{"control chars", "a\x02b\x03c", "a b c"},
		{"vietnamese", "<p>khám buồng</p>", "khám buồng"},
		{"quote in unquoted attr", "<img alt=O'Reilly>hello world<p>more", "hello world more"},
		{"empty comment", "<!-->visible", "visible"},
		{"empty comment dash", "<!--->visible", "visible"},
		{"title not body", "<title>Head</title><p>body</p>", "body"},
		{"script needs terminator", "<script>a</scriptx>b</script>c", "c"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HTMLText(strings.NewReader(c.in), 1000); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestHTMLTextMax(t *testing.T) {
	got := HTMLText(strings.NewReader("<p>"+strings.Repeat("ồ ", 100)+"</p>"), 10)
	if got != "ồ ồ" {
		t.Errorf("got %q (len %d)", got, len(got))
	}
}

// Raw text shrinks when decoded, so a long raw run must not be cut by the output space left.
func TestHTMLTextRunShrinks(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{strings.Repeat("\n", 300) + "hello <b>world</b>", 100, "hello world"},
		{strings.Repeat("&nbsp;", 50) + "hello <b>world</b>", 100, "hello world"},
		{strings.Repeat(" ", 20) + strings.Repeat("ồ", 30) + "<b>", 25, strings.Repeat("ồ", 8)},
		{"ab &amp;&amp;&amp;&amp; cd", 6, "ab &&&"},
	}
	for _, c := range cases {
		got := HTMLText(strings.NewReader(c.in), c.max)
		if got != c.want || strings.ContainsRune(got, '\uFFFD') {
			t.Errorf("max %d: got %q, want %q", c.max, got, c.want)
		}
	}
}

func TestHTMLTextHuge(t *testing.T) {
	inputs := map[string]string{
		"text":     strings.Repeat("word ", 2<<20),
		"no close": "<div " + strings.Repeat("a=b ", 2<<20),
		"script":   "<script>" + strings.Repeat("x = '</' + y; ", 800000),
		"tags":     strings.Repeat("<p>", 3<<20),
		"lt":       strings.Repeat("<", 10<<20),
	}
	for name, in := range inputs {
		start := time.Now()
		got := HTMLText(strings.NewReader(in), 200<<10)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: took %v", name, d)
		}
		if len(got) > 200<<10 {
			t.Errorf("%s: len %d", name, len(got))
		}
	}
}

func TestHTMLTextHardCapKeepsRunes(t *testing.T) {
	in := strings.Repeat("中", 30000) // 90000 bytes, no whitespace; 65536 is not a multiple of 3
	got := HTMLText(strings.NewReader(in), 1<<20)
	if strings.ContainsRune(got, '�') || got != in {
		t.Fatalf("len %d, has U+FFFD: %v", len(got), strings.ContainsRune(got, '�'))
	}
}

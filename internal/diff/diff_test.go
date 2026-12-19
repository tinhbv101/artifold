package diff

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func render(hs []Hunk) string {
	var b strings.Builder
	for _, h := range hs {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines)
		for _, l := range h.Lines {
			mark := map[string]string{Same: " ", Del: "-", Add: "+"}[l.Op]
			fmt.Fprintf(&b, "%s%s\n", mark, l.Text)
		}
	}
	return b.String()
}

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	return b.String()
}

func TestLinesGolden(t *testing.T) {
	for _, tc := range []struct {
		name, a, b, want string
	}{
		{"equal", "a\nb\n", "a\nb\n", ""},
		{"empty to text", "", "x\ny", "@@ -0,0 +1,2 @@\n+x\n+y\n"},
		{"text to empty", "x\ny\n", "", "@@ -1,2 +0,0 @@\n-x\n-y\n"},
		{"replace middle", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\n3\n4\nfive\n6\n7\n8\n9\n",
			"@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+five\n 6\n 7\n 8\n"},
		{"vietnamese", "Xin chào\nTiếng Việt có dấu\nHết", "Xin chào\nTiếng Việt không dấu\nHết",
			"@@ -1,3 +1,3 @@\n Xin chào\n-Tiếng Việt có dấu\n+Tiếng Việt không dấu\n Hết\n"},
		{"crlf vs lf content change", "a\r\nb\r\n", "a\nc\n", "@@ -1,2 +1,2 @@\n a\n-b\n+c\n"},
		{"two hunks", "a\n" + numbered(14) + "b\n", "A\n" + numbered(14) + "B\n",
			"@@ -1,4 +1,4 @@\n-a\n+A\n 1\n 2\n 3\n@@ -13,4 +13,4 @@\n 12\n 13\n 14\n-b\n+B\n"},
		{"near hunks merge", "a\n" + numbered(6) + "b\n", "A\n" + numbered(6) + "B\n",
			"@@ -1,8 +1,8 @@\n-a\n+A\n 1\n 2\n 3\n 4\n 5\n 6\n-b\n+B\n"},
		{"insert", "a\nc\n", "a\nb\nc\n", "@@ -1,2 +1,3 @@\n a\n+b\n c\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hs, err := Lines(tc.a, tc.b)
			if err != nil {
				t.Fatal(err)
			}
			if got := render(hs); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestLinesNumbers(t *testing.T) {
	hs, err := Lines("a\nb\nc", "a\nx\nc")
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{{Same, 1, 1, "a"}, {Del, 2, 0, "b"}, {Add, 0, 2, "x"}, {Same, 3, 3, "c"}}
	if len(hs) != 1 || !reflect.DeepEqual(hs[0].Lines, want) {
		t.Fatalf("got %+v", hs)
	}
}

func TestLinesCaps(t *testing.T) {
	many := strings.Repeat("x\n", MaxLines+1)
	if _, err := Lines(many, "x"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("lines cap: %v", err)
	}
	big := strings.Repeat("y", MaxBytes+1)
	if _, err := Lines("a", big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("bytes cap: %v", err)
	}
	if _, err := Lines(strings.Repeat("x\n", MaxLines), strings.Repeat("x\n", MaxLines-1)+"y\n"); err != nil {
		t.Errorf("at cap: %v", err)
	}
}

func TestLinesManyEditsStaysCorrect(t *testing.T) {
	var a, b strings.Builder
	for i := range 6000 {
		fmt.Fprintf(&a, "a%d\n", i)
		fmt.Fprintf(&b, "b%d\n", i)
	}
	hs, err := Lines(a.String(), b.String())
	if err != nil {
		t.Fatal(err)
	}
	var del, add int
	for _, h := range hs {
		for _, l := range h.Lines {
			switch l.Op {
			case Del:
				del++
			case Add:
				add++
			}
		}
	}
	if del != 6000 || add != 6000 {
		t.Errorf("del %d add %d", del, add)
	}
}

func TestApplyRoundTrip(t *testing.T) {
	cases := [][2]string{
		{"a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk", "a\nB\nc\nd\nx\ne\nf\ng\ni\nj\nk\nl"},
		{"một\nhai\nba", "ba\nhai\nmột"},
	}
	for _, c := range cases {
		ops := script(splitLines(c[0]), splitLines(c[1]))
		var old, nu []string
		for _, l := range ops {
			if l.Op != Add {
				old = append(old, l.Text)
			}
			if l.Op != Del {
				nu = append(nu, l.Text)
			}
		}
		if strings.Join(old, "\n") != c[0] || strings.Join(nu, "\n") != c[1] {
			t.Errorf("round trip failed for %q", c)
		}
	}
}

func TestInline(t *testing.T) {
	got := Inline("Tiếng Việt có dấu.", "Tiếng Việt không dấu!")
	want := []Span{{Same, "Tiếng Việt "}, {Del, "có"}, {Add, "không"}, {Same, " dấu"}, {Del, "."}, {Add, "!"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if got := Inline("", "mới"); !reflect.DeepEqual(got, []Span{{Add, "mới"}}) {
		t.Errorf("add only: %+v", got)
	}
	if got := Inline("giống", "giống"); !reflect.DeepEqual(got, []Span{{Same, "giống"}}) {
		t.Errorf("same: %+v", got)
	}
}

func TestFiles(t *testing.T) {
	before := map[string][]byte{
		"index.html": []byte("<h1>Chào</h1>\n"),
		"old.css":    []byte("a{}"),
		"img.png":    {0x89, 'P', 'N', 'G', 0},
		"same.js":    []byte("x"),
		"crlf.txt":   []byte("a\r\nb\r\n"),
		"big.txt":    []byte(strings.Repeat("z\n", MaxLines+1)),
	}
	after := map[string][]byte{
		"index.html": []byte("<h1>Xin chào</h1>\n"),
		"new.js":     []byte("let a = 1\n"),
		"img.png":    {0x89, 'P', 'N', 'G', 1, 0},
		"same.js":    []byte("x"),
		"crlf.txt":   []byte("a\nb\n"),
		"big.txt":    []byte("z\n"),
	}
	got := Files(before, after)
	var paths []string
	byPath := map[string]FileChange{}
	for _, f := range got {
		paths = append(paths, f.Path+":"+f.Status)
		byPath[f.Path] = f
	}
	if strings.Join(paths, " ") != "big.txt:changed crlf.txt:changed img.png:changed index.html:changed new.js:added old.css:removed" {
		t.Fatalf("paths %v", paths)
	}
	if !byPath["img.png"].Binary || byPath["img.png"].OldSize != 5 || byPath["img.png"].NewSize != 6 || byPath["img.png"].Hunks != nil {
		t.Errorf("binary %+v", byPath["img.png"])
	}
	if !byPath["crlf.txt"].EOLOnly || byPath["crlf.txt"].Hunks != nil {
		t.Errorf("crlf %+v", byPath["crlf.txt"])
	}
	if !byPath["big.txt"].TooLarge || byPath["big.txt"].Hunks != nil {
		t.Errorf("big %+v", byPath["big.txt"])
	}
	if render(byPath["new.js"].Hunks) != "@@ -0,0 +1,1 @@\n+let a = 1\n" {
		t.Errorf("added %q", render(byPath["new.js"].Hunks))
	}
	if render(byPath["old.css"].Hunks) != "@@ -1,1 +0,0 @@\n-a{}\n" {
		t.Errorf("removed %q", render(byPath["old.css"].Hunks))
	}
}

func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

func TestScriptRandomMinimal(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pick := func() []string {
		out := make([]string, r.IntN(12))
		for i := range out {
			out[i] = string(rune('a' + r.IntN(3)))
		}
		return out
	}
	for range 2000 {
		a, b := pick(), pick()
		ops := script(a, b)
		var old, nu []string
		same := 0
		for _, l := range ops {
			if l.Op != Add {
				old = append(old, l.Text)
			}
			if l.Op != Del {
				nu = append(nu, l.Text)
			}
			if l.Op == Same {
				same++
			}
		}
		if !slices.Equal(old, a) || !slices.Equal(nu, b) || same != lcs(a, b) {
			t.Fatalf("a=%v b=%v ops=%+v", a, b, ops)
		}
	}
}

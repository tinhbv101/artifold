package search

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
)

func newIndex(t *testing.T) *Index {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d)
}

func put(t *testing.T, ix *Index, id, title, body string) {
	t.Helper()
	if err := ix.Put(context.Background(), id, title, body); err != nil {
		t.Fatal(err)
	}
}

func ids(t *testing.T, ix *Index, q string) []string {
	t.Helper()
	hits, err := ix.Search(context.Background(), q, 50)
	if err != nil {
		t.Fatalf("Search(%q): %v", q, err)
	}
	var out []string
	for _, h := range hits {
		out = append(out, h.PageID)
	}
	return out
}

func TestMatchQuery(t *testing.T) {
	cases := map[string]string{
		"":               "",
		"   ":            "",
		"kham buong":     `"kham"* AND "buong"*`,
		"a OR b":         `"a"* AND "OR"* AND "b"*`,
		`"`:              "",
		`say "hi"`:       `"say"* AND """hi"""*`,
		"*":              "",
		"NEAR(":          `"NEAR("*`,
		"title:x":        `"title:x"*`,
		"-x":             `"-x"*`,
		"^x":             `"^x"*`,
		"a AND NOT b":    `"a"* AND "AND"* AND "NOT"* AND "b"*`,
		"( ) : - ^ * \"": "",
		"a\x00b":         `"a"* AND "b"*`,
		"\x00a\x1fb\x7f": `"a"* AND "b"*`,
	}
	for in, want := range cases {
		if got := MatchQuery(in); got != want {
			t.Errorf("MatchQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every hostile input must run without an FTS syntax error.
func TestSearchHostileInput(t *testing.T) {
	ix := newIndex(t)
	if got := ids(t, ix, "anything"); len(got) != 0 {
		t.Errorf("empty index: %v", got)
	}
	put(t, ix, "p1", "Notes", "a or b title x near the end")
	for _, q := range []string{"a OR b", `"`, "*", "NEAR(", "NEAR(a b)", "title:x", "-x", "^x", "a AND NOT b",
		"( ) : - ^ * \"", "{title}: x", "x\x02y", "  ", "", "a\x00b", "\x00a"} {
		ids(t, ix, q)
	}
	if got := ids(t, ix, "a OR b"); len(got) != 1 {
		t.Errorf("a OR b: %v", got)
	}
	// OR is a literal term, so a page without "or" must not match.
	put(t, ix, "p2", "Other", "a b")
	if got := ids(t, ix, "a OR b"); len(got) != 1 || got[0] != "p1" {
		t.Errorf("a OR b: %v", got)
	}
}

func TestSearchVietnamese(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "Hồi sức", "Quy trình khám buồng mỗi sáng")
	put(t, ix, "p2", "Khác", "không liên quan")
	if got := ids(t, ix, "kham buong"); len(got) != 1 || got[0] != "p1" {
		t.Errorf("got %v", got)
	}
	if got := ids(t, ix, "KHÁM"); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

func TestSearchPrefix(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "Docs", "the thumbnail worker")
	if got := ids(t, ix, "thumb"); len(got) != 1 {
		t.Errorf("got %v", got)
	}
	if got := ids(t, ix, "humb"); len(got) != 0 {
		t.Errorf("infix matched: %v", got)
	}
}

func TestTitleMatchFlag(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "body", "Unrelated", "all about rockets and rockets")
	put(t, ix, "title", "Rockets", "nothing here")
	hits, err := ix.Search(context.Background(), "rocket", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].PageID != "title" || !hits[0].TitleMatch || hits[1].TitleMatch {
		t.Fatalf("hits = %+v", hits)
	}
	if hits[0].Snippet != "" {
		t.Errorf("title-only hit has snippet %q", hits[0].Snippet)
	}
}

func TestSnippetMarked(t *testing.T) {
	ix := newIndex(t)
	long := strings.Repeat("filler words go here ", 40) + "the khám buồng step " + strings.Repeat("more filler text ", 40)
	put(t, ix, "p1", "T", long)
	hits, err := ix.Search(context.Background(), "kham", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	s := hits[0].Snippet
	if !strings.Contains(s, "\x02khám\x03") {
		t.Errorf("snippet %q lacks marked match", s)
	}
	if n := len([]rune(s)); n > 170 {
		t.Errorf("snippet too long: %d runes", n)
	}
}

func TestSnippetLongToken(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "T", strings.Repeat("x", 500)+" target "+strings.Repeat("y", 500))
	hits, err := ix.Search(context.Background(), "target", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	s := hits[0].Snippet
	if n := len([]rune(s)); n > 170 || !strings.Contains(s, "\x02target\x03") {
		t.Errorf("snippet %q (%d runes)", s, n)
	}
}

func TestPutStripsMarkers(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "T\x02", "fake\x02marker\x03 here")
	hits, err := ix.Search(context.Background(), "here", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", hits, err)
	}
	if strings.Count(hits[0].Snippet, "\x02") != 1 {
		t.Errorf("snippet %q", hits[0].Snippet)
	}
	var title string
	if err := ix.db.QueryRow(`SELECT title FROM page_search`).Scan(&title); err != nil || strings.ContainsRune(title, '\x02') {
		t.Errorf("title = %q, err = %v", title, err)
	}
}

func TestPutReplaces(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "Old", "alpha")
	put(t, ix, "p1", "New", "beta")
	if got := ids(t, ix, "alpha"); len(got) != 0 {
		t.Errorf("old body still found: %v", got)
	}
	if got := ids(t, ix, "beta"); len(got) != 1 {
		t.Errorf("new body: %v", got)
	}
	if err := ix.SetTitle(context.Background(), "p1", "Renamed"); err != nil {
		t.Fatal(err)
	}
	if got := ids(t, ix, "renamed beta"); len(got) != 1 {
		t.Errorf("after SetTitle: %v", got)
	}
	if got := ids(t, ix, "new"); len(got) != 0 {
		t.Errorf("old title still found: %v", got)
	}
}

func TestDelete(t *testing.T) {
	ix := newIndex(t)
	ctx := context.Background()
	put(t, ix, "p1", "T", "gamma")
	if ok, err := ix.Has(ctx, "p1"); err != nil || !ok {
		t.Fatalf("Has = %v, %v", ok, err)
	}
	if err := ix.Delete(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := ix.Has(ctx, "p1"); err != nil || ok {
		t.Errorf("Has after delete = %v, %v", ok, err)
	}
	if got := ids(t, ix, "gamma"); len(got) != 0 {
		t.Errorf("deleted page found: %v", got)
	}
	if err := ix.Delete(ctx, "missing"); err != nil {
		t.Errorf("delete missing: %v", err)
	}
}

func TestPutCapsBody(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "T", strings.Repeat("a ", MaxBody)+"tailword")
	if got := ids(t, ix, "tailword"); len(got) != 0 {
		t.Errorf("body past cap indexed: %v", got)
	}
}

func TestMatchQueryCapsTerms(t *testing.T) {
	got := MatchQuery(strings.Repeat("a ", 100) + "last")
	if n := strings.Count(got, " AND ") + 1; n != maxTerms {
		t.Errorf("terms = %d, want %d", n, maxTerms)
	}
}

func TestSearchManyTermsFast(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "T", "a b c")
	start := time.Now()
	if _, err := ix.Search(context.Background(), strings.Repeat("a ", 100000), 10); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

func TestSearchLimitClamped(t *testing.T) {
	ix := newIndex(t)
	put(t, ix, "p1", "T", "word")
	for _, l := range []int{0, -1} {
		if got, err := ix.Search(context.Background(), "word", l); err != nil || len(got) != 1 {
			t.Errorf("limit %d: %v %v", l, got, err)
		}
	}
}

func TestSearchInRestrictsBeforeLimit(t *testing.T) {
	ix := newIndex(t)
	for i := range 60 {
		put(t, ix, fmt.Sprintf("other%02d", i), "t", "secret words")
	}
	put(t, ix, "mine", "t", "secret words")
	hits, err := ix.SearchIn(context.Background(), "secret", []string{"mine", "missing"}, 50)
	if err != nil || len(hits) != 1 || hits[0].PageID != "mine" {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
	if hits, err := ix.SearchIn(context.Background(), "secret", []string{}, 50); err != nil || len(hits) != 0 {
		t.Fatalf("empty ids: %+v, %v", hits, err)
	}
}

// Whole-word hits rank before prefix-only hits, so short words do not bury the exact match under the limit.
func TestExactWordsBeforePrefix(t *testing.T) {
	ix := newIndex(t)
	long := strings.Repeat("thực thuộc thuật gói góp google ", 50)
	for i := range 5 {
		put(t, ix, fmt.Sprintf("long%d", i), "Tài liệu", long)
	}
	put(t, ix, "sheet", "Bảng tính", "Hạng mục Tiệc trà Thử gõ")
	hits, err := ix.Search(context.Background(), "thu go", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 3 || hits[0].PageID != "sheet" {
		t.Fatalf("got %+v, want sheet first of 3", hits)
	}
	// Prefix matches still fill the rest of the list.
	if got := ids(t, ix, "thu go"); len(got) != 6 {
		t.Fatalf("got %d hits, want 6", len(got))
	}
}

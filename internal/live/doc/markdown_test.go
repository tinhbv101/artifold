package doc

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type mdVector struct {
	Name     string  `json:"name"`
	Blocks   []Block `json:"blocks"`
	Markdown string  `json:"markdown"`
}

func vectors(t *testing.T) []mdVector {
	t.Helper()
	b, err := os.ReadFile("../../runtimes/testdata/doc_markdown.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs []mdVector
	if err := json.Unmarshal(b, &vs); err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestMarkdownVectors(t *testing.T) {
	for _, v := range vectors(t) {
		if got := ToMarkdown(v.Blocks); got != v.Markdown {
			t.Errorf("%s: export\n got %q\nwant %q", v.Name, got, v.Markdown)
		}
		if got := FromMarkdown(v.Markdown); !reflect.DeepEqual(got, v.Blocks) {
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(v.Blocks)
			t.Errorf("%s: import\n got %s\nwant %s", v.Name, g, w)
		}
	}
}

func TestMarkdownImportVariants(t *testing.T) {
	got := FromMarkdown("#### Sâu\r\n* sao\r\n+ cộng\n3) ba\nđoạn một\nnối tiếp\n\n***\n[x](javascript:alert(1))\n```go\nfmt\n")
	want := []Block{
		{Type: "heading", Level: 3, Runs: []Run{{T: "Sâu"}}},
		{Type: "bullet", Runs: []Run{{T: "sao"}}},
		{Type: "bullet", Runs: []Run{{T: "cộng"}}},
		{Type: "number", Runs: []Run{{T: "ba"}}},
		{Type: "paragraph", Runs: []Run{{T: "đoạn một\nnối tiếp"}}},
		{Type: "divider"},
		{Type: "paragraph", Runs: []Run{{T: "x"}}},
		{Type: "code", Runs: []Run{{T: "fmt"}}},
	}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		t.Errorf("got %s", g)
	}
	if b := FromMarkdown("![x](https://example.test/a.png)"); len(b) != 1 || b[0].Type != "paragraph" {
		t.Errorf("remote image = %+v", b)
	}
	if b := FromMarkdown("-\n- "); len(b) != 2 || b[0].Type != "bullet" || b[1].Type != "bullet" || b[0].Runs != nil {
		t.Errorf("empty bullets = %+v", b)
	}
	if b := FromMarkdown(""); len(b) != 0 {
		t.Errorf("empty = %+v", b)
	}
}

func TestMarkdownRoundTripValid(t *testing.T) {
	for _, v := range vectors(t) {
		for i, b := range FromMarkdown(ToMarkdown(v.Blocks)) {
			b.At = "a0"
			m := map[string]json.RawMessage{}
			raw, _ := json.Marshal(b)
			_ = json.Unmarshal(raw, &m)
			if err := Validate("blocks", "b1", m); err != nil {
				t.Errorf("%s block %d: %v", v.Name, i, err)
			}
		}
	}
}

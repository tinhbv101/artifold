package mcpserver

import (
	"testing"

	"teampages/internal/live/doc"
)

func TestDocToneLangAndFold(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"# Phụ lục <!-- fold:closed -->\n\n> [!TIP]\n> Mẹo\n\n`+"```go\\na := 1\\n```"+`"}`)
	es := e.session(t, edKey)
	rd := docRead(t, es, id)
	if len(rd.Blocks) != 3 || rd.Blocks[0].Fold != "closed" || rd.Blocks[1].Tone != "tip" || rd.Blocks[2].Lang != "go" {
		t.Fatalf("read = %+v", rd.Blocks)
	}
	head, tip, code := rd.Blocks[0].ID, rd.Blocks[1].ID, rd.Blocks[2].ID
	docWrite(t, es, id,
		DocOp{Update: &DocUpdate{ID: head, Fold: ptr("")}},
		DocOp{Update: &DocUpdate{ID: tip, Text: ptr("Mới")}},
		DocOp{Update: &DocUpdate{ID: code, Type: ptr("paragraph")}},
		DocOp{Insert: &DocInsert{Type: "code", Lang: "math", Text: "x^2"}},
		DocOp{Insert: &DocInsert{Type: "quote", Tone: "danger", Text: "Dừng"}},
		DocOp{Insert: &DocInsert{Type: "heading", Fold: "open", Text: "Mục", Lang: "go", Tone: "tip"}},
	)
	rd = docRead(t, es, id)
	want := "# Phụ lục\n\n> [!TIP]\n> Mới\n\na := 1\n\n```math\nx^2\n```\n\n> [!CAUTION]\n> Dừng\n\n# Mục <!-- fold:open -->\n"
	if rd.Markdown != want {
		t.Fatalf("markdown\n got %q\nwant %q", rd.Markdown, want)
	}
	for _, b := range rd.Blocks {
		if b.Type == "paragraph" && b.Lang != "" || b.Type == "heading" && (b.Lang != "" || b.Tone != "") {
			t.Errorf("a field of another type stayed: %+v", b)
		}
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: tip, Type: ptr("heading"), Fold: ptr("closed")}})
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: tip, Level: ptr(2)}})
	if b := docRead(t, es, id).Blocks[1]; b.Fold != "closed" || b.Level != 2 || b.Tone != "" {
		t.Errorf("retyped to a folding heading = %+v", b)
	}
	for _, in := range []DocInsert{{Type: "quote", Tone: "red"}, {Type: "code", Lang: "<b>"}, {Type: "heading", Fold: "half"}} {
		if msg := call(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Insert: &in}}}, nil); msg == "" {
			t.Errorf("%+v was written", in)
		}
	}
}

func TestDocUpdateTypeDropsFieldsAnOldTabLeft(t *testing.T) {
	b := doc.Block{ID: "b1", At: "a0", Type: "paragraph", Fold: "closed", Tone: "tip", Lang: "go"}
	for typ, want := range map[string]doc.Block{"heading": {Type: "heading", Level: 1}, "quote": {Type: "quote"}, "code": {Type: "code"}} {
		e := &docEdit{blocks: []doc.Block{b}}
		if err := e.one(DocOp{Update: &DocUpdate{ID: "b1", Type: &typ}}); err != nil {
			t.Fatal(err)
		}
		if got := e.blocks[0]; got.Fold != want.Fold || got.Tone != want.Tone || got.Lang != want.Lang || got.Level != want.Level {
			t.Errorf("%s = %+v", typ, got)
		}
	}
}

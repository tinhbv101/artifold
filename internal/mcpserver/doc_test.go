package mcpserver

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const docShell = `<link rel="stylesheet" href="_rt/doc@1.css"><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script>` +
	`<script src="_rt/doc-edit@1.js" defer></script><script src="_rt/design-comments@1.js" defer></script><script src="_rt/doc@1.js" defer></script><div id="doc"></div>`

const png1 = "data:image/png;base64,iVBORw0KGgo="

func docPage(t *testing.T, e *env, seed string) (edKey, vKey, id string) {
	t.Helper()
	owner, oKey := e.user(t, "a@example.com")
	_, edKey = e.user(t, "editor@example.com")
	_, vKey = e.user(t, "viewer@example.com")
	files := site(docShell)
	if seed != "" {
		files = append(files, FileIn{Path: "doc.json", Content: seed})
	}
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Biên bản", Files: files}, &pub)
	for email, role := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.pages.SetShare(context.Background(), owner, pub.ID, email, role); err != nil {
			t.Fatal(err)
		}
	}
	return edKey, vKey, pub.ID
}

func docRead(t *testing.T, cs *mcp.ClientSession, id string) DocReadOut {
	t.Helper()
	var out DocReadOut
	mustCall(t, cs, "doc_read", DocReadIn{ID: id}, &out)
	return out
}

func docWrite(t *testing.T, cs *mcp.ClientSession, id string, ops ...DocOp) DocWriteOut {
	t.Helper()
	var out DocWriteOut
	mustCall(t, cs, "doc_write", DocWriteIn{ID: id, Ops: ops}, &out)
	return out
}

func TestDocReadWrite(t *testing.T) {
	e := newEnv(t)
	edKey, vKey, id := docPage(t, e, `{"markdown":"# Họp\n\n- một"}`)
	es, vs := e.session(t, edKey), e.session(t, vKey)

	rd := docRead(t, vs, id)
	if rd.Title != "Biên bản" || len(rd.Blocks) != 2 || rd.Blocks[0].Type != "heading" || rd.Blocks[0].Text != "Họp" || rd.Markdown != "# Họp\n\n- một\n" {
		t.Fatalf("first read = %+v", rd)
	}
	first := rd.Blocks[0].ID

	out := docWrite(t, es, id,
		DocOp{Insert: &DocInsert{After: first, Type: "paragraph", Text: "Xin **chào**"}},
		DocOp{Insert: &DocInsert{Type: "table", Rows: [][]string{{"A", "B"}, {"1", "2"}}}},
		DocOp{Insert: &DocInsert{First: true, Type: "image", Src: png1, Alt: "Ảnh"}},
		DocOp{Update: &DocUpdate{ID: first, Type: ptr("check"), Text: ptr("Làm *ngay*"), Checked: ptr(true)}},
	)
	if len(out.IDs) != 3 {
		t.Fatalf("ids = %v", out.IDs)
	}
	rd = docRead(t, es, id)
	want := "![Ảnh](image:" + out.IDs[2] + ")\n\n- [x] Làm *ngay*\n\nXin **chào**\n\n- một\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n"
	if rd.Markdown != want {
		t.Fatalf("markdown\n got %q\nwant %q", rd.Markdown, want)
	}
	if rd.Blocks[0].ImageBytes != len(png1) || rd.Blocks[0].Alt != "Ảnh" {
		t.Errorf("image block = %+v", rd.Blocks[0])
	}

	docWrite(t, es, id, DocOp{Move: &DocMove{ID: out.IDs[2], After: out.IDs[1]}}, DocOp{Delete: out.IDs[0]})
	rd = docRead(t, es, id)
	if got := rd.Blocks[len(rd.Blocks)-1].Type; got != "image" || len(rd.Blocks) != 4 {
		t.Fatalf("after move/delete = %+v", rd.Blocks)
	}

	md := rd.Markdown
	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Text: md, Mode: "replace"}})
	imgRef := regexp.MustCompile(`image:[^)]+`)
	if again := docRead(t, es, id); imgRef.ReplaceAllString(again.Markdown, "image:x") != imgRef.ReplaceAllString(md, "image:x") || again.Blocks[3].ImageBytes != len(png1) {
		t.Errorf("replace round trip\n got %q\nwant %q", again.Markdown, md)
	}
	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Text: "## Kết luận\n\n1. Xong", Mode: "append"}})
	if rd = docRead(t, es, id); !strings.HasSuffix(rd.Markdown, "## Kết luận\n\n1. Xong\n") {
		t.Errorf("append = %q", rd.Markdown)
	}

	c := docWrite(t, es, id, DocOp{Comment: &DocComment{Block: rd.Blocks[0].ID, Text: "Xem lại"}})
	docWrite(t, es, id, DocOp{Reply: &DocReply{Thread: c.IDs[0], Text: "Đã sửa"}}, DocOp{Resolve: c.IDs[0]})
	rd = docRead(t, es, id)
	if len(rd.Threads) != 1 || !rd.Threads[0].Resolved || rd.Threads[0].By != "editor@example.com" || len(rd.Threads[0].Replies) != 1 {
		t.Errorf("threads = %+v", rd.Threads)
	}

	if msg := call(t, vs, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Delete: first}}}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("viewer write = %q", msg)
	}
	for _, bad := range []DocOp{{}, {Delete: "nope"}, {Insert: &DocInsert{Type: "html"}}, {Markdown: &DocMarkdown{Text: "x", Mode: "merge"}},
		{Insert: &DocInsert{Type: "paragraph", Text: "[x](javascript:alert(1))", After: "nope"}}} {
		if msg := call(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{bad}}, nil); msg == "" {
			t.Errorf("bad op %+v accepted", bad)
		}
	}
	stale := int64(1)
	if msg := call(t, es, "doc_write", DocWriteIn{ID: id, IfSeq: &stale, Ops: []DocOp{{Delete: first}}}, nil); !strings.Contains(msg, "doc_read") {
		t.Errorf("stale if_seq = %q", msg)
	}
	if msg := call(t, es, "sheet_read", SheetReadIn{ID: id}, nil); !strings.Contains(msg, "doc_read") {
		t.Errorf("sheet_read on a doc = %q", msg)
	}
}

package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestDocTasks(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"một"}`)
	owner, _ := e.user(t, "a@example.com")
	e.user(t, "stranger@example.com")
	es := e.session(t, edKey)
	block := func(id2 string) DocBlockOut {
		t.Helper()
		for _, b := range docRead(t, es, id).Blocks {
			if b.ID == id2 {
				return b
			}
		}
		t.Fatalf("no block %s", id2)
		return DocBlockOut{}
	}
	made := docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "check", Text: "Gọi", Assignee: "viewer@example.com", Due: "2026-12-31"}}).IDs[0]
	if b := block(made); b.Assignee != "viewer@example.com" || b.Due != "2026-12-31" || b.AssigneeLost {
		t.Fatalf("inserted = %+v", b)
	}
	md := docRead(t, es, id).Markdown
	if md != "một\n\n- [ ] Gọi (@viewer, 2026-12-31)\n" {
		t.Fatalf("markdown = %q", md)
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Text: ptr("Gọi lại")}}, DocOp{Update: &DocUpdate{ID: made, Checked: ptr(true)}})
	if b := block(made); b.Assignee != "viewer@example.com" || b.Due != "2026-12-31" || b.Text != "Gọi lại" {
		t.Errorf("an update of the text lost the task: %+v", b)
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Type: ptr("bullet")}}, DocOp{Update: &DocUpdate{ID: made, Type: ptr("check"), Assignee: ptr("editor"), Due: ptr("")}})
	if b := block(made); b.Assignee != "editor@example.com" || b.Due != "" {
		t.Errorf("handed on = %+v", b)
	}
	out := docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: "- [ ] Một (@viewer, 2026-12-30)\n- [x] Hai (@, 2026-12-31)\n- [ ] Ba (@stranger, 2026-12-31)\n- [ ] Bốn (@home, 2026)"}})
	rd := docRead(t, es, id)
	if a, b := rd.Blocks[0], rd.Blocks[1]; a.Assignee != "viewer@example.com" || a.Due != "2026-12-30" || a.Text != "Một" || b.Assignee != "" || b.Due != "2026-12-31" || !b.Checked {
		t.Errorf("from Markdown = %+v", rd.Blocks)
	}
	if a, b := rd.Blocks[2], rd.Blocks[3]; a.Assignee != "" || a.Due != "" || a.Text != "Ba (@stranger, 2026-12-31)" || b.Text != "Bốn (@home, 2026)" {
		t.Errorf("unknown names = %+v", rd.Blocks[2:])
	}
	for name, op := range map[string]DocOp{
		"stranger":         {Insert: &DocInsert{Type: "check", Text: "x", Assignee: "stranger@example.com"}},
		"update, stranger": {Update: &DocUpdate{ID: out.IDs[0], Assignee: ptr("stranger@example.com")}},
		"paragraph":        {Insert: &DocInsert{Type: "paragraph", Text: "x", Assignee: "viewer@example.com"}},
		"no such day":      {Insert: &DocInsert{Type: "check", Text: "x", Due: "2026-02-30"}},
	} {
		if msg := call(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{op}}, nil); msg == "" {
			t.Errorf("%s was accepted", name)
		}
	}

	if err := e.pages.RemoveShare(context.Background(), owner, id, "viewer@example.com"); err != nil {
		t.Fatal(err)
	}
	rd = docRead(t, es, id)
	if b := rd.Blocks[0]; b.Assignee != "" || !b.AssigneeLost || strings.Contains(rd.Markdown, "viewer") {
		t.Errorf("a person who lost the page is named: %+v %q", b, rd.Markdown)
	}
	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: rd.Markdown}})
	if again := docRead(t, es, id); again.Markdown != rd.Markdown || !again.Blocks[0].AssigneeLost {
		t.Errorf("round trip = %q, want %q", again.Markdown, rd.Markdown)
	}
}

func TestDocDraftTasks(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"- [ ] một"}`)
	es := e.session(t, edKey)
	var out DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "start"}, &out)
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "write", Ops: []DocOp{{Update: &DocUpdate{ID: out.Blocks[0].ID, Assignee: ptr("viewer@example.com"), Due: ptr("2026-12-31")}}}}, &out)
	if out.Blocks[0].Assignee != "viewer@example.com" || out.Markdown != "- [ ] một (@viewer, 2026-12-31)\n" {
		t.Fatalf("draft = %+v", out)
	}
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "publish"}, &out)
	if b := docRead(t, es, id).Blocks[0]; b.Assignee != "viewer@example.com" || b.Due != "2026-12-31" {
		t.Errorf("published = %+v", b)
	}
}

package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/live"
)

func TestDocDraftLifecycle(t *testing.T) {
	e := newEnv(t)
	edKey, vKey, id := docPage(t, e, `{"markdown":"# Họp\n\nmột"}`)
	es, vs := e.session(t, edKey), e.session(t, vKey)
	_, oKey := e.user(t, "a@example.com")
	os := e.session(t, oKey)

	var st DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "start"}, &st)
	if len(st.Blocks) != 2 || st.Markdown != "# Họp\n\nmột\n" {
		t.Fatalf("start = %+v", st)
	}
	para := st.Blocks[1].ID
	var wr DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "write", Ops: []DocOp{
		{Update: &DocUpdate{ID: para, Text: ptr("BÍ-MẬT nháp")}},
		{Insert: &DocInsert{Type: "paragraph", Text: "thêm"}},
	}}, &wr)
	if len(wr.IDs) != 1 || !strings.Contains(wr.Markdown, "BÍ-MẬT nháp") {
		t.Fatalf("write = %+v", wr)
	}
	if md := docRead(t, vs, id).Markdown; strings.Contains(md, "BÍ-MẬT") {
		t.Fatalf("viewer doc_read shows the draft: %q", md)
	}
	if md := docRead(t, os, id).Markdown; strings.Contains(md, "BÍ-MẬT") {
		t.Fatalf("owner doc_read shows the draft: %q", md)
	}
	if msg := call(t, os, "doc_draft", DocDraftIn{ID: id, Action: "read"}, nil); !strings.Contains(msg, "chưa có bản nháp") {
		t.Fatalf("owner read of another's draft = %q", msg)
	}
	if msg := call(t, vs, "doc_draft", DocDraftIn{ID: id, Action: "start"}, nil); msg == "" {
		t.Fatal("view role started a draft")
	}

	docWrite(t, os, id, DocOp{Update: &DocUpdate{ID: para, Text: ptr("chung")}})
	var pub DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "publish"}, &pub)
	if len(pub.Conflicts) != 1 || pub.Conflicts[0].ID != para || pub.Conflicts[0].Ours != "BÍ-MẬT nháp" || pub.Conflicts[0].Theirs != "chung" || pub.Seq != 0 {
		t.Fatalf("conflicted publish = %+v", pub)
	}
	var done DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "publish", Picks: map[string]live.DraftPick{para: {Pick: "ours"}}}, &done)
	if done.Seq == 0 || len(done.Conflicts) != 0 {
		t.Fatalf("publish = %+v", done)
	}
	if md := docRead(t, vs, id).Markdown; md != "# Họp\n\nBÍ-MẬT nháp\n\nthêm\n" {
		t.Fatalf("after publish = %q", md)
	}
	if msg := call(t, es, "doc_draft", DocDraftIn{ID: id, Action: "read"}, nil); !strings.Contains(msg, "chưa có bản nháp") {
		t.Fatalf("draft kept after publish: %q", msg)
	}
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "start"}, nil)
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "discard"}, nil)
	if msg := call(t, es, "doc_draft", DocDraftIn{ID: id, Action: "read"}, nil); !strings.Contains(msg, "chưa có bản nháp") {
		t.Fatalf("draft kept after discard: %q", msg)
	}
}

package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/apikey"
)

func TestMCP_Glossary(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	term, meaning, spellings := "KPI", "đo kết quả", []string{"chỉ tiêu"}
	var out GlossaryOut
	mustCall(t, a, "glossary_write", GlossaryWriteIn{Term: &term, Meaning: &meaning, Spellings: &spellings}, &out)
	if len(out.Terms) != 1 || out.Terms[0].Term != term || !out.Terms[0].CanEdit {
		t.Fatalf("added = %+v", out)
	}
	id := out.Terms[0].ID
	out = GlossaryOut{}
	mustCall(t, b, "glossary", GlossaryIn{Query: "chi tieu"}, &out)
	if len(out.Terms) != 1 || out.Terms[0].CanEdit {
		t.Errorf("another member reads %+v", out)
	}
	for name, in := range map[string]GlossaryWriteIn{"change": {ID: id, Meaning: &term}, "delete": {ID: id, Delete: true}} {
		if msg := call(t, b, "glossary_write", in, nil); !strings.Contains(msg, "administrator") {
			t.Errorf("another member may %s: %q", name, msg)
		}
	}
	if msg := call(t, b, "glossary_write", GlossaryWriteIn{Term: &spellings[0], Meaning: &meaning}, nil); !strings.Contains(msg, "KPI") {
		t.Errorf("duplicate = %q", msg)
	}
	for _, in := range []GlossaryWriteIn{{Delete: true}, {}} {
		if msg := call(t, a, "glossary_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "glossary", GlossaryIn{}, &GlossaryOut{})
	if msg := call(t, read, "glossary_write", GlossaryWriteIn{ID: id, Delete: true}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key writes: %q", msg)
	}
	mustCall(t, a, "glossary_write", GlossaryWriteIn{ID: id, Delete: true}, &out)
	out = GlossaryOut{}
	mustCall(t, a, "glossary", GlossaryIn{}, &out)
	if len(out.Terms) != 0 {
		t.Errorf("after deleting = %+v", out)
	}
}

package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/live/doc"
	"teampages/internal/templates"
)

func TestDecisionsBothWays(t *testing.T) {
	e := newEnv(t)
	edKey, viewKey, id := docPage(t, e, `{"markdown":"một"}`)
	owner, _ := e.user(t, "a@example.com")
	_, stranger := e.user(t, "stranger@example.com")
	es, vs := e.session(t, edKey), e.session(t, viewKey)
	block := func(want string) DocBlockOut {
		t.Helper()
		for _, b := range docRead(t, es, id).Blocks {
			if b.ID == want {
				return b
			}
		}
		t.Fatalf("no block %s", want)
		return DocBlockOut{}
	}
	fields := func(status, by, day, newer string) DecisionFields {
		return DecisionFields{Status: &status, DecidedBy: &by, Day: &day, ReplacedBy: &newer}
	}
	newer := "#block=" + docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "Hai máy"}}).IDs[0]
	made := docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "Dùng SQLite", DecisionFields: fields("replaced", "viewer@example.com", "2026-12-28", newer)}}).IDs[0]
	full := func(name string) {
		t.Helper()
		if b := block(made); b.Tone != "decision" || b.Status != "replaced" || b.DecidedBy != "viewer@example.com" || b.Day != "2026-12-28" || b.ReplacedBy != newer || b.Assignee != "" || b.Due != "" {
			t.Errorf("%s = %+v", name, b)
		}
	}
	full("inserted")
	md := docRead(t, es, id).Markdown
	if md != "một\n\n> [!DECISION]\n> Hai máy\n\n> [!DECISION]\n> (@viewer, 2026-12-28, replaced, replaced by "+newer+")\n> Dùng SQLite\n" {
		t.Fatalf("markdown = %q", md)
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Text: ptr("Dùng SQLite nhé")}}, DocOp{Move: &DocMove{ID: made, First: true}})
	full("an old client's new text and move")

	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: md}})
	if again := docRead(t, es, id); again.Markdown != md {
		t.Errorf("round trip = %q", again.Markdown)
	} else {
		made = again.Blocks[2].ID
	}
	full("after Markdown")

	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Tone: ptr("note")}}, DocOp{Update: &DocUpdate{ID: made, Tone: ptr("decision")}})
	if b := block(made); b.Status != "decided" || b.DecidedBy != "" || b.Day != "" || b.ReplacedBy != "" {
		t.Errorf("another tone kept %+v", b)
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, DecisionFields: fields("proposed", "viewer", "2026-12-29", "")}}, DocOp{Update: &DocUpdate{ID: made, DecisionFields: DecisionFields{DecidedBy: ptr("")}}})
	if b := block(made); b.Status != "proposed" || b.DecidedBy != "" || b.Day != "2026-12-29" {
		t.Errorf("cleared = %+v", b)
	}
	check := docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "check", Text: "Gọi", Assignee: "viewer@example.com", Due: "2026-12-31"}}).IDs[0]
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: check, Type: ptr("quote"), Tone: ptr("decision")}})
	if b := block(check); b.DecidedBy != "" || b.Day != "" {
		t.Errorf("a task became a decision of its assignee: %+v", b)
	}
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Type: ptr("table"), Rows: [][]string{{"a"}}}})

	for name, op := range map[string]DocOp{
		"stranger":     {Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "x", DecisionFields: DecisionFields{DecidedBy: ptr("stranger@example.com")}}},
		"no such day":  {Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "x", DecisionFields: DecisionFields{Day: ptr("2026-02-30")}}},
		"other status": {Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "x", DecisionFields: DecisionFields{Status: ptr("open")}}},
		"web link":     {Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "x", DecisionFields: DecisionFields{ReplacedBy: ptr("https://example.test/")}}},
		"a note":       {Insert: &DocInsert{Type: "quote", Tone: "note", Text: "x", DecisionFields: DecisionFields{Status: ptr("decided")}}},
		"assignee":     {Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "x", Assignee: "viewer@example.com"}},
	} {
		if msg := call(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{op}}, nil); msg == "" {
			t.Errorf("%s was accepted", name)
		}
	}

	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: md}})
	var out doc.DecisionsJSON
	mustCall(t, vs, "decisions", DecisionsIn{Query: "dung sqlite", Status: "replaced"}, &out)
	if len(out.Items) != 1 || out.Items[0].DecidedBy == nil || out.Items[0].DecidedBy.Name == "" || out.Items[0].ReplacedBy == nil || !strings.HasSuffix(out.Items[0].URL, "/a/"+id+"#block="+out.Items[0].BlockID) {
		t.Fatalf("decisions = %+v", out)
	}
	mustCall(t, e.session(t, stranger), "decisions", DecisionsIn{}, &out)
	if len(out.Items) != 0 {
		t.Errorf("a stranger reads %+v", out)
	}
	if msg := call(t, vs, "decisions", DecisionsIn{Status: "open"}, nil); msg == "" || strings.Contains(msg, "internal error") {
		t.Errorf("a wrong status = %q", msg)
	}

	if err := e.pages.RemoveShare(context.Background(), owner, id, "viewer@example.com"); err != nil {
		t.Fatal(err)
	}
	rd := docRead(t, es, id)
	if b := rd.Blocks[2]; b.DecidedBy != "" || !b.DecidedByLost || strings.Contains(rd.Markdown, "viewer") {
		t.Errorf("a person who lost the page is named: %+v %q", b, rd.Markdown)
	}
	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: rd.Markdown}})
	if again := docRead(t, es, id); again.Markdown != rd.Markdown || !again.Blocks[2].DecidedByLost {
		t.Errorf("round trip = %q, want %q", again.Markdown, rd.Markdown)
	}
}

func TestDocDraftDecision(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"> [!DECISION]\n> một"}`)
	es := e.session(t, edKey)
	first := docRead(t, es, id).Blocks[0].ID
	docWrite(t, es, id, DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: "> [!DECISION]\n> (proposed)\n> một"}})
	var out DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "start"}, &out)
	if out.Blocks[0].ID != first || out.Blocks[0].Status != "proposed" {
		t.Fatalf("draft = %+v", out)
	}
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "write", Ops: []DocOp{{Update: &DocUpdate{ID: out.Blocks[0].ID, DecisionFields: DecisionFields{Status: ptr("decided"), DecidedBy: ptr("viewer@example.com")}}}}}, &out)
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "publish"}, &out)
	if b := docRead(t, es, id).Blocks[0]; b.Status != "decided" || b.DecidedBy != "viewer@example.com" {
		t.Errorf("published = %+v", b)
	}
}

type wroteDoc struct {
	IDs              []string `json:"ids"`
	LinksRemoved     int      `json:"links_removed"`
	NamesNotRecorded []string `json:"names_not_recorded"`
}

func TestMarkdownReplaceKeepsLinksBetweenDecisions(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"một"}`)
	es := e.session(t, edKey)
	add := func(text, newer string) string {
		status := "decided"
		if newer != "" {
			status = "replaced"
		}
		return docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "quote", Tone: "decision", Text: text, DecisionFields: DecisionFields{Status: &status, ReplacedBy: &newer}}}).IDs[0]
	}
	first, second, fresh := add("Trùng", ""), add("Trùng", ""), add("Mới", "")
	old := add("Cũ", "#block="+fresh)
	long := add("Cũ hơn", "/a/"+id+"#block="+second)
	docWrite(t, es, id, DocOp{Comment: &DocComment{Block: fresh, Text: "Vì sao?"}})
	replace := func(md string) (out wroteDoc) {
		t.Helper()
		mustCall(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Markdown: &DocMarkdown{Mode: "replace", Text: md}}}}, &out)
		return out
	}
	md := docRead(t, es, id).Markdown
	if strings.Contains(md, "/a/"+id) {
		t.Errorf("a link to its own page is not short: %s", md)
	}
	out := replace(md)
	rd := docRead(t, es, id)
	if rd.Markdown != md || out.LinksRemoved != 0 {
		t.Fatalf("round trip = %q, want %q; %+v", rd.Markdown, md, out)
	}
	for i, want := range []string{first, second, fresh, old, long} {
		if rd.Blocks[i+1].ID != want {
			t.Errorf("block %d is %s, want %s", i+1, rd.Blocks[i+1].ID, want)
		}
	}
	if len(rd.Threads) != 1 || rd.Threads[0].Block != fresh {
		t.Errorf("threads = %+v", rd.Threads)
	}
	var list doc.DecisionsJSON
	mustCall(t, es, "decisions", DecisionsIn{Query: "cũ", PageID: id}, &list)
	if len(list.Items) != 2 || list.Items[0].ReplacedBy == nil || list.Items[1].ReplacedBy == nil {
		t.Errorf("the links are gone: %+v", list)
	}

	out = replace(strings.Replace(md, "> Mới", "> Mới hẳn", 1))
	rd = docRead(t, es, id)
	if b := rd.Blocks[4]; out.LinksRemoved != 1 || b.ID != old || b.ReplacedBy != "" || b.Status != "replaced" {
		t.Errorf("a link to a rewritten decision: %+v %+v", out, b)
	}
	if b := rd.Blocks[5]; b.ReplacedBy != "#block="+second {
		t.Errorf("another link went too: %+v", b)
	}
	mustCall(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Markdown: &DocMarkdown{Mode: "append", Text: "> [!DECISION]\n> (replaced, replaced by #block=" + rd.Blocks[0].ID + ")\n> Thêm"}}}}, &out)
	if out.LinksRemoved != 1 {
		t.Errorf("a link to a paragraph stayed: %+v", out)
	}
}

func TestANameThatCannotBeRecordedIsToldAndNotWritten(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"một"}`)
	es := e.session(t, edKey)
	op := DocOp{Markdown: &DocMarkdown{Mode: "replace", Text: "> [!DECISION]\n> (@nobody@example.com, 2026-12-28, proposed)\n> A"}}
	check := func(out wroteDoc, b DocBlockOut) {
		t.Helper()
		if len(out.NamesNotRecorded) != 1 || out.NamesNotRecorded[0] != "nobody@example.com" || b.Text != "A" || b.Status != "proposed" || b.Day != "2026-12-28" {
			t.Errorf("%+v %+v", out, b)
		}
	}
	var out wroteDoc
	mustCall(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{op}}, &out)
	check(out, docRead(t, es, id).Blocks[0])
	var draft DocDraftOut
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "start"}, &draft)
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "write", Ops: []DocOp{op}}, &out)
	mustCall(t, es, "doc_draft", DocDraftIn{ID: id, Action: "read"}, &draft)
	check(out, draft.Blocks[0])
}

func TestPublishTellsWhatItLeavesOutOfDecisions(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	files := []FileIn{{Path: "index.html", Content: string(templates.Shell(doc.Kind.Name, "Biên bản", nil)[0].Data)},
		{Path: doc.Kind.SeedFile, Content: `{"markdown":"> [!DECISION]\n> (@an, replaced, replaced by #block=b1)\n> Một"}`}}
	var out wroteDoc
	mustCall(t, e.session(t, key), "publish", PublishIn{Title: "Biên bản", Files: files}, &out)
	if out.LinksRemoved != 1 || len(out.NamesNotRecorded) != 1 || out.NamesNotRecorded[0] != "an" {
		t.Errorf("publish = %+v", out)
	}
}

func TestDeciderNamedAsAssigneeByTheToolIsAssigned(t *testing.T) {
	e := newEnv(t)
	edKey, _, id := docPage(t, e, `{"markdown":"một"}`)
	es := e.session(t, edKey)
	person := "viewer@example.com"
	made := docWrite(t, es, id, DocOp{Insert: &DocInsert{Type: "quote", Tone: "decision", Text: "Viết", DecisionFields: DecisionFields{DecidedBy: &person}}}).IDs[0]
	check, plain := "check", ""
	docWrite(t, es, id, DocOp{Update: &DocUpdate{ID: made, Type: &check, Tone: &plain, Assignee: &person}})
	if b := docRead(t, es, id).Blocks[1]; b.Type != "check" || b.Assignee != person {
		t.Errorf("block = %+v", b)
	}
}

func TestALineThatWasADecisionIsNoTaskOfItsDecider(t *testing.T) {
	e := &docEdit{blocks: []doc.Block{{ID: "b1", At: "a1", Type: "paragraph", Who: 7, Status: "decided"}, {ID: "b2", At: "a2", Type: "paragraph", Who: 7}}}
	check := "check"
	for _, id := range []string{"b1", "b2"} {
		if err := e.one(DocOp{Update: &DocUpdate{ID: id, Type: &check}}); err != nil {
			t.Fatal(err)
		}
	}
	if e.blocks[0].Who != 0 || e.blocks[0].Status != "" || e.blocks[1].Who != 7 {
		t.Errorf("blocks = %+v", e.blocks)
	}
}

func TestUpdateOfAnOpenedDocumentTellsNothingOfItsUnusedFile(t *testing.T) {
	e := newEnv(t)
	seed := func(text string) []FileIn {
		return []FileIn{{Path: "index.html", Content: string(templates.Shell(doc.Kind.Name, "Biên bản", nil)[0].Data)},
			{Path: doc.Kind.SeedFile, Content: `{"markdown":"> [!DECISION]\n> (@an, proposed)\n> ` + text + `"}`}}
	}
	_, key := e.user(t, "a@example.com")
	s := e.session(t, key)
	var page PublishOut
	mustCall(t, s, "publish", PublishIn{Title: "Biên bản", Files: seed("Một")}, &page)
	update := func() (out PublishOut) {
		t.Helper()
		mustCall(t, s, "update", UpdateIn{ID: page.ID, BaseVersion: page.Version, Files: seed("Hai")}, &out)
		page.Version = out.Version
		return out
	}
	if out := update(); len(out.NamesNotRecorded) != 1 {
		t.Errorf("before the first opening: %+v", out)
	}
	docWrite(t, s, page.ID, DocOp{Insert: &DocInsert{Type: "paragraph", Text: "Ba"}})
	if out := update(); len(out.NamesNotRecorded) != 0 {
		t.Errorf("after an edit: %+v", out)
	}
}

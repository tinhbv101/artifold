package doc

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
)

const decided = `"type":"quote","tone":"decision","runs":[{"t":"Dùng SQLite"}],"who":7,"due":"2026-12-28","status":"replaced","newer":"` + srcPage + `#b9"`

func blockRec(data string) live.Record {
	return live.Record{Coll: "blocks", ID: "b1", Data: json.RawMessage(data)}
}

func holdsDecision(t *testing.T, name string, b Block) {
	t.Helper()
	if b.Type != "quote" || b.Tone != "decision" || b.Who != 7 || b.Due != "2026-12-28" || b.Status != "replaced" || b.Newer != srcPage+"#b9" {
		t.Errorf("%s: the decision became %+v", name, b)
	}
}

func TestValidateDecisionFields(t *testing.T) {
	for _, c := range []struct {
		name, data string
		ok         bool
	}{
		{"all fields", `{"at":"a0",` + decided + `}`, true},
		{"nothing but the tone", `{"at":"a0","type":"quote","tone":"decision"}`, true},
		{"newer on the same page", `{"at":"a0","type":"quote","tone":"decision","newer":"#b1:2"}`, true},
		{"left by an old tab that made it a plain quote", `{"at":"a0","type":"quote","who":7,"due":"2026-12-28","status":"decided","newer":"#b2"}`, true},
		{"left by an old tab that made it a check line", `{"at":"a0","type":"check","who":7,"status":"decided"}`, true},
		{"another word", `{"at":"a0","type":"quote","tone":"decision","status":"open"}`, false},
		{"empty status", `{"at":"a0","type":"quote","tone":"decision","status":""}`, false},
		{"a link to a web page", `{"at":"a0","type":"quote","tone":"decision","newer":"https://example.test/#b1"}`, false},
		{"a page without a block", `{"at":"a0","type":"quote","tone":"decision","newer":"` + srcPage + `"}`, false},
		{"a bad block id", `{"at":"a0","type":"quote","tone":"decision","newer":"#a b"}`, false},
		{"an e-mail", `{"at":"a0","type":"quote","tone":"decision","who":"an@example.com"}`, false},
		{"on a table", `{"at":"a0","type":"table","rows":[[[]]],"status":"decided"}`, false},
		{"on a divider", `{"at":"a0","type":"divider","newer":"#b1"}`, false},
	} {
		if err := Validate("blocks", "b1", obj(t, c.data)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestPublicViewOfADecisionHidesThePersonAndOtherPages(t *testing.T) {
	out := string(Kind.PublicRecord(blockRec(`{"at":"a0",` + decided + `}`)).Data)
	if strings.Contains(out, "who") || strings.Contains(out, srcPage) || strings.Contains(out, "newer") {
		t.Errorf("a visitor reads %s", out)
	}
	for _, want := range []string{"Dùng SQLite", `"status":"replaced"`, `"due":"2026-12-28"`, `"tone":"decision"`} {
		if !strings.Contains(out, want) {
			t.Errorf("a visitor misses %s in %s", want, out)
		}
	}
	if out := string(Kind.PublicRecord(blockRec(`{"at":"a0","type":"quote","tone":"decision","newer":"#b2"}`)).Data); !strings.Contains(out, `"newer":"#b2"`) {
		t.Errorf("the link inside the page is gone: %s", out)
	}
}

func TestViewerMayNotDecide(t *testing.T) {
	for _, field := range []string{`"who":7`, `"due":"2026-12-28"`, `"status":"decided"`, `"newer":"#b2"`} {
		if _, err := stampTest(t, viewerAn, `{"at":"a0","type":"quote","tone":"decision","runs":[{"t":"x"}]}`, `{"at":"a0","type":"quote","tone":"decision","runs":[{"t":"x"}],`+field+`}`); err == nil {
			t.Errorf("a viewer wrote %s", field)
		}
	}
}

func TestDecisionMarkdownReadsBackExactly(t *testing.T) {
	people := People{{ID: 7, Name: "Nguyễn An", Email: "an@example.com"}}
	run := func(s string) []Run { return []Run{{T: s}} }
	q := func(b Block) Block { b.Type, b.Tone = "quote", "decision"; return b }
	for _, c := range []struct {
		b  Block
		md string
	}{
		{q(Block{Runs: run("Dùng SQLite")}), "> [!DECISION]\n> Dùng SQLite\n"},
		{q(Block{Runs: run("Dùng SQLite"), Who: 7, Due: "2026-12-28", Status: "decided"}), "> [!DECISION]\n> (@an, 2026-12-28, decided)\n> Dùng SQLite\n"},
		{q(Block{Runs: run("Dùng SQLite"), Status: "proposed"}), "> [!DECISION]\n> (proposed)\n> Dùng SQLite\n"},
		{q(Block{Runs: run("A\nB"), Who: 99, Status: "replaced", Newer: "#b9"}), "> [!DECISION]\n> (@~99, replaced, replaced by #block=b9)\n> A\n> B\n"},
		{q(Block{Runs: run("A"), Newer: srcPage + "#b9:1"}), "> [!DECISION]\n> (replaced by /a/" + srcPage + "#block=b9:1)\n> A\n"},
		{q(Block{Due: "2026-12-28"}), "> [!DECISION]\n> (2026-12-28)\n"},
		{q(Block{}), "> [!DECISION]\n"},
		{q(Block{Runs: run("(decided)\nB")}), "> [!DECISION]\n> \\(decided)\n> B\n"},
		{q(Block{Runs: run("(decided)"), Status: "proposed"}), "> [!DECISION]\n> (proposed)\n> \\(decided)\n"},
		{q(Block{Runs: run("(theo họp) A")}), "> [!DECISION]\n> \\(theo họp) A\n"},
	} {
		md := ToMarkdown([]Block{c.b}, people...)
		if md != c.md {
			t.Errorf("markdown = %q, want %q", md, c.md)
		}
		if back := FromMarkdownFor(md, append(people, Person{ID: 99})); len(back) != 1 || !sameBlock(back[0], c.b) {
			t.Errorf("%q reads back as %+v, want %+v", md, back, c.b)
		}
	}
}

func TestDecisionMarkdownLeavesOrdinaryTextAlone(t *testing.T) {
	people := People{{ID: 7, Email: "an@example.com"}}
	for _, line := range []string{"(2026-02-30)", "()", "(@)", "(replaced by nothing)", "(replaced by /a/x#block=b1)", "(theo họp) sau"} {
		b := FromMarkdownFor("> [!DECISION]\n> "+line+"\n> Nội dung", people)
		if len(b) != 1 || b[0].Tone != "decision" || b[0].Who != 0 || b[0].Due != "" || (b[0].Status == "proposed") != (line != "()") || b[0].Newer != "" || PlainText(b[0].Runs) != line+"\nNội dung" {
			t.Errorf("%q became %+v", line, b)
		}
	}
	if b := FromMarkdownFor("> [!NOTE]\n> (@an, decided)", people); b[0].Who != 0 || b[0].Status != "" {
		t.Errorf("another callout took the line: %+v", b)
	}
	if b := FromMarkdown("> [!DECISION]\n> (decided)\n> A"); b[0].Tone != "" || b[0].Status != "" || !strings.Contains(PlainText(b[0].Runs), "[!DECISION]") {
		t.Errorf("a reader without decisions made one: %+v", b)
	}
}

func TestDraftKeepsAndMergesADecision(t *testing.T) {
	rec := func(data string) []live.Record { return []live.Record{blockRec(data)} }
	base := rec(`{"at":"a0",` + decided + `}`)
	texted := rec(`{"at":"a0",` + strings.Replace(decided, "SQLite", "SQLite nhé", 1) + `}`)
	got, err := MergeDraft(base, texted, rec(`{"at":"a0",`+strings.Replace(decided, "replaced", "decided", 1)+`}`), nil)
	if err != nil || len(got.Conflicts) != 0 || len(got.Ops) != 1 {
		t.Fatalf("text beside status = %+v %v", got, err)
	}
	if b, _ := decodeBlock(got.Ops[0].Data); b.Status != "decided" || b.Newer != srcPage+"#b9" || PlainText(b.Runs) != "Dùng SQLite nhé" {
		t.Errorf("merged = %+v", b)
	}
	got, err = MergeDraft(base, rec(`{"at":"a0",`+strings.Replace(decided, "replaced", "decided", 1)+`}`), rec(`{"at":"a0",`+strings.Replace(decided, "replaced", "proposed", 1)+`}`), nil)
	if err != nil || len(got.Conflicts) != 1 || got.Conflicts[0].OursStyle["status"] != "decided" || got.Conflicts[0].TheirsStyle["status"] != "proposed" {
		t.Errorf("two statuses = %+v %v", got, err)
	}
	pend := cleanDraft(blockRec(`{"at":"a0",` + strings.Replace(decided, `[{"t":"Dùng SQLite"}]`, `[{"t":"a"},{"t":"b","s":"s1","k":"+"}]`, 1) + `}`))
	b, _ := decodeBlock(pend.Data)
	holdsDecision(t, "a draft started over a suggestion", b)
}

func TestDiffShowsWhatChangedInADecision(t *testing.T) {
	out := Diff([]live.Record{blockRec(`{"at":"a0",` + strings.Replace(decided, "replaced", "decided", 1) + `}`)}, []live.Record{blockRec(`{"at":"a0",` + decided + `}`)}, Person{ID: 7, Email: "an@example.com"})
	if raw, _ := json.Marshal(out); len(out) != 1 || out[0].Status != "changed" || !strings.Contains(string(raw), "replaced") || !strings.Contains(string(raw), "@an") {
		t.Errorf("diff = %s", raw)
	}
}

func TestASharedDecisionPointsBackToItsOwnPage(t *testing.T) {
	all := []Block{{ID: "h", Type: "heading", Level: 1}, {ID: "b1", Type: "quote", Tone: "decision", Newer: "#b2"}, {ID: "b2", Type: "quote", Tone: "decision", Newer: "11112222-0000-4000-8000-00000000000a#b3"}}
	got := section(srcPage, all, "h")
	if len(got.Blocks) != 3 || got.Blocks[1].Newer != srcPage+"#b2" || got.Blocks[2].Newer != "11112222-0000-4000-8000-00000000000a#b3" {
		t.Errorf("shared = %+v", got.Blocks)
	}
	if all[1].Newer != "#b2" {
		t.Error("the source was changed")
	}
}

func TestDecisionTextForTheList(t *testing.T) {
	for data, want := range map[string]string{
		`{"at":"a0",` + decided + `}`: "Dùng SQLite",
		`{"at":"a0","type":"quote","tone":"decision","runs":[{"t":"Cũ"},{"t":" mới","s":"s1","k":"+"}]}`: "Cũ",
		`{"at":"a0","type":"quote","tone":"decision","runs":[{"t":"mới","s":"s1","k":"+"}]}`:             "",
		`{"at":"a0","type":"quote","tone":"decision","runs":[{"t":"  \n "}]}`:                            "",
		`{"at":"a0","type":"quote","tone":"note","runs":[{"t":"x"}],"status":"decided"}`:                 "",
		`{"at":"a0","type":"paragraph","tone":"decision","runs":[{"t":"x"}]}`:                            "",
	} {
		if r, _ := decisionRowOf("p", blockRec(data)); r.text != want {
			t.Errorf("%s lists %q, want %q", data, r.text, want)
		}
	}
}

package doc

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
)

func TestValidateTaskFields(t *testing.T) {
	cases := []struct {
		name, data string
		ok         bool
	}{
		{"person and day", `{"at":"a0","type":"check","who":7,"due":"2026-12-31"}`, true},
		{"person only", `{"at":"a0","type":"check","who":7}`, true},
		{"day only", `{"at":"a0","type":"check","due":"2026-12-31"}`, true},
		{"left on a paragraph by an old tab", `{"at":"a0","type":"paragraph","who":7,"due":"2026-12-31"}`, true},
		{"on a table", `{"at":"a0","type":"table","rows":[[[]]],"who":7}`, false},
		{"on an image", `{"at":"a0","type":"image","src":"data:image/png;base64,iVBORw0KGgo=","due":"2026-12-31"}`, false},
		{"e-mail", `{"at":"a0","type":"check","who":"an@example.com"}`, false},
		{"nobody", `{"at":"a0","type":"check","who":0}`, false},
		{"negative", `{"at":"a0","type":"check","who":-7}`, false},
		{"fraction", `{"at":"a0","type":"check","who":7.5}`, false},
		{"list", `{"at":"a0","type":"check","who":[7]}`, false},
		{"too large for a browser", `{"at":"a0","type":"check","who":9007199254740993}`, false},
		{"no such day", `{"at":"a0","type":"check","due":"2026-02-30"}`, false},
		{"time", `{"at":"a0","type":"check","due":"2026-12-31T10:00:00Z"}`, false},
		{"empty day", `{"at":"a0","type":"check","due":""}`, false},
	}
	for _, c := range cases {
		if err := Validate("blocks", "b1", obj(t, c.data)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestPublicViewKeepsTheDayAndNeverThePerson(t *testing.T) {
	for _, data := range []string{
		`{"at":"a0","type":"check","checked":1,"who":7,"due":"2026-12-31"}`,
		`{"at":"a0","type":"check","checked":1,"runs":[{"t":"x"}],"who":7,"due":"2026-12-31"}`,
		`{"at":"a0","type":"check","checked":1,"runs":[{"t":"x"},{"t":"y","s":"s1","k":"+","u":8,"n":"An","w":1}],"who":7,"due":"2026-12-31"}`,
		`{"at":"a0","type":"paragraph","checked":1,"runs":[{"t":"x"}],"who":7,"due":"2026-12-31"}`,
	} {
		in := live.Record{Coll: "blocks", ID: "b1", Data: json.RawMessage(data)}
		out := Kind.PublicRecord(in)
		if strings.Contains(string(out.Data), "who") {
			t.Errorf("%s: public view names the person: %s", data, out.Data)
		}
		if !strings.Contains(string(out.Data), `"due":"2026-12-31"`) || !strings.Contains(string(out.Data), `"checked":1`) {
			t.Errorf("%s: public view lost the tick or the day: %s", data, out.Data)
		}
		if string(in.Data) != data {
			t.Errorf("the stored record was changed: %s", in.Data)
		}
	}
}

func TestViewerMayNotAssign(t *testing.T) {
	for _, merged := range []string{
		`{"at":"a0","type":"check","runs":[{"t":"x"}],"who":7}`,
		`{"at":"a0","type":"check","runs":[{"t":"x"}],"due":"2026-12-31"}`,
	} {
		if _, err := stampTest(t, viewerAn, `{"at":"a0","type":"check","runs":[{"t":"x"}]}`, merged); err == nil {
			t.Errorf("a viewer wrote %s", merged)
		}
	}
}

func TestTaskMarkdownReadsBackExactly(t *testing.T) {
	people := People{{ID: 7, Name: "Nguyễn An", Email: "an@example.com"}, {ID: 8, Name: "Bình", Email: "binh_le@example.com"},
		{ID: 9, Name: "Lan", Email: "lan@example.com"}, {ID: 10, Name: "Lan", Email: "lan@example.org"}}
	run := func(s string) []Run { return []Run{{T: s}} }
	for _, c := range []struct {
		b  Block
		md string
	}{
		{Block{Type: "check", Runs: run("Gọi"), Who: 7, Due: "2026-12-31"}, "- [ ] Gọi (@an, 2026-12-31)\n"},
		{Block{Type: "check", Runs: run("Gọi"), Checked: 1, Who: 8}, "- [x] Gọi (@binh_le)\n"},
		{Block{Type: "check", Runs: run("Gọi"), Due: "2026-12-31"}, "- [ ] Gọi (@, 2026-12-31)\n"},
		{Block{Type: "check", Runs: run("Gọi"), Who: 9}, "- [ ] Gọi (@lan@example.com)\n"},
		{Block{Type: "check", Runs: run("Gọi"), Who: 99}, "- [ ] Gọi (@~99)\n"},
		{Block{Type: "check", Who: 7}, "- [ ] (@an)\n"},
		{Block{Type: "check", Runs: run("Gọi (@an)"), Who: 8}, "- [ ] Gọi \\(@an) (@binh_le)\n"},
		{Block{Type: "check", Runs: run("Gọi (@an, 2026-12-31)")}, "- [ ] Gọi \\(@an, 2026-12-31)\n"},
		{Block{Type: "check", Runs: run(`Gọi \(@an)`)}, "- [ ] Gọi \\\\\\(@an)\n"},
		{Block{Type: "check", Runs: []Run{{T: "Gọi ", B: 1}, {T: "(@an)", I: 1}}}, ""},
		{Block{Type: "check", Runs: run("Gọi (@home, 2026)")}, ""},
	} {
		md := ToMarkdown([]Block{c.b}, people...)
		if c.md != "" && md != c.md {
			t.Errorf("markdown = %q, want %q", md, c.md)
		}
		back := FromMarkdownFor(md, append(people, Person{ID: 99}))
		if len(back) != 1 || !sameBlock(back[0], c.b) {
			t.Errorf("%q reads back as %+v, want %+v", md, back, c.b)
		}
	}
}

func TestTaskMarkdownLeavesOrdinaryTextAlone(t *testing.T) {
	people := People{{ID: 7, Name: "Nguyễn An", Email: "an@example.com"}, {ID: 9, Name: "Lan", Email: "lan@example.com"}, {ID: 10, Name: "Lan", Email: "lan@example.org"}}
	for _, text := range []string{"Gọi (@home, 2026)", "Gọi (@nobody)", "Gọi (@nobody, 2026-12-31)", "Gọi (@lan, 2026-12-31)", "Gọi (@an, 2026-02-30)",
		"Gọi (2026-12-31)", "Gọi (@)", "Gọi (@an) sau", "Gọi(@an)", "Gọi @an", "Gọi (@~99)"} {
		b := FromMarkdownFor("- [ ] "+text, people)
		if len(b) != 1 || b[0].Who != 0 || b[0].Due != "" || PlainText(b[0].Runs) != text {
			t.Errorf("%q became %+v", text, b)
		}
	}
	for _, name := range []string{"@AN", "@an@example.com", "@nguyễn an", "@~7"} {
		b := FromMarkdownFor("- [ ] Gọi ("+name+", 2026-12-31)", people)
		if b[0].Who != 7 || b[0].Due != "2026-12-31" || PlainText(b[0].Runs) != "Gọi" {
			t.Errorf("%s names %+v, want person 7", name, b[0])
		}
	}
	if b := FromMarkdown("- [ ] Gọi (@, 2026-12-31)"); b[0].Due != "" || PlainText(b[0].Runs) != "Gọi (@, 2026-12-31)" {
		t.Errorf("a reader that knows no tasks took the day: %+v", b)
	}
	if b := FromMarkdownFor("- (@an)\n\n(@an)", people); b[0].Who != 0 || b[1].Who != 0 {
		t.Errorf("only a check line takes a person: %+v", b)
	}
}

func TestNewPageKeepsTheDayAndNeverTheName(t *testing.T) {
	for _, c := range []struct{ line, text, due, name string }{
		{"Gọi (@, 2026-12-31)", "Gọi", "2026-12-31", ""},
		{"Gọi (@an, 2026-12-31)", "Gọi", "2026-12-31", "an"},
		{"Gọi (@an@example.com)", "Gọi", "", "an@example.com"},
		{"Gọi (@Nguyễn An , 2026-12-31) ", "Gọi", "2026-12-31", "Nguyễn An"},
		{"Gọi (@an, 2026-02-30)", "Gọi (2026-02-30)", "", "an"},
		{"Gọi (@an, gấp, 2026-12-31)", "Gọi (gấp)", "2026-12-31", "an"},
		{"Gọi (@an, @binh)", "Gọi", "", "an|binh"},
		{"Gọi(@an)", "Gọi", "", "an"},
		{"(@an)", "", "", "an"},
		{"Gọi (@)", "Gọi (@)", "", ""},
		{`Gọi \(@an)`, "Gọi (@an)", "", ""},
		{"Gọi (@an) sau", "Gọi (@an) sau", "", ""},
		{"Gọi", "Gọi", "", ""},
	} {
		blocks, notes := ReadNewPage("- [ ] " + c.line)
		if len(blocks) != 1 {
			t.Fatalf("%q = %+v", c.line, blocks)
		}
		if b := blocks[0]; b.Type != "check" || b.Who != 0 || PlainText(b.Runs) != c.text || b.Due != c.due || strings.Join(notes.Names, "|") != c.name {
			t.Errorf("%q = %q due %q names %v", c.line, PlainText(b.Runs), b.Due, notes.Names)
		}
	}
}

func TestDraftMergesTheTaskBesideTheText(t *testing.T) {
	rec := func(data string) []live.Record {
		return []live.Record{{Coll: "blocks", ID: "b1", Data: json.RawMessage(data)}}
	}
	base := rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách"}],"who":7}`)
	got, err := MergeDraft(base, rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách"}],"who":8,"due":"2026-12-31"}`),
		rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách hàng"}],"who":7}`), nil)
	if err != nil || len(got.Conflicts) != 0 || len(got.Ops) != 1 {
		t.Fatalf("merge = %+v %v", got, err)
	}
	b, _ := decodeBlock(got.Ops[0].Data)
	if b.Who != 8 || b.Due != "2026-12-31" || PlainText(b.Runs) != "Gọi khách hàng" {
		t.Errorf("merged block = %+v", b)
	}
	got, err = MergeDraft(base, rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách"}],"who":8}`), rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách"}],"who":9}`), nil)
	if err != nil || len(got.Conflicts) != 1 {
		t.Fatalf("two persons = %+v %v", got, err)
	}
	if c := got.Conflicts[0]; c.OursStyle["who"] != "8" || c.TheirsStyle["who"] != "9" {
		t.Errorf("conflict = %+v", c)
	}
	got, err = MergeDraft(base, rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách"}]}`), rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi khách nhé"}],"who":7}`), nil)
	if b, _ := decodeBlock(got.Ops[0].Data); err != nil || b.Who != 0 || PlainText(b.Runs) != "Gọi khách nhé" {
		t.Errorf("cleared person = %+v %v", b, err)
	}
	pend := cleanDraft(rec(`{"at":"a0","type":"check","runs":[{"t":"a"},{"t":"b","s":"s1","k":"+"}],"who":7,"due":"2026-12-31"}`)[0])
	if b, _ := decodeBlock(pend.Data); b.Who != 7 || b.Due != "2026-12-31" {
		t.Errorf("a draft lost the task: %s", pend.Data)
	}
}

func TestDiffNamesThePersonAndTheDay(t *testing.T) {
	rec := func(data string) []live.Record {
		return []live.Record{{Coll: "blocks", ID: "b1", Data: json.RawMessage(data)}}
	}
	out := Diff(rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi"}]}`), rec(`{"at":"a0","type":"check","runs":[{"t":"Gọi"}],"who":7,"due":"2026-12-31"}`), Person{ID: 7, Email: "an@example.com"})
	if raw, _ := json.Marshal(out); len(out) != 1 || !strings.Contains(string(raw), "@an") || !strings.Contains(string(raw), "2026-12-31") {
		t.Errorf("diff = %s", raw)
	}
}

package doc

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

func TestEachFactOfADecisionIsReadOnItsOwn(t *testing.T) {
	people := People{{ID: 7, Name: "An (Kế toán)", Email: "an@example.com"}}
	for line, want := range map[string]Block{
		"(@nobody, 2026-12-28, proposed)":               {Due: "2026-12-28", Status: "proposed"},
		"(@an, sau, proposed)":                          {Who: 7, Status: "proposed", Runs: []Run{{T: "(sau)"}}},
		"(2026-02-30, proposed)":                        {Status: "proposed", Runs: []Run{{T: "(2026-02-30)"}}},
		"(Proposed)":                                    {Status: "proposed"},
		"(nobody@example.com, proposed)":                {Status: "proposed"},
		"(proposed, hỏi nobody@example.com)":            {Status: "proposed", Runs: []Run{{T: "(hỏi)"}}},
		"(@an, @nobody)":                                {Who: 7},
		"(@an) gặp (b)":                                 {Who: 7, Runs: []Run{{T: "gặp (b)"}}},
		"(proposed, duyệt bởi @Bình An)":                {Status: "proposed", Runs: []Run{{T: "(duyệt bởi)"}}},
		"(@an,2026-12-28,proposed)":                     {Who: 7, Due: "2026-12-28", Status: "proposed"},
		"( @an ,  proposed )":                           {Who: 7, Status: "proposed"},
		"(@an; proposed)":                               {Who: 7, Status: "proposed"},
		"(@nobody proposed)":                            {Status: "proposed"},
		"(proposed by nobody@example.com)":              {Status: "proposed", Runs: []Run{{T: "(proposed by)"}}},
		"(proposed by the team)":                        {Status: "proposed", Runs: []Run{{T: "(proposed by the team)"}}},
		"(hỏi @Bình)":                                   {Status: "proposed", Runs: []Run{{T: "(hỏi)"}}},
		"(5 @ phòng 2)":                                 {Status: "proposed", Runs: []Run{{T: "(5 @ phòng 2)"}}},
		"(@nobody)":                                     {},
		"(proposed, @An (Kế toán))":                     {Who: 7, Status: "proposed"},
		"(@nobody, proposed) Dùng ngay":                 {Status: "proposed", Runs: []Run{{T: "Dùng ngay"}}},
		"(proposed, replaced by nothing)":               {Status: "proposed", Runs: []Run{{T: "(replaced by nothing)"}}},
		"(decided, proposed)":                           {Status: "decided", Runs: []Run{{T: "(proposed)"}}},
		"(replaced, replaced by #block=b1, 2026-12-28)": {Status: "replaced", Newer: "#b1", Due: "2026-12-28"},
	} {
		b := FromMarkdownFor("> [!DECISION]\n> "+line+"\n> Nội dung", people)
		if len(b) != 1 {
			t.Fatalf("%q became %+v", line, b)
		}
		text := strings.TrimPrefix(PlainText(want.Runs)+"\nNội dung", "\n")
		if got := b[0]; got.Who != want.Who || got.Due != want.Due || got.Status != want.Status || got.Newer != want.Newer || PlainText(got.Runs) != text {
			t.Errorf("%q became %+v", line, got)
		}
	}
	for _, text := range []string{"(proposed, @An (Kế toán))", "(proposed) A", "(a) b (c)", "(decided)"} {
		in := Block{Type: "quote", Tone: "decision", Runs: []Run{{T: text}}}
		md := ToMarkdown([]Block{in}, people...)
		if b := FromMarkdownFor(md, people); len(b) != 1 || !sameBlock(b[0], in) {
			t.Errorf("%q reads back as %+v", md, b)
		}
	}
}

func TestASeedNamesNobodyAndLinksToNoBlockOfItsOwn(t *testing.T) {
	seed, _ := json.Marshal(map[string]string{"markdown": "Mở đầu\n\n> [!DECISION]\n> Không liên quan\n\n> [!DECISION]\n> (@an, 2026-12-28, replaced, replaced by #block=b2)\n> Cũ hai\n\n> [!DECISION]\n> (an@example.com, proposed, replaced by /a/" + srcPage + "#block=b2)\n> Xa"})
	ops, err := ParseSeed(seed)
	if err != nil || len(ops) != 4 {
		t.Fatalf("%d ops, %v", len(ops), err)
	}
	near, _ := decodeBlock(ops[2].Data)
	if near.Newer != "" || near.Status != "replaced" || near.Due != "2026-12-28" || PlainText(near.Runs) != "Cũ hai" {
		t.Errorf("near = %+v", near)
	}
	far, _ := decodeBlock(ops[3].Data)
	if far.Newer != srcPage+"#b2" || far.Status != "proposed" || PlainText(far.Runs) != "Xa" {
		t.Errorf("far = %+v", far)
	}
}

func TestADeciderNeverBecomesAnAssignee(t *testing.T) {
	obj := func(s string) map[string]json.RawMessage { return rawBlock(json.RawMessage(s)) }
	go_ := func(old, fields string) string {
		t.Helper()
		op := live.Op{Op: "patch", Coll: "blocks", ID: "d1", Fields: obj(fields)}
		was, merged := obj(old), obj(old)
		for k, v := range op.Fields {
			if string(v) == "null" {
				delete(merged, k)
			} else {
				merged[k] = v
			}
		}
		out, err := Stamp(live.Author{ID: 7}, op, was, merged, time.Unix(1, 0))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(out)
		return string(raw)
	}
	only := `{"at":"a0","type":"quote","tone":"decision","who":9,"due":"2026-12-28"}`
	line := go_(only, `{"type":"paragraph","tone":null}`)
	if !strings.Contains(line, `"who":9`) || !strings.Contains(line, `"due"`) {
		t.Errorf("an old tab lost the person for its undo: %s", line)
	}
	for name, got := range map[string]string{
		"at once":          go_(only, `{"type":"check","tone":null}`),
		"by way of a line": go_(line, `{"type":"check"}`),
	} {
		for _, bad := range []string{`"who"`, `"due"`, `"status"`, `"newer"`} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: %s", name, got)
			}
		}
	}
	if got := go_(line, `{"type":"check","who":8}`); !strings.Contains(got, `"who":8`) || strings.Contains(got, `"due"`) {
		t.Errorf("an assignment made with the change = %s", got)
	}
	if got := go_(`{"at":"a0","type":"paragraph","who":9,"due":"2026-12-28"}`, `{"type":"check"}`); !strings.Contains(got, `"who":9`) {
		t.Errorf("a task that was a line for a while lost its person: %s", got)
	}
}

func TestAnyWordsOfADecisionReadBack(t *testing.T) {
	people := People{{ID: 7, Name: "An (Kế toán)", Email: "an@example.com"}}
	pieces := []string{"(", ")", "@", ",", ", ", " ", "\u00a0", "\n", "an", "@an", "proposed", "decided", "2026-12-28", "replaced by #block=b1", "a@b.co", "A"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 50000 {
		var words strings.Builder
		for range r.IntN(8) {
			words.WriteString(pieces[r.IntN(len(pieces))])
		}
		in := Block{Type: "quote", Tone: "decision", Runs: []Run{{T: words.String()}}}
		note := in
		note.Tone = "note"
		md := ToMarkdown([]Block{in}, people...)
		got, notes := ReadMarkdown(md, people)
		plain := FromMarkdownFor(ToMarkdown([]Block{note}, people...), people)
		if len(got) != 1 || len(plain) != 1 || PlainText(got[0].Runs) != PlainText(plain[0].Runs) || got[0].Who != 0 || got[0].Status != "" || got[0].Due != "" || got[0].Newer != "" || len(notes.Names) != 0 {
			t.Fatalf("%q as %q reads back as %+v %+v, another callout as %+v", words.String(), md, got, notes, plain)
		}
	}
}

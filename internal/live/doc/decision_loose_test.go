package doc

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func TestAFactsLineInAnyFormKeepsNoName(t *testing.T) {
	people := People{{ID: 7, Name: "An (Kế toán)", Email: "an@example.com"}}
	const all = "x@out.test, 2026-12-28, proposed"
	want := Block{Due: "2026-12-28", Status: "proposed"}
	for md, w := range map[string]Block{
		">  (" + all + ")":                              want,
		">\t(" + all + ")":                              want,
		"> \u00a0\u200b(" + all + ")":                   want,
		">\n>\n> (" + all + ")":                         want,
		"> (2026-12-28) (@x@out.test) (proposed)":       want,
		"> (2026-12-28)\n> (@x@out.test, proposed)":     want,
		"> (@" + all:                                    want,
		"> (@x@out.test,\n> 2026-12-28, proposed)":      want,
		"> @" + all + ")":                               want,
		"> @" + all:                                     want,
		"> 2026-12-28; proposed; @Bình An":              want,
		"> （@x@out.test， 2026-12-28、proposed）":          want,
		"> **(@" + all + ")**":                          want,
		"> *(**@x@out.test**, 2026-12-28, `proposed`)*": want,
		"> - (" + all + ")":                             want,
		"> (" + all + "))":                              want,
		"> (theo họp) (" + all + ")":                    {Due: "2026-12-28", Status: "proposed", Runs: []Run{{T: "(theo họp)"}}},
		"> **(@an) Dùng**":                              {Who: 7, Runs: []Run{{T: "Dùng", B: 1}}},
		"> (@x@out.test, propsed)":                      {Status: "proposed", Runs: []Run{{T: "(propsed)"}}},
		"> (status: decided, by x@out.test":             {Status: "proposed", Runs: []Run{{T: "(status: decided, by"}}},
		"> (propsed)":                                   {Status: "proposed", Runs: []Run{{T: "(propsed)"}}},
		"> ()":                                          {Runs: []Run{{T: "()"}}},
		"> @An đồng ý với cách này":                     {Runs: []Run{{T: "@An đồng ý với cách này"}}},
		"> Decided, finally":                            {Runs: []Run{{T: "Decided, finally"}}},
	} {
		got, notes := ReadMarkdown("> [!DECISION]\n"+md+"\n> Nội dung", people)
		if len(got) != 1 {
			t.Errorf("%q became %+v", md, got)
			continue
		}
		b := got[0]
		text := strings.TrimPrefix(PlainText(w.Runs)+"\nNội dung", "\n")
		if b.Who != w.Who || b.Due != w.Due || b.Status != w.Status || PlainText(b.Runs) != text {
			t.Errorf("%q became %+v", md, b)
		}
		if named := strings.Contains(md, "x@out") || strings.Contains(md, "@Bình"); named != (len(notes.Names) == 1) {
			t.Errorf("%q names %q", md, notes.Names)
		}
	}
	got, notes := ReadMarkdown("> [!DECISION] (@"+all+")\n> Nội dung", people)
	if b := got[0]; b.Tone != DecisionTone || b.Status != "proposed" || PlainText(b.Runs) != "Nội dung" || len(notes.Names) != 1 {
		t.Errorf("on the line of the mark: %+v %+v", b, notes)
	}
	for _, md := range []string{"> [!NOTE]\n>  (" + all + ")", "> (" + all + ")", "> [!NOTE] (" + all + ")", "(" + all + ")"} {
		plain := FromMarkdown(md)
		got, notes := ReadMarkdown(md, people)
		if len(got) != 1 || !sameBlock(got[0], plain[0]) || len(notes.Names) != 0 || !strings.Contains(PlainText(got[0].Runs), all) {
			t.Errorf("%q became %+v", md, got)
		}
	}
}

func TestDecisionsWithFactsAndStylesReadBack(t *testing.T) {
	people := People{{ID: 7, Name: "An (Kế toán)"}, {ID: 8, Name: "B", Email: "b_@example.com"}}
	pieces := []string{"(", ")", "（", "）", "@", ",", "; ", " ", "\u00a0", "\u200b", "\n", "\\", "*", "_", "-", "#", ">", "an", "@an", "proposed", "Decided", "2026-12-28", "replaced", "replaced by #block=b1", "a@b.co", "x"}
	r := rand.New(rand.NewPCG(3, 4))
	for range 100000 {
		var runs []Run
		for range 1 + r.IntN(3) {
			var words strings.Builder
			for range r.IntN(6) {
				words.WriteString(pieces[r.IntN(len(pieces))])
			}
			runs = append(runs, Run{T: words.String(), B: r.IntN(2), I: r.IntN(2)})
		}
		note := Block{Type: "quote", Tone: "note", Runs: runs}
		in := Block{Type: "quote", Tone: DecisionTone, Runs: runs}
		if r.IntN(2) == 0 {
			in.Who, in.Due, in.Status, in.Newer = int64(7+r.IntN(2)), "2026-12-28", Statuses[r.IntN(3)], "#b_1_"
		}
		md := ToMarkdown([]Block{in}, people...)
		got, notes := ReadMarkdown(md, people)
		plain := FromMarkdownFor(ToMarkdown([]Block{note}, people...), people)
		if len(plain) != 1 {
			continue
		}
		want := in
		want.Runs = plain[0].Runs
		if len(got) != 1 || !sameBlock(got[0], want) || len(notes.Names) != 0 {
			t.Fatalf("%q reads back as %+v %+v, want %+v", md, got, notes, want)
		}
	}
}

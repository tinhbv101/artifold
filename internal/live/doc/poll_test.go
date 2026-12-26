package doc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

const lunch = `{"q":"Ăn gì?","choices":[{"id":"c1","t":"Phở"},{"id":"c2","t":"Bún"}]}`

func pollBlock(poll string) string {
	return `{"at":"a0","type":"quote","runs":[{"t":"Ăn gì?\n- Phở\n- Bún"}],"poll":` + poll + `}`
}

func TestValidatePoll(t *testing.T) {
	many := func(n int) string {
		var c []string
		for i := range n {
			c = append(c, fmt.Sprintf(`{"id":"c%d","t":"x%d"}`, i, i))
		}
		return `{"q":"Ăn gì?","choices":[` + strings.Join(c, ",") + `]}`
	}
	two := `"choices":[{"id":"c1","t":"Phở"},{"id":"c2","t":"Bún"}]`
	for _, c := range []struct {
		name, poll string
		ok         bool
	}{
		{"plain", lunch, true},
		{"every setting", `{"q":"Ăn gì?",` + two + `,"multi":1,"anon":1,"show":"closed","public":1,"close":1798650000}`, true},
		{"ten choices", many(10), true},
		{"eleven choices", many(11), false},
		{"one choice", many(1), false},
		{"no choices", `{"q":"Ăn gì?"}`, false},
		{"no question", `{"q":" ",` + two + `}`, false},
		{"empty choice", `{"q":"Ăn gì?","choices":[{"id":"c1","t":"Phở"},{"id":"c2","t":" "}]}`, false},
		{"same words", `{"q":"Ăn gì?","choices":[{"id":"c1","t":"Phở"},{"id":"c2","t":" phở "}]}`, false},
		{"same id", `{"q":"Ăn gì?","choices":[{"id":"c1","t":"Phở"},{"id":"c1","t":"Bún"}]}`, false},
		{"bad id", `{"q":"Ăn gì?","choices":[{"id":"c 1","t":"Phở"},{"id":"c2","t":"Bún"}]}`, false},
		{"no id", `{"q":"Ăn gì?","choices":[{"t":"Phở"},{"id":"c2","t":"Bún"}]}`, false},
		{"unknown setting", `{"q":"Ăn gì?",` + two + `,"votes":3}`, false},
		{"unknown show", `{"q":"Ăn gì?",` + two + `,"show":"never"}`, false},
		{"flag", `{"q":"Ăn gì?",` + two + `,"anon":2}`, false},
		{"negative close", `{"q":"Ăn gì?",` + two + `,"close":-1}`, false},
		{"long choice", `{"q":"Ăn gì?","choices":[{"id":"c1","t":"` + strings.Repeat("a", 201) + `"},{"id":"c2","t":"Bún"}]}`, false},
		{"not an object", `[1]`, false},
	} {
		if err := Validate("blocks", "b1", obj(t, pollBlock(c.poll))); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
	if Validate("blocks", "b1", obj(t, `{"at":"a0","type":"table","rows":[[[]]],"poll":`+lunch+`}`)) == nil {
		t.Error("a table took a poll")
	}
	if err := Validate("blocks", "b1", obj(t, strings.Replace(pollBlock(lunch), "quote", "paragraph", 1))); err != nil {
		t.Errorf("a poll an old tab made a paragraph is refused: %v", err)
	}
}

func stampedPoll(t *testing.T, a live.Author, old, merged string) (Block, error) {
	t.Helper()
	var was map[string]json.RawMessage
	if old != "" {
		was = obj(t, old)
	}
	out, err := Stamp(a, live.Op{Op: "set", Coll: "blocks", ID: "b1"}, was, obj(t, merged), time.Unix(1, 0))
	if err != nil {
		return Block{}, err
	}
	data, _ := json.Marshal(out)
	b, _ := decodeBlock(data)
	return b, nil
}

func TestTheTextOfAPollFollowsItsChoices(t *testing.T) {
	b, err := stampedPoll(t, live.Author{ID: 7, Name: "An"}, "", `{"at":"a0","type":"quote","poll":{"q":" Ăn \n gì? ","choices":[{"id":"c1","t":" Phở "},{"id":"c2","t":"Bún"}]}}`)
	if err != nil || PlainText(b.Runs) != "Ăn gì?\n- Phở\n- Bún" || b.Poll.Q != "Ăn gì?" || b.Poll.Choices[0] != (Choice{"c1", "Phở"}) {
		t.Fatalf("new poll = %+v %v", b, err)
	}
	b, err = stampedPoll(t, live.Author{ID: 7, Name: "An"}, pollBlock(lunch), pollBlock(strings.Replace(lunch, "Bún", "Bún chả", 1)))
	if err != nil || PlainText(b.Runs) != "Ăn gì?\n- Phở\n- Bún chả" || b.Poll.Choices[1].ID != "c2" {
		t.Errorf("reworded = %+v %v", b, err)
	}
	for name, merged := range map[string]string{
		"typing":     strings.Replace(pollBlock(lunch), `- Phở`, `- Phở bò`, 1),
		"emptied":    strings.Replace(pollBlock(lunch), `{"t":"Ăn gì?\n- Phở\n- Bún"}`, "", 1),
		"suggestion": strings.Replace(pollBlock(lunch), `{"t":"Ăn gì?\n- Phở\n- Bún"}`, `{"t":"Ăn gì?\n- Phở\n- Bún"},{"t":"x","s":"s1","k":"+"}`, 1),
	} {
		if _, err := stampedPoll(t, live.Author{ID: 7, Name: "An"}, pollBlock(lunch), merged); err == nil {
			t.Errorf("%s in the text of a poll was taken", name)
		}
	}
	if _, err := stampedPoll(t, viewerAn, pollBlock(lunch), strings.Replace(pollBlock(lunch), `"id":"c2","t":"Bún"`, `"id":"c2","t":"Cơm"`, 1)); err == nil {
		t.Error("a viewer changed a choice")
	}
}

func TestPollMarkdownReadsBackExactly(t *testing.T) {
	poll := func(p Poll) Block { return Block{Type: "quote", Poll: &p, Runs: p.Runs()} }
	c := func(texts ...string) (out []Choice) {
		for i, s := range texts {
			out = append(out, Choice{fmt.Sprint("c", i+1), s})
		}
		return out
	}
	for _, x := range []struct {
		b  Block
		md string
	}{
		{poll(Poll{Q: "Ăn gì?", Choices: c("Phở", "Bún")}), "> [!POLL]\n> Ăn gì?\n> - Phở\n> - Bún\n"},
		{poll(Poll{Q: "Ngày nào?", Choices: c("T2", "T3", "T4"), Multi: 1, Anon: 1, Show: "closed", Public: 1, Close: 1798650000}),
			"> [!POLL multiple anonymous results=closed public closes=2026-12-30T17:00:00Z]\n> Ngày nào?\n> - T2\n> - T3\n> - T4\n"},
		{poll(Poll{Q: "- *a* [b](https://x.test) `c`", Choices: c("- [ ] x_y", `\`, "[!POLL]", "<!-- a -->"), Show: "now"}), ""},
	} {
		md := ToMarkdown([]Block{x.b, {Type: "paragraph", Runs: []Run{{T: "sau"}}}})
		if x.md != "" && md != x.md+"\nsau\n" {
			t.Errorf("markdown = %q, want %q", md, x.md)
		}
		back := FromMarkdownFor(md, nil)
		if len(back) != 2 || !sameBlock(back[0], x.b) {
			t.Errorf("%q reads back as %+v", md, back)
		}
	}
}

func TestPollMarkdownLeavesOrdinaryTextAlone(t *testing.T) {
	for _, md := range []string{
		"> Ăn gì?\n> - Phở\n> - Bún", "- Phở\n- Bún", "> [!NOTE]\n> Ăn gì?\n> - Phở\n> - Bún", "> [!POLL]", "> [!POLL]\n> Ăn gì?\n> - Phở",
		"> [!POLL]\n> Ăn gì?\n> - Phở\n> - phở", "> [!POLL]\n> - Phở\n> - Bún", "> [!POLL]\n> Ăn gì?\n> - Phở\n> - Bún\n> thêm",
		"> [!POLL secret]\n> Ăn gì?\n> - Phở\n> - Bún", "> [!POLL closes=mai]\n> Ăn gì?\n> - Phở\n> - Bún", "[!POLL]\nĂn gì?\n- Phở\n- Bún",
		"> [!POLL]\n> Ăn gì?\n>" + strings.Repeat("\n> - x", 11),
	} {
		blocks := FromMarkdownFor(md, nil)
		for _, b := range blocks {
			if b.Poll != nil {
				t.Errorf("%q became a poll", md)
			}
		}
		if again := FromMarkdownFor(ToMarkdown(blocks), nil); ToMarkdown(again) != ToMarkdown(blocks) || len(again) > 0 && again[0].Poll != nil {
			t.Errorf("%q does not stay as it is: %q", md, ToMarkdown(again))
		}
	}
	if b := FromMarkdown("> [!POLL]\n> Ăn gì?\n> - Phở\n> - Bún"); b[0].Poll != nil || !strings.Contains(PlainText(b[0].Runs), "Phở") {
		t.Errorf("a page that has no polls read one: %+v", b)
	}
}

func TestDraftMergesAPollAsOne(t *testing.T) {
	rec := func(poll string) []live.Record {
		var p Poll
		_ = json.Unmarshal([]byte(poll), &p)
		data, _ := Marshal(Block{At: "a0", Type: "quote", Poll: &p, Runs: p.Runs()})
		return []live.Record{{Coll: "blocks", ID: "b1", Data: data}}
	}
	other := strings.Replace(lunch, "Bún", "Cơm", 1)
	got, err := MergeDraft(rec(lunch), rec(other), rec(lunch), nil)
	if err != nil || len(got.Ops) != 1 || len(got.Conflicts) != 0 {
		t.Fatalf("one side = %+v %v", got, err)
	}
	if b, _ := decodeBlock(got.Ops[0].Data); b.Poll == nil || b.Poll.Choices[1] != (Choice{"c2", "Cơm"}) || PlainText(b.Runs) != "Ăn gì?\n- Phở\n- Cơm" {
		t.Errorf("merged = %+v", b)
	}
	got, err = MergeDraft(rec(lunch), rec(other), rec(strings.Replace(lunch, "Phở", "Xôi", 1)), nil)
	if err != nil || len(got.Conflicts) != 1 || !strings.Contains(got.Conflicts[0].Ours, "Cơm") {
		t.Fatalf("both sides = %+v %v", got, err)
	}
	words := "chữ thường"
	if got, _ = MergeDraft(rec(lunch), rec(other), rec(strings.Replace(lunch, "Phở", "Xôi", 1)), map[string]live.DraftPick{"b1": {Text: &words}}); len(got.Conflicts) != 1 {
		t.Errorf("plain words took the place of a poll: %+v", got)
	}
}

func TestPollChoicesKeepTheirIDsByWords(t *testing.T) {
	old := &Poll{Q: "x", Choices: []Choice{{"a", "Phở"}, {"b", "Bún"}}}
	got := (&Poll{Q: "x", Choices: []Choice{{"c1", "bún"}, {"c2", "Cơm"}, {"c3", "Phở"}}}).KeepIDs(old, func() string { return "new" })
	if got.Choices[0].ID != "b" || got.Choices[1].ID != "new" || got.Choices[2].ID != "a" {
		t.Errorf("ids = %+v", got.Choices)
	}
}

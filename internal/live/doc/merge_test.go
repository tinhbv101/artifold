package doc

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
)

type mergeCase struct {
	Name, Field           string
	Base, Ours, Cur, Want json.RawMessage
}

func readMergeCases(t *testing.T, name string) []mergeCase {
	t.Helper()
	b, err := os.ReadFile("../../runtimes/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var cs []mergeCase
	if err := json.Unmarshal(b, &cs); err != nil {
		t.Fatal(err)
	}
	return cs
}

func compact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func TestMergeMatchesTheSharedCases(t *testing.T) {
	for _, file := range []string{"doc_merge.json", "doc_merge_random.json"} {
		for _, c := range readMergeCases(t, file) {
			ours := c.Ours
			if c.Field == "rows" && string(ours) == "[]" {
				ours = nil
			}
			left := 4_000_000
			got, err := Merge(c.Field, c.Base, ours, c.Cur, &left)
			if err != nil {
				t.Errorf("%s: %v", c.Name, err)
			} else if g, w := compact(t, got), compact(t, c.Want); g != w {
				t.Errorf("%s:\n got %s\nwant %s", c.Name, g, w)
			}
		}
	}
}

func TestMergeRefusesABadBase(t *testing.T) {
	left := 1000
	ok := json.RawMessage(`[{"t":"a"}]`)
	for _, bad := range []string{`null1`, `{}`, `[{"t":1}]`, `[{"t":"a","x":1}]`, `[{"t":"a","a":"javascript:x"}]`, `[{"t":"` + strings.Repeat("a", MaxTextRunes+1) + `"}]`} {
		if _, err := Merge("runs", json.RawMessage(bad), ok, ok, &left); err == nil {
			t.Errorf("base %.40s accepted", bad)
		}
	}
	if _, err := Merge("type", ok, ok, ok, &left); err == nil {
		t.Error("a field without a merge was merged")
	}
	if _, err := Merge("rows", json.RawMessage(`[[[{"t":"a","s":"s1","k":"+"}]]]`), json.RawMessage(`[[[]]]`), nil, &left); err == nil {
		t.Error("a suggestion in a base cell accepted")
	}
}

func randomRuns(r *rand.Rand, n int, letters string) []Run {
	var out []Run
	for range n {
		out = append(out, Run{T: string(letters[r.IntN(len(letters))]), B: r.IntN(2)})
	}
	return joinRuns(out)
}

func TestMergeKeepsWhatOnlyOnePersonTypedAndIsQuietWithoutAChange(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	insert := func(runs []Run, letters string) []Run {
		for range 1 + r.IntN(4) {
			as := atomsOf(runs)
			at := r.IntN(len(as) + 1)
			runs = runsOf(append(append(append([]atom{}, as[:at]...), atomsOf(randomRuns(r, 1+r.IntN(5), letters))...), as[at:]...))
		}
		return runs
	}
	for range 3000 {
		base := randomRuns(r, r.IntN(12), "ab")
		left := mergeSteps
		if got := mergeRuns(base, base, base, &left); !sameRuns(got, base) {
			t.Fatalf("unchanged: %v -> %v", base, got)
		}
		ours, cur := insert(base, "abc"), insert(base, "abd")
		if r.IntN(4) == 0 {
			left = r.IntN(10)
		}
		got := PlainText(mergeRuns(base, ours, cur, &left))
		for l, side := range map[string][]Run{"c": ours, "d": cur} {
			if n, want := strings.Count(got, l), strings.Count(PlainText(side), l); n != want {
				t.Fatalf("base %q ours %q cur %q = %q: %d × %s, want %d", PlainText(base), PlainText(ours), PlainText(cur), got, n, l, want)
			}
		}
	}
}

func TestMergePastTheBudgetKeepsBothTextsAndIsQuick(t *testing.T) {
	word := func(seed uint64, letters string) string {
		r, b := rand.New(rand.NewPCG(seed, 1)), strings.Builder{}
		for range MaxTextRunes / 2 {
			b.WriteByte(letters[r.IntN(len(letters))])
		}
		return b.String()
	}
	base, ours, cur := []Run{{T: word(1, "abcdefgh  ")}}, []Run{{T: word(2, "abcdefgh  ") + "ONE"}}, []Run{{T: word(3, "abcdefgh  ") + "TWO"}}
	left, start := mergeSteps, time.Now()
	got := PlainText(mergeRuns(base, ours, cur, &left))
	if !strings.Contains(got, ours[0].T) || !strings.Contains(got, cur[0].T) {
		t.Fatal("a text is lost")
	}
	if left != 0 {
		t.Fatalf("left = %d", left)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
}

func mergeThenStamp(t *testing.T, a live.Author, base, ours, cur string) (string, error) {
	t.Helper()
	left := mergeSteps
	merged, err := Merge("runs", json.RawMessage(base), json.RawMessage(ours), json.RawMessage(cur), &left)
	if err != nil {
		return "", err
	}
	block := func(runs json.RawMessage) map[string]json.RawMessage {
		return map[string]json.RawMessage{"at": json.RawMessage(`"a0"`), "type": json.RawMessage(`"paragraph"`), "runs": runs}
	}
	out, err := Stamp(a, patchOp("b1"), block(json.RawMessage(cur)), block(merged), sgNow)
	if err != nil {
		return "", err
	}
	return string(out["runs"]), nil
}

func TestASuggestersEditSurvivesOtherPeoplesChanges(t *testing.T) {
	for name, c := range map[string][4]string{
		"an editor typed elsewhere": {`[{"t":"một hai"}]`, `[{"t":"một "},{"t":"hai","s":"s1","k":"-"},{"t":"ba","s":"s1","k":"+"}]`, `[{"t":"Số một hai"}]`,
			`[{"t":"Số một "},{"t":"hai","s":"s1","k":"-","u":7,"n":"An","w":1766000000},{"t":"ba","s":"s1","k":"+","u":7,"n":"An","w":1766000000}]`},
		"the word was deleted": {`[{"t":"một hai"}]`, `[{"t":"một "},{"t":"hai","s":"s1","k":"-"},{"t":"ba","s":"s1","k":"+"}]`, `[{"t":"một "}]`,
			`[{"t":"một "},{"t":"ba","s":"s1","k":"+","u":7,"n":"An","w":1766000000}]`},
		"another person suggested the same": {`[{"t":"hai"}]`, `[{"t":"hai","s":"s1","k":"-"}]`, `[{"t":"hai","s":"s9","k":"-","u":8,"n":"Bình","w":5}]`,
			`[{"t":"hai","s":"s9","k":"-","u":8,"n":"Bình","w":5}]`},
		"the suggestion was accepted while it grew": {`[{"t":"a"},{"t":"b","s":"s1","k":"+"}]`, `[{"t":"a"},{"t":"bc","s":"s1","k":"+"}]`, `[{"t":"ab"}]`,
			`[{"t":"ab"},{"t":"c","s":"s1","k":"+","u":7,"n":"An","w":1766000000}]`},
	} {
		got, err := mergeThenStamp(t, viewerAn, c[0], c[1], c[2])
		if err != nil || compact(t, json.RawMessage(got)) != compact(t, json.RawMessage(c[3])) {
			t.Errorf("%s: %v\n got %s\nwant %s", name, err, got, c[3])
		}
	}
}

func TestALyingBaseChangesNothingASuggesterMayNot(t *testing.T) {
	cur := `[{"t":"lương 10"},{"t":" triệu","s":"s9","k":"+","u":8,"n":"Bình","w":5}]`
	for name, c := range map[string][2]string{
		"insert plain text":             {`[]`, `[{"t":"99"}]`},
		"delete text":                   {cur, `[{"t":"lương "}]`},
		"replace all":                   {cur, `[{"t":"khác"}]`},
		"bold":                          {`[{"t":"lương 10"}]`, `[{"t":"lương 10","b":1}]`},
		"accept another's":              {cur, `[{"t":"lương 10 triệu"}]`},
		"write under another's id":      {`[{"t":"lương 10"}]`, `[{"t":"lương 10"},{"t":"0","s":"s9","k":"+","u":8,"n":"Bình"}]`},
		"extend another's":              {cur, `[{"t":"lương 10"},{"t":" triệu đô","s":"s9","k":"+","u":8,"n":"Bình"}]`},
		"claim the text was a deletion": {`[{"t":"lương 10","s":"s1","k":"-","u":7}]`, `[]`},
		"claim another's was one's own": {`[{"t":"lương 10"},{"t":" triệu","s":"s1","k":"+","u":7}]`, `[{"t":"lương 10"}]`},
	} {
		if got, err := mergeThenStamp(t, viewerAn, c[0], c[1], cur); err == nil && got != cur {
			t.Errorf("%s: %s", name, got)
		}
	}
	got, err := mergeThenStamp(t, viewerAn, `[{"t":"lương 10"}]`, `[{"t":"lương 10"},{"t":"!","s":"n1","k":"+","u":8,"n":"Bình","w":1}]`, cur)
	if err != nil || !strings.Contains(got, `"n":"An"`) || strings.Count(got, `"n":"Bình"`) != 1 {
		t.Errorf("a forged author stands: %s %v", got, err)
	}
}

package form

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"teampages/internal/live"
)

type fixtureField struct {
	ID string `json:"id"`
	Field
}

func TestShownFollowsTheSharedFixture(t *testing.T) {
	raw, err := os.ReadFile("../../runtimes/testdata/form_conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var groups []struct {
		Name   string
		Files  *bool
		Fields []fixtureField
		Always []string
		Cases  []struct {
			Name    string
			Answers map[string]json.RawMessage
			Shown   []string
		}
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		var fields []Field
		for _, f := range g.Fields {
			f.Field.ID = f.ID
			fields = append(fields, f.Field)
		}
		for _, c := range g.Cases {
			var got []string
			for _, f := range Shown(fields, c.Answers, g.Files == nil || *g.Files) {
				if !slices.Contains(g.Always, f.ID) {
					got = append(got, f.ID)
				}
			}
			want := slices.Clone(c.Shown)
			if !slices.Equal(got, want) {
				t.Errorf("%s / %s: shown %v, want %v", g.Name, c.Name, got, want)
			}
		}
	}
}

func TestValidateConditionsPagesAndFileKinds(t *testing.T) {
	good := []string{
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"set"}]}}`,
		`{"at":"a0","type":"heading","label":"x","show":{"any":1,"if":[{"q":"f1","op":"is","v":"A"},{"q":"f1","op":"gt","v":0}]}}`,
		`{"at":"a0","type":"heading","label":"x","page":1}`,
		`{"at":"a0","type":"file","label":"x","required":1,"kinds":["pdf","image"]}`,
		`{"at":"a0","type":"file","label":"x"}`,
	}
	bad := []string{
		`{"at":"a0","type":"text","label":"x","show":{"if":[]}}`,
		`{"at":"a0","type":"text","label":"x","show":[]}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"set"}],"more":1}}`,
		`{"at":"a0","type":"text","label":"x","show":{"any":2,"if":[{"q":"f1","op":"set"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"like","v":"A"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"set","v":"A"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"is"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"is","v":" "}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"is","v":["A"]}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"f1","op":"is","v":"` + strings.Repeat("x", 201) + `"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[{"q":"","op":"set"}]}}`,
		`{"at":"a0","type":"text","label":"x","show":{"if":[` + strings.TrimSuffix(strings.Repeat(`{"q":"f1","op":"set"},`, 6), ",") + `]}}`,
		`{"at":"a0","type":"text","label":"x","page":1}`,
		`{"at":"a0","type":"heading","label":"x","page":1,"show":{"if":[{"q":"f1","op":"set"}]}}`,
		`{"at":"a0","type":"text","label":"x","kinds":["pdf"]}`,
		`{"at":"a0","type":"file","label":"x","kinds":[]}`,
		`{"at":"a0","type":"file","label":"x","kinds":["exe"]}`,
		`{"at":"a0","type":"file","label":"x","kinds":["pdf","pdf"]}`,
	}
	for _, s := range good {
		if err := Validate("fields", "f9", object(t, s)); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range bad {
		if Validate("fields", "f9", object(t, s)) == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if err := Validate("settings", "form", object(t, `{"files":1}`)); err != nil {
		t.Error(err)
	}
	if OwnerOnly([]live.Op{{Op: "patch", Coll: "settings", ID: "form", Fields: object(t, `{"files":1}`)}}) == nil {
		t.Error("an editor may open file questions to strangers")
	}
}

func object(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAnswersTakeFileListsAndRefuseWhatAnOldTabSends(t *testing.T) {
	id := strings.Repeat("ab", 16)
	fields := []Field{{ID: "cv", Type: "file", Required: 1}}
	cells, err := Answers(fields, map[string]json.RawMessage{"cv": json.RawMessage(`["` + id + `"]`)})
	if got, _ := cells["cv"].([]string); err != nil || !slices.Equal(got, []string{id}) {
		t.Fatalf("cells = %v, %v", cells, err)
	}
	six := `["` + strings.Join([]string{id, "00" + id[2:], "11" + id[2:], "22" + id[2:], "33" + id[2:], "44" + id[2:]}, `","`) + `"]`
	for raw, want := range map[string]string{`"cv.pdf"`: "tải lại trang", `["../x"]`: "tải lại trang", six: "Tối đa 5 tệp",
		`["` + id + `","` + id + `"]`: "tải lại trang", `[]`: "bắt buộc", `null`: "bắt buộc"} {
		_, err := Answers(fields, map[string]json.RawMessage{"cv": json.RawMessage(raw)})
		bad, _ := err.(*AnswerError)
		if bad == nil || !strings.Contains(bad.Fields["cv"], want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
}

func TestAnEmptyAnswerIsNoneHoweverItIsWritten(t *testing.T) {
	kinds := map[string][]string{
		"text": {`" \u0020\t"`, ` "" `, ` null `}, "longtext": {`"\n"`}, "number": {` null`, `""`}, "rating": {"null\n"},
		"date": {`" "`}, "choice": {`"\u0020"`}, "multi": {`[ ]`, "[\n]", `[]`}, "file": {`[ ]`, "[\t]", `null `},
	}
	for kind, empties := range kinds {
		src := Field{ID: "q", Type: kind, Label: "Q", Required: 1, Options: []string{"A"}}
		next := Field{ID: "n", Type: "text", Show: &Show{If: []Cond{{Q: "q", Op: OpSet}}}}
		for _, raw := range empties {
			sent := map[string]json.RawMessage{"q": json.RawMessage(raw)}
			if cells, err := Answers([]Field{src}, sent); err == nil {
				t.Errorf("%s %q passes a required question: %v", kind, raw, cells)
			}
			if got := Shown([]Field{src, next}, sent, true); len(got) != 1 {
				t.Errorf("%s %q counts as answered", kind, raw)
			}
			src := src
			src.Required = 0
			if cells, err := Answers([]Field{src}, sent); err != nil || len(cells) != 0 {
				t.Errorf("%s %q left empty = %v, %v", kind, raw, cells, err)
			}
		}
	}
}

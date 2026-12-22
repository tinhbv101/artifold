package doc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"teampages/internal/live"
)

func para(at, text string) string {
	return `{"at":"` + at + `","type":"paragraph","runs":[{"t":"` + text + `"}]}`
}

func opSummary(t *testing.T, ops []live.Op) []string {
	t.Helper()
	var out []string
	for _, o := range ops {
		switch o.Op {
		case "delete":
			out = append(out, "delete "+o.ID)
		case "set":
			var b Block
			if err := json.Unmarshal(o.Data, &b); err != nil {
				t.Fatal(err)
			}
			if err := Validate("blocks", o.ID, obj(t, string(o.Data))); err != nil {
				t.Fatalf("set %s invalid: %v", o.ID, err)
			}
			out = append(out, "set "+o.ID+" "+b.At+" "+PlainText(b.Runs))
		default:
			out = append(out, o.Op+" "+o.ID+" "+string(o.Fields["at"]))
		}
	}
	slices.Sort(out)
	return out
}

func mustMerge(t *testing.T, base, ours, theirs []live.Record, picks map[string]live.DraftPick) live.DraftMerge {
	t.Helper()
	m, err := MergeDraft(base, ours, theirs, picks)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMergeFastForward(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai"))}
	ours := []live.Record{blk("b1", para("a0", "MỘT")), blk("b2", para("a1", "hai"))}
	m := mustMerge(t, base, ours, base, nil)
	if got := opSummary(t, m.Ops); !slices.Equal(got, []string{"set b1 a0 MỘT"}) || len(m.Conflicts) > 0 {
		t.Fatalf("ops = %v conflicts = %+v", got, m.Conflicts)
	}
}

func TestMergeKeepsDocOnlyChanges(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai"))}
	ours := []live.Record{blk("b1", para("a0", "MỘT")), blk("b2", para("a1", "hai"))}
	theirs := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "HAI")), blk("b3", para("a2", "ba"))}
	m := mustMerge(t, base, ours, theirs, nil)
	if got := opSummary(t, m.Ops); !slices.Equal(got, []string{"set b1 a0 MỘT"}) || len(m.Conflicts) > 0 {
		t.Fatalf("ops = %v conflicts = %+v", got, m.Conflicts)
	}
}

func TestMergeBothChangedNeedsPick(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một"))}
	ours := []live.Record{blk("b1", para("a0", "nháp"))}
	theirs := []live.Record{blk("b1", para("a0", "chung"))}
	m := mustMerge(t, base, ours, theirs, nil)
	if len(m.Ops) != 0 || len(m.Conflicts) != 1 {
		t.Fatalf("ops = %v conflicts = %+v", opSummary(t, m.Ops), m.Conflicts)
	}
	c := m.Conflicts[0]
	if c.ID != "b1" || c.Kind != "edit" || c.Base != "một" || c.Ours != "nháp" || c.Theirs != "chung" {
		t.Fatalf("conflict = %+v", c)
	}
	if got := opSummary(t, mustMerge(t, base, ours, theirs, map[string]live.DraftPick{"b1": {Pick: "ours"}}).Ops); !slices.Equal(got, []string{"set b1 a0 nháp"}) {
		t.Fatalf("ours ops = %v", got)
	}
	if m := mustMerge(t, base, ours, theirs, map[string]live.DraftPick{"b1": {Pick: "theirs"}}); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("theirs = %+v", m)
	}
	text := "gộp lại"
	if got := opSummary(t, mustMerge(t, base, ours, theirs, map[string]live.DraftPick{"b1": {Text: &text}}).Ops); !slices.Equal(got, []string{"set b1 a0 gộp lại"}) {
		t.Fatalf("text ops = %v", got)
	}
	if m := mustMerge(t, base, ours, theirs, map[string]live.DraftPick{"b1": {Pick: "bogus"}}); len(m.Conflicts) != 1 {
		t.Fatalf("bogus pick resolved: %+v", m)
	}
}

func TestMergeSameChangeOnBothSidesIsNoConflict(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một"))}
	both := []live.Record{blk("b1", para("a0", "hai"))}
	if m := mustMerge(t, base, both, both, nil); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("m = %+v", m)
	}
}

func TestMergeInsertDeleteReorderInDraft(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai")), blk("b3", para("a2", "ba"))}
	ours := []live.Record{blk("b3", para("Zz", "ba")), blk("b1", para("a0", "một")), blk("n1", para("a0V", "mới"))}
	theirs := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai")), blk("b3", para("a2", "ba"))}
	got := opSummary(t, mustMerge(t, base, ours, theirs, nil).Ops)
	want := []string{"delete b2", "patch b3 \"Zz\"", "set n1 a0V mới"}
	if !slices.Equal(got, want) {
		t.Fatalf("ops = %v, want %v", got, want)
	}
}

func TestMergeInsertDeleteReorderInDoc(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai")), blk("b3", para("a2", "ba"))}
	theirs := []live.Record{blk("b3", para("Zz", "ba")), blk("b1", para("a0", "một")), blk("x1", para("a0V", "của họ"))}
	if m := mustMerge(t, base, base, theirs, nil); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("m = %v %+v", opSummary(t, m.Ops), m.Conflicts)
	}
}

func TestMergeMoveAndEditOnDifferentSides(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một"))}
	ours := []live.Record{blk("b1", para("a5", "một"))}
	theirs := []live.Record{blk("b1", para("a0", "MỘT"))}
	if got := opSummary(t, mustMerge(t, base, ours, theirs, nil).Ops); !slices.Equal(got, []string{`patch b1 "a5"`}) {
		t.Fatalf("ops = %v", got)
	}
	ours = []live.Record{blk("b1", para("a0", "nháp"))}
	theirs = []live.Record{blk("b1", para("a7", "một"))}
	if got := opSummary(t, mustMerge(t, base, ours, theirs, nil).Ops); !slices.Equal(got, []string{"set b1 a7 nháp"}) {
		t.Fatalf("ops = %v", got)
	}
	ours = []live.Record{blk("b1", para("a5", "một"))}
	theirs = []live.Record{blk("b1", para("a7", "một"))}
	if m := mustMerge(t, base, ours, theirs, nil); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("both moved: doc order wins, got %v", opSummary(t, m.Ops))
	}
}

func TestMergeDeleteVersusEdit(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một"))}
	edited := []live.Record{blk("b1", para("a0", "sửa"))}
	m := mustMerge(t, base, nil, edited, nil)
	if len(m.Ops) != 0 || len(m.Conflicts) != 1 || m.Conflicts[0].Kind != "deleted_in_draft" || m.Conflicts[0].Theirs != "sửa" {
		t.Fatalf("deleted in draft: %+v", m)
	}
	if got := opSummary(t, mustMerge(t, base, nil, edited, map[string]live.DraftPick{"b1": {Pick: "ours"}}).Ops); !slices.Equal(got, []string{"delete b1"}) {
		t.Fatalf("ours ops = %v", got)
	}
	m = mustMerge(t, base, edited, nil, nil)
	if len(m.Ops) != 0 || len(m.Conflicts) != 1 || m.Conflicts[0].Kind != "deleted_in_doc" || m.Conflicts[0].Ours != "sửa" {
		t.Fatalf("deleted in doc: %+v", m)
	}
	if got := opSummary(t, mustMerge(t, base, edited, nil, map[string]live.DraftPick{"b1": {Pick: "ours"}}).Ops); !slices.Equal(got, []string{"set b1 a0 sửa"}) {
		t.Fatalf("restore ops = %v", got)
	}
	if m := mustMerge(t, base, base, nil, nil); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("unchanged in draft, deleted in doc: %+v", m)
	}
	if m := mustMerge(t, base, nil, nil, nil); len(m.Ops) != 0 || len(m.Conflicts) != 0 {
		t.Fatalf("deleted on both: %+v", m)
	}
}

func TestMergeSameNewIDOnBothSidesKeepsBoth(t *testing.T) {
	ours := []live.Record{blk("n1", para("a0", "nháp"))}
	theirs := []live.Record{blk("n1", para("a1", "chung"))}
	m := mustMerge(t, nil, ours, theirs, nil)
	if len(m.Ops) != 1 || m.Ops[0].ID == "n1" || !strings.HasPrefix(m.Ops[0].ID, "n1") || len(m.Conflicts) != 0 {
		t.Fatalf("m = %+v", m)
	}
}

func TestMergeSuggestionRuns(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một")), blk("b2", para("a1", "hai"))}
	sugg := func(at, text string) string {
		return `{"at":"` + at + `","type":"paragraph","runs":[{"t":"` + text + `"},{"t":" thêm","s":"s1","k":"+","u":7,"n":"An","w":5}]}`
	}
	theirs := []live.Record{blk("b1", sugg("a0", "một")), blk("b2", sugg("a1", "hai"))}
	ours := []live.Record{blk("b1", para("a0", "MỘT")), blk("b2", para("a1", "hai"))}
	m := mustMerge(t, base, ours, theirs, nil)
	if got := opSummary(t, m.Ops); !slices.Equal(got, []string{"set b1 a0 MỘT"}) || len(m.Conflicts) != 0 {
		t.Fatalf("ops = %v conflicts = %+v", got, m.Conflicts)
	}
	if !slices.Equal(m.Dropped, []string{"b1"}) {
		t.Fatalf("dropped = %v", m.Dropped)
	}
}

func TestDraftCleanSettlesSuggestionsAndCheckRefusesThem(t *testing.T) {
	r := blk("b1", `{"at":"a0","type":"paragraph","runs":[{"t":"giữ"},{"t":" bỏ","s":"s1","k":"+","u":7},{"t":" còn","s":"s2","k":"-","u":7}]}`)
	var b Block
	if err := json.Unmarshal(Kind.Draft.Clean(r).Data, &b); err != nil {
		t.Fatal(err)
	}
	if PlainText(b.Runs) != "giữ còn" || slices.ContainsFunc(b.Runs, func(x Run) bool { return x.S != "" }) {
		t.Fatalf("clean runs = %+v", b.Runs)
	}
	if Kind.Draft.Check(obj(t, string(r.Data))) == nil {
		t.Fatal("suggestion runs accepted in a draft")
	}
	if err := Kind.Draft.Check(obj(t, para("a0", "x"))); err != nil {
		t.Fatal(err)
	}
}

func TestMergeDraftDeleteDropsPendingSuggestions(t *testing.T) {
	base := []live.Record{blk("b1", para("a0", "một"))}
	theirs := []live.Record{blk("b1", `{"at":"a0","type":"paragraph","runs":[{"t":"một"},{"t":" thêm","s":"s1","k":"+","u":7,"n":"An","w":5}]}`)}
	m := mustMerge(t, base, nil, theirs, nil)
	if got := opSummary(t, m.Ops); !slices.Equal(got, []string{"delete b1"}) || !slices.Equal(m.Dropped, []string{"b1"}) {
		t.Fatalf("ops = %v dropped = %v", got, m.Dropped)
	}
}

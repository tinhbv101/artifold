package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

func block(at, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"at": at, "type": "paragraph", "runs": []any{map[string]any{"t": text}}})
	return b
}

func opsOf(t *testing.T, s string) []live.Op {
	t.Helper()
	var ops []live.Op
	if err := json.Unmarshal([]byte(s), &ops); err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return ops
}

// docPage opens a page with the blocks b1, b2… holding texts.
func docPage(t *testing.T, texts ...string) (docEnv, func(uid int64, ops string) (live.Result, error), func() string) {
	t.Helper()
	e := newDocEnv(t)
	blocks := map[string]json.RawMessage{}
	for i, s := range texts {
		blocks[fmt.Sprint("b", i+1)] = block(fmt.Sprint("a", i+1), s)
	}
	e.page(t, "p1", blocks)
	apply := func(uid int64, ops string) (live.Result, error) {
		return e.s.ApplyAs(context.Background(), "p1", live.Author{ID: uid, Name: "N"}, opsOf(t, ops), doc.Kind)
	}
	return e, apply, func() string {
		_, recs, err := e.s.Snapshot(context.Background(), "p1")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range doc.Load(recs).Blocks() {
			line := b.ID + ":"
			for _, r := range b.Runs {
				line += r.K + r.T
			}
			for _, row := range b.Rows {
				for _, c := range row {
					line += "[" + doc.PlainText(c) + "]"
				}
			}
			out = append(out, line)
		}
		return strings.Join(out, "|")
	}
}

const (
	splitB1 = `{"op":"split","coll":"blocks","id":"b1","to":"%s","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"một hai"}]},"op_id":"%s","seen":1}`
	joinB2  = `{"op":"join","coll":"blocks","id":"b2","to":"b1","op_id":"%s","seen":1}`
)

func TestEditsReachTextThatMoved(t *testing.T) {
	patch := func(id, base, now, opID string, seen int) string {
		return fmt.Sprintf(`[{"op":"patch","coll":"blocks","id":%q,"fields":{"runs":[{"t":%q}]},"base":{"runs":[{"t":%q}]},"op_id":%q,"seen":%d}]`, id, now, base, opID, seen)
	}
	del := func(id, base, opID string) string {
		return fmt.Sprintf(`[{"op":"delete","coll":"blocks","id":%q,"base":{"runs":[{"t":%q}]},"op_id":%q,"seen":1}]`, id, base, opID)
	}
	one := func(op string, a ...any) string { return "[" + fmt.Sprintf(op, a...) + "]" }
	for name, c := range map[string]struct {
		texts []string
		steps []string
		want  string
	}{
		"both split at one place":               {[]string{"một hai", "ba"}, []string{one(splitB1, "n1", "x.1"), one(splitB1, "n2", "y.1")}, "b1:một |n2:|n1:hai|b2:ba"},
		"both join the same two":                {[]string{"một ", "hai"}, []string{one(joinB2, "x.1"), one(joinB2, "y.1")}, "b1:một hai"},
		"a word retyped in the part split off":  {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"), patch("b1", "một hai", "một chín", "y.1", 1)}, "b1:một |n1:chín"},
		"typing at both ends of a split block":  {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"), patch("b1", "một hai", "mộtA hai ba", "y.1", 1)}, "b1:mộtA |n1:hai ba"},
		"typing in a block joined to another":   {[]string{"một ", "hai"}, []string{one(joinB2, "x.1"), patch("b2", "hai", "hai ba", "y.1", 1)}, "b1:một hai ba"},
		"a delete of a block joined to another": {[]string{"một ", "hai"}, []string{one(joinB2, "x.1"), del("b2", "hai", "y.1")}, "b1:một "},
		"a delete of a block that was split":    {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"), del("b1", "một hai", "y.1")}, ""},
		"an edit of a block that was split and then deleted": {[]string{"một hai ba"}, []string{
			`[{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"một hai ba"}]},"op_id":"x.1","seen":1}]`,
			patch("b1", "một hai ba", "một hai bốn", "y.1", 1), `[{"op":"delete","coll":"blocks","id":"b1"}]`,
			patch("b1", "một hai ba", "một ba", "y.2", 1)}, "n1:bốn"},
		"an edit made after the own split follows the join of someone else": {[]string{"hai hai"}, []string{
			`[{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"hai hai"}]},"op_id":"x.1","seen":1}]`,
			`[{"op":"join","coll":"blocks","id":"n1","to":"b1","op_id":"y.1","seen":2}]`, patch("n1", "hai", "ba", "x.2", 1)}, "b1:hai ba"},
		"a join of the own split goes to the block before it": {[]string{"một hai ba"}, []string{
			`[{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":8,"base":{"runs":[{"t":"một hai ba"}]},"op_id":"x.1","seen":1}]`,
			`[{"op":"split","coll":"blocks","id":"b1","to":"n2","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"một hai ba"}]},"op_id":"y.1","seen":1}]`,
			`[{"op":"patch","coll":"blocks","id":"n1","fields":{"at":"a5"}}]`, `[{"op":"join","coll":"blocks","id":"n2","to":"b1","op_id":"y.2","seen":1}]`}, "b1:một hai |n1:ba"},
		"a split taken back by a join leaves later edits in place": {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"),
			`[{"op":"join","coll":"blocks","id":"n1","to":"b1","op_id":"x.2","seen":2}]`, patch("b1", "một hai", "một hai ba", "y.1", 1)}, "b1:một hai ba"},
		"a block joined, put back and deleted for good leads nowhere": {[]string{"một ", "hai"}, []string{one(joinB2, "x.1"),
			`[{"op":"set","coll":"blocks","id":"b2","data":{"at":"a2","type":"paragraph"}}]`, `[{"op":"delete","coll":"blocks","id":"b2"}]`,
			patch("b2", "hai", "hai ba", "y.1", 1)}, "b1:một hai"},
		"the same within one batch": {[]string{"một ", "hai"}, []string{"[" + fmt.Sprintf(joinB2, "x.1") +
			`,{"op":"set","coll":"blocks","id":"b2","data":{"at":"a2","type":"paragraph"}},{"op":"delete","coll":"blocks","id":"b2"}]`,
			patch("b2", "hai", "hai ba", "y.1", 1)}, "b1:một hai"},
		"an edit made after the split stays in its block": {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"), patch("b1", "một ", "một hai", "y.1", 2)}, "b1:một hai|n1:hai"},
		"a claimed future seq follows nothing":            {[]string{"một hai"}, []string{one(splitB1, "n1", "x.1"), patch("b1", "một hai", "một chín", "y.1", 1<<40)}, "b1:một chín|n1:hai"},
		"two undo a delete": {[]string{"một", "hai"}, []string{del("b2", "hai", "x.1"),
			`[{"op":"set","coll":"blocks","id":"b2","data":{"at":"a2","type":"paragraph","runs":[{"t":"hai"}]},"base":{"runs":null},"op_id":"x.2"}]`,
			`[{"op":"set","coll":"blocks","id":"b2","data":{"at":"a2","type":"paragraph","runs":[{"t":"hai"}]},"base":{"runs":null},"op_id":"y.2"}]`}, "b1:một|b2:hai"},
		"undo of a delete keeps what others typed there since": {[]string{"một"}, []string{
			`[{"op":"set","coll":"blocks","id":"b1","data":{"at":"a1","type":"paragraph","runs":[{"t":"cũ"}]},"base":{"runs":null},"op_id":"x.2"}]`}, "b1:cũ một"},
	} {
		_, apply, text := docPage(t, c.texts...)
		for i, s := range c.steps {
			if _, err := apply(int64(1+i%2), s); err != nil {
				t.Errorf("%s: step %d: %v", name, i, err)
			}
		}
		if got := text(); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

func TestTwoTabsOfOnePersonFollowEachOther(t *testing.T) {
	edit := `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"một chín"}]},"base":{"runs":[{"t":"một hai"}]},"op_id":"%s.2","seen":1}]`
	for tab, want := range map[string]string{"other": "b1:một |n1:chín", "same": "b1:một chín|n1:hai"} {
		_, apply, text := docPage(t, "một hai")
		for _, s := range []string{"[" + fmt.Sprintf(splitB1, "n1", "same.1") + "]", fmt.Sprintf(edit, tab)} {
			if _, err := apply(1, s); err != nil {
				t.Fatal(err)
			}
		}
		if got := text(); got != want {
			t.Errorf("%s tab: %s, want %s", tab, got, want)
		}
	}
}

func TestAMoveSucceedsOrFailsWhole(t *testing.T) {
	long := strings.Repeat("a", doc.MaxTextRunes-3)
	refusedID := func(err error) string {
		var r *live.RefusedError
		if !errors.As(err, &r) || len(r.IDs) != 1 {
			return fmt.Sprint(err)
		}
		return r.IDs[0]
	}
	_, apply, text := docPage(t, long, "hai ba", "bốn")
	was := text()
	if _, err := apply(1, "["+fmt.Sprintf(joinB2, "x.1")+"]"); refusedID(err) != "b2" {
		t.Errorf("a join past the limit: %v", err)
	}
	if _, err := apply(1, `[{"op":"split","coll":"blocks","id":"b3","to":"b1","data":{"type":"paragraph"},"offset":0,"base":{"runs":[{"t":"bốn"}]},"op_id":"x.2"}]`); err != nil {
		t.Errorf("a split into a block that exists: %v", err)
	}
	if got := text(); got != was {
		t.Errorf("text changed: %.40s", got)
	}
	if _, err := apply(1, "["+fmt.Sprintf(joinB2, "x.3")+"]"); err == nil || text() != was {
		t.Errorf("a refused join changed the page: %v", err)
	}
	_, apply, text = docPage(t, long, "ha")
	if _, err := apply(1, "["+fmt.Sprintf(joinB2, "x.1")+"]"); err != nil {
		t.Fatal(err)
	}
	if _, err := apply(2, `[{"op":"patch","coll":"blocks","id":"b2","fields":{"runs":[{"t":"ha ba bốn"}]},"base":{"runs":[{"t":"ha"}]},"op_id":"y.1","seen":1}]`); refusedID(err) != "b2" {
		t.Errorf("a followed edit past the limit names %v", err)
	}
	if got := text(); got != "b1:"+long+"ha" {
		t.Errorf("text = …%s", got[len(got)-9:])
	}
}

func TestASettledSuggestionIsNotSettledAgain(t *testing.T) {
	runs := `[{"t":"x "},{"t":"old","s":"s1","k":"-"},{"t":"new","s":"s1","k":"+"}]`
	settle := func(now, opID string) string {
		return `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"` + now + `"}]},"base":{"runs":` + runs + `},"settles":"s1","op_id":"` + opID + `","seen":2}]`
	}
	_, apply, text := docPage(t, "x")
	for _, s := range []string{`[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":` + runs + `}}]`, settle("x new", "x.1")} {
		if res, err := apply(1, s); err != nil || len(res.Skipped) > 0 {
			t.Fatal(res, err)
		}
	}
	res, err := apply(2, settle("x old", "y.1"))
	if err != nil || !slices.Equal(res.Skipped, []string{"b1"}) || !slices.Equal(res.SkippedOps, []string{"y.1"}) || text() != "b1:x new" {
		t.Fatalf("%s %+v %v", text(), res, err)
	}
}

func TestUndoOfATableDeleteOverTheTable(t *testing.T) {
	_, apply, text := docPage(t, "một")
	table := `{"op":"set","coll":"blocks","id":"t1","data":{"at":"a5","type":"table","rows":[[[{"t":"A"}],[{"t":"B"}]]]}%s}`
	for _, s := range []string{"[" + fmt.Sprintf(table, "") + "]", "[" + fmt.Sprintf(table, `,"base":{"rows":null},"op_id":"x.1"`) + "]"} {
		if _, err := apply(1, s); err != nil {
			t.Fatal(err)
		}
	}
	if got := text(); got != "b1:một|t1:[A][B]" {
		t.Fatal(got)
	}
}

func TestMovesAHostileClientMayNotMake(t *testing.T) {
	e, _, text := docPage(t, "một hai", "ba")
	if _, err := e.s.ApplyAs(context.Background(), "p1", live.Author{ID: 1}, opsOf(t, `[{"op":"set","coll":"blocks","id":"t1","data":{"at":"a5","type":"table","rows":[[[{"t":"A"}]]]}},{"op":"set","coll":"blocks","id":"b9","data":{"at":"a9","type":"paragraph","runs":[{"t":"kín","s":"s9","k":"+"}]}}]`), doc.Kind); err != nil {
		t.Fatal(err)
	}
	was := text()
	split := func(more string) string {
		return `{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"một hai"}]},"op_id":"x.1"` + more + `}`
	}
	viewer, editor := live.Author{ID: 2, ViewOnly: true}, live.Author{ID: 2}
	for name, c := range map[string]struct {
		by live.Author
		op string
	}{
		"a viewer's split":            {viewer, split("")},
		"a viewer's split of nothing": {viewer, split(`,"to":"b2","data":{},"offset":99,"base":{"runs":[]}`)},
		"a viewer's join":             {viewer, `{"op":"join","coll":"blocks","id":"b2","to":"b1","op_id":"x.1"}`},
		"a split that makes a table":  {editor, split(`,"data":{"type":"table","rows":[[[]]]}`)},
		"a split with a bad field":    {editor, split(`,"data":{"type":"paragraph","page":"x"}`)},
		"a split into itself":         {editor, split(`,"to":"b1"`)},
		"a split at a negative place": {editor, split(`,"offset":-1`)},
		"a split with no base":        {editor, split(`,"base":null`)},
		"a split with a bad base":     {editor, split(`,"base":{"runs":[{"t":5}]}`)},
		"a negative seq":              {editor, split(`,"seen":-1`)},
		"a join of a comment":         {editor, `{"op":"join","coll":"comments","id":"b2","to":"b1","op_id":"x.1"}`},
	} {
		if _, err := e.s.ApplyAs(context.Background(), "p1", c.by, opsOf(t, "["+c.op+"]"), doc.Kind); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, op := range map[string]string{
		"a join into a table":     `{"op":"join","coll":"blocks","id":"b2","to":"t1","op_id":"x.7"}`,
		"a join of a table":       `{"op":"join","coll":"blocks","id":"t1","to":"b1","op_id":"x.8"}`,
		"a split of nothing":      split(`,"id":"zz","op_id":"x.9"`),
		"a split into a table":    split(`,"to":"t1","op_id":"x.10"`),
		"a settle of no such one": `{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[]},"settles":"s1"}`,
	} {
		if res, err := e.s.ApplyAs(context.Background(), "p1", editor, opsOf(t, "["+op+"]"), doc.Kind); err != nil || len(res.Skipped) != 1 {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	if got := text(); got != was {
		t.Errorf("text = %s, was %s", got, was)
	}
}

func TestAnEndlessListOfMovesIsNotFollowed(t *testing.T) {
	e, apply, text := docPage(t, "một hai", "ba")
	for i := range 6 {
		var ops []string
		for j := range live.MaxOps / 2 {
			id := fmt.Sprintf("x%d_%d", i, j)
			ops = append(ops, `{"op":"split","coll":"blocks","id":"b1","to":"`+id+`","data":{"at":"a1V","type":"paragraph"},"offset":4,"base":{"runs":[{"t":"một hai"}]},"op_id":"`+id+`.a"}`,
				`{"op":"join","coll":"blocks","id":"`+id+`","to":"b1","op_id":"`+id+`.b"}`)
		}
		if _, err := apply(1, "["+strings.Join(ops, ",")+"]"); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if _, err := apply(2, `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"một chín"}]},"base":{"runs":[{"t":"một hai"}]},"op_id":"y.1","seen":1}]`); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second || text() != "b1:một chín|b2:ba" {
		t.Errorf("%s in %v", text(), d)
	}
	if _, err := e.s.PurgeOpIDs(context.Background(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM live_moves`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d moves left, %v", n, err)
	}
}

func TestADraftSplitsAndJoinsLikeThePage(t *testing.T) {
	e, _, _ := docPage(t, "một hai", "ba")
	recs, _ := json.Marshal([]live.Record{{Coll: "blocks", ID: "b1", Data: block("a1", "một hai")}, {Coll: "blocks", ID: "b2", Data: block("a2", "ba")}})
	if _, err := e.db.Exec(`INSERT INTO live_drafts (page_id, user_id, base_seq, base, records, created_at, used_at) VALUES ('p1', 1, 1, ?, ?, 0, 0)`, recs, recs); err != nil {
		t.Fatal(err)
	}
	write := func(ops string) (live.Result, error) {
		return e.s.WriteDraftAs(context.Background(), "p1", live.Author{ID: 1, Name: "N"}, opsOf(t, ops), doc.Kind)
	}
	res, err := write("[" + fmt.Sprintf(splitB1, "n1", "x.1") + "," + `{"op":"join","coll":"blocks","id":"b2","to":"n1","op_id":"x.2","seen":1,"apart":1},{"op":"join","coll":"blocks","id":"b2","to":"n1","op_id":"x.3"}]`)
	if err != nil || !slices.Equal(res.SkippedOps, []string{"x.3"}) || res.Seq != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := write(`[{"op":"split","coll":"blocks","id":"n1","to":"n2","data":{"type":"paragraph"},"offset":99,"base":{"runs":[{"t":"hai ba"}]},"op_id":"x.4"},{"op":"patch","coll":"blocks","id":"n2","fields":{"runs":[{"t":"đề xuất","s":"s1","k":"+"}]}}]`); err == nil {
		t.Error("a draft took a suggestion")
	}
	var raw string
	var recs2 []live.Record
	if err := e.db.QueryRow(`SELECT records FROM live_drafts`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &recs2); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range doc.Load(recs2).Blocks() {
		out = append(out, b.ID+":"+doc.PlainText(b.Runs))
	}
	if got := strings.Join(out, "|"); got != "b1:một |n1:hai ba" {
		t.Error(got)
	}
}

func TestAnEditLandsOnItsOwnOneOfTwoEqualWords(t *testing.T) {
	const (
		first, second = "Giá: 100. ", "Giá: 200. "
		join          = `[{"op":"join","coll":"blocks","id":"b2","to":"b1","op_id":"x.1","seen":1}]`
		split         = `[{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":%d,"base":{"runs":[{"t":"Giá: 100. Giá: 200. "}]},"op_id":"x.2","seen":%d}]`
	)
	edit := func(id, base, now string) string {
		return fmt.Sprintf(`[{"op":"patch","coll":"blocks","id":%q,"fields":{"runs":[{"t":%q}]},"base":{"runs":[{"t":%q}]},"op_id":"y.1","seen":1}]`, id, now, base)
	}
	for name, c := range map[string]struct {
		texts []string
		steps []string
		want  string
	}{
		"the second, joined to the first":        {[]string{first, second}, []string{join, edit("b2", second, "Phí: 200. ")}, "b1:Giá: 100. Phí: 200. "},
		"the first, with the second joined":      {[]string{first, second}, []string{join, edit("b1", first, "Phí: 100. ")}, "b1:Phí: 100. Giá: 200. "},
		"words typed at the end of the first":    {[]string{"Giá: ", "Giá: "}, []string{join, edit("b1", "Giá: ", "Giá: 5 ")}, "b1:Giá: 5 Giá: "},
		"the second, joined and split off again": {[]string{first, second}, []string{join, fmt.Sprintf(split, 10, 2), edit("b2", second, "Phí: 200. ")}, "b1:Giá: 100. |n1:Phí: 200. "},
		"the second, joined and split elsewhere": {[]string{first, second}, []string{join, fmt.Sprintf(split, 5, 2), edit("b2", second, "Phí: 200. ")}, "b1:Giá: |n1:100. Phí: 200. "},
		"a split of the second":                  {[]string{first, second}, []string{join, `[{"op":"split","coll":"blocks","id":"b2","to":"n2","data":{"at":"a3","type":"paragraph"},"offset":5,"base":{"runs":[{"t":"Giá: 200. "}]},"op_id":"y.1","seen":1}]`}, "b1:Giá: 100. Giá: |n2:200. "},
		"a delete of the second":                 {[]string{first, first}, []string{join, `[{"op":"delete","coll":"blocks","id":"b2","base":{"runs":[{"t":"Giá: 100. "}]},"op_id":"y.1","seen":1}]`}, "b1:Giá: 100. "},
		"the second, after an edit of the first": {[]string{first, second}, []string{join, `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"Mới. Giá: 150. Giá: 200. "}]},"base":{"runs":[{"t":"Giá: 100. Giá: 200. "}]},"op_id":"x.3","seen":2}]`, edit("b2", second, "Phí: 200. ")}, "b1:Mới. Giá: 150. Phí: 200. "},
	} {
		_, apply, text := docPage(t, c.texts...)
		for i, s := range c.steps {
			uid := int64(1)
			if i == len(c.steps)-1 {
				uid = 2
			}
			if res, err := apply(uid, s); err != nil || len(res.Skipped) > 0 {
				t.Errorf("%s: step %d: %v %v", name, i, res.Skipped, err)
			}
		}
		if got := text(); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

func TestAnEditThatCannotBeFollowedIsNamed(t *testing.T) {
	_, apply, text := docPage(t, "a b c d e f g h i k", "yên")
	for i := range 9 {
		s := fmt.Sprintf(`[{"op":"split","coll":"blocks","id":"b1","to":"n%d","data":{"at":"a1V","type":"paragraph"},"offset":%d,"base":{"runs":[{"t":%q}]},"op_id":"x.%d","seen":%d}]`,
			i, 18-2*i, "a b c d e f g h i k"[:19-2*i], i, i+1)
		if _, err := apply(1, s); err != nil {
			t.Fatal(err)
		}
	}
	res, err := apply(2, `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"a b c d e f g h i K"}]},"base":{"runs":[{"t":"a b c d e f g h i k"}]},"op_id":"y.1","seen":1},
		{"op":"patch","coll":"blocks","id":"b2","fields":{"runs":[{"t":"yên nhé"}]},"base":{"runs":[{"t":"yên"}]},"op_id":"y.2","seen":1}]`)
	if err != nil || !slices.Equal(res.Unfollowed, []string{"y.1"}) {
		t.Errorf("%+v %v", res.Unfollowed, err)
	}
	if got := text(); !strings.Contains(got, "K") || !strings.HasSuffix(got, "yên nhé") {
		t.Error(got)
	}
}

func TestMovesAreToldToTheBrowsers(t *testing.T) {
	e, apply, _ := docPage(t, "một ", "hai", "")
	told := func(res live.Result) string {
		b, _ := json.Marshal(res.Moves)
		return string(b)
	}
	res, err := apply(1, `[`+fmt.Sprintf(joinB2, "tab.3.x")+`,{"op":"join","coll":"blocks","id":"b3","to":"b1","op_id":"tab.4.x"}]`)
	want := `[{"op":"join","coll":"blocks","id":"b2","to":"b1","seq":2,"tab":"tab","num":3,"head":[{"t":"một "}],"tail":[{"t":"hai"}]},` +
		`{"op":"join","coll":"blocks","id":"b3","to":"b1","seq":2,"tab":"tab","num":4,"bare":true}]`
	if got := told(res); err != nil || got != want {
		t.Errorf("%v\n got %s\nwant %s", err, got, want)
	}
	later, err := e.s.MovesSince(context.Background(), "p1", 1, 2)
	if got := told(live.Result{Moves: later}); err != nil || got != strings.Split(want, `,{"op":"join","coll":"blocks","id":"b3"`)[0]+"]" {
		t.Errorf("since: %s %v", got, err)
	}
	for _, r := range [][2]int64{{2, 2}, {1, 1}} {
		if later, err := e.s.MovesSince(context.Background(), "p1", r[0], r[1]); err != nil || len(later) != 0 {
			t.Errorf("%v: %v %v", r, later, err)
		}
	}
}

func TestTheTextKeptWithAMoveIsBounded(t *testing.T) {
	long := strings.Repeat("ấ ", 1500)
	e, apply, _ := docPage(t, long, long)
	size := func() (n int) {
		if err := e.db.QueryRow(`SELECT coalesce(sum(length(CAST(head AS BLOB)) + length(CAST(tail AS BLOB))), 0) FROM live_moves`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := apply(1, "["+fmt.Sprintf(joinB2, "x.1")+"]"); err != nil {
		t.Fatal(err)
	}
	if n := size(); n == 0 || n > 5000 {
		t.Errorf("%d bytes for one join", n)
	}
	for i := range 3 {
		var ops []string
		for j := range live.MaxOps / 2 {
			ops = append(ops, fmt.Sprintf(`{"op":"split","coll":"blocks","id":"b1","to":"n%[1]d_%[2]d","data":{"at":"a1V","type":"paragraph"},"offset":2,"base":{"runs":[{"t":"ấ ấ"}]},"op_id":"s%[1]d.%[2]d"},{"op":"join","coll":"blocks","id":"n%[1]d_%[2]d","to":"b1","op_id":"j%[1]d.%[2]d"}`, i, j))
		}
		if _, err := apply(1, "["+strings.Join(ops, ",")+"]"); err != nil {
			t.Fatal(err)
		}
	}
	var kept int
	if err := e.db.QueryRow(`SELECT count(*) FROM live_moves WHERE head IS NOT NULL`).Scan(&kept); err != nil || kept > live.MaxOps {
		t.Errorf("%d moves keep their text, %v", kept, err)
	}
}

func movesLogged(t *testing.T, e docEnv) (n int) {
	t.Helper()
	if err := e.db.QueryRow(`SELECT count(*) FROM live_moves`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAMoveThatMovesNoTextLeadsNowhere(t *testing.T) {
	e, apply, text := docPage(t, "same words", "same words", "")
	for _, s := range []string{
		`[{"op":"split","coll":"blocks","id":"b2","to":"b1","data":{"type":"paragraph"},"offset":4,"base":{"runs":[{"t":"same words"}]},"op_id":"x.1"}]`,
		`[{"op":"split","coll":"blocks","id":"b2","to":"n1","data":{"type":"paragraph","at":"a2V"},"offset":99,"base":{"runs":[{"t":"same words"}]},"op_id":"x.2"}]`,
		`[{"op":"join","coll":"blocks","id":"b3","to":"b1","op_id":"x.3"}]`,
	} {
		if res, err := apply(1, s); err != nil || len(res.Skipped) > 0 {
			t.Fatal(s, res, err)
		}
	}
	if n := movesLogged(t, e); n != 0 {
		t.Errorf("%d moves logged", n)
	}
	if _, err := apply(2, `[{"op":"delete","coll":"blocks","id":"b2","base":{"runs":[{"t":"same words"}]},"seen":1,"op_id":"y.1"}]`); err != nil {
		t.Fatal(err)
	}
	if got := text(); got != "b1:same words|n1:" {
		t.Error(got)
	}
}

func TestASuggestionKeepsItsAuthorWhenItsTextMoves(t *testing.T) {
	e, _, text := docPage(t, "alpha beta", "end")
	editor, author := live.Author{ID: 1, Name: "Ed"}, live.Author{ID: 3, Name: "Wi", ViewOnly: true}
	run := func(by live.Author, ops string) {
		t.Helper()
		if _, err := e.s.ApplyAs(context.Background(), "p1", by, opsOf(t, ops), doc.Kind); err != nil {
			t.Fatal(err)
		}
	}
	signed := func(id string) {
		t.Helper()
		_, recs, err := e.s.Snapshot(context.Background(), "p1")
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range doc.Load(recs).Blocks() {
			for _, r := range b.Runs {
				if r.S == "w1" && b.ID == id && r.U == 3 && r.N == "Wi" {
					return
				}
			}
		}
		t.Errorf("no suggestion of its author in %s: %s", id, text())
	}
	run(author, `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"alpha beta"},{"t":" wi","s":"w1","k":"+"}]}}]`)
	run(editor, `[{"op":"split","coll":"blocks","id":"b1","to":"n1","data":{"at":"a1V","type":"paragraph"},"offset":6,"base":{"runs":[{"t":"alpha beta"},{"t":" wi","s":"w1","k":"+"}]},"op_id":"e.1","seen":2}]`)
	signed("n1")
	run(editor, `[{"op":"join","coll":"blocks","id":"n1","to":"b1","op_id":"e.2","seen":3}]`)
	signed("b1")
	run(author, `[{"op":"patch","coll":"blocks","id":"b1","fields":{"runs":[{"t":"alpha beta"}]}}]`)
	if got := text(); got != "b1:alpha beta|b2:end" {
		t.Error(got)
	}
}

func TestFollowingMovedTextStaysCheap(t *testing.T) {
	ctx := context.Background()
	quote := func(n int, text string) string {
		b, _ := json.Marshal(strings.Repeat(text, n/len(text)))
		return string(b)
	}
	for _, c := range []struct {
		name         string
		blocks, size int
		text         string
	}{{"small blocks", 8, 60, "ab "}, {"4 KB blocks", 8, 4000, "ab "}, {"full blocks", 8, doc.MaxTextRunes - 3500, "ab "}, {"too many blocks", 100, 4000, "ab "}} {
		for _, joined := range []bool{false, true} {
			e, _, _ := docPage(t, "one")
			run := func(ops []string) time.Duration {
				t.Helper()
				at := time.Now()
				if _, err := e.s.ApplyAs(ctx, "p1", live.Author{ID: 1}, opsOf(t, "["+strings.Join(ops, ",")+"]"), doc.Kind); err != nil {
					t.Errorf("%s: %v", c.name, err)
				}
				return time.Since(at)
			}
			var make, fill []string
			for i := range c.blocks {
				id := fmt.Sprint("c", i)
				fill = append(fill, fmt.Sprintf(`{"op":"patch","coll":"blocks","id":%q,"fields":{"runs":[{"t":%s}]}}`, id, quote(c.size, c.text)))
				if i > 0 {
					make = append(make, fmt.Sprintf(`{"op":"split","coll":"blocks","id":"c%d","to":%q,"data":{"type":"paragraph"},"offset":1,"base":{"runs":[{"t":%s}]},"op_id":"s.%d"}`, i-1, id, quote(c.blocks+1-i, "z"), i))
				}
			}
			run([]string{fmt.Sprintf(`{"op":"set","coll":"blocks","id":"c0","data":{"at":"a5","type":"paragraph","runs":[{"t":%s}]}}`, quote(c.blocks, "z"))})
			run(make)
			seen, target := 2, "c0"
			if joined {
				seen, target = 3, fmt.Sprint("c", c.blocks-1)
				var join []string
				for i := c.blocks - 1; i > 0; i-- {
					join = append(join, fmt.Sprintf(`{"op":"join","coll":"blocks","id":"c%d","to":"c%d","op_id":"j.%d"}`, i, i-1, i))
				}
				run(join)
				fill = fill[:1]
			}
			run(fill)
			for kind, op := range map[string]string{
				"patch":  `"op":"patch","id":"%s","fields":{"runs":[{"t":"zz q%d"}]}`,
				"split":  `"op":"split","id":"%s","to":"n%d","data":{"type":"paragraph"},"offset":1`,
				"delete": `"op":"delete","id":"%s","op_id":"%d"`,
				"undo":   `"op":"set","id":"%s","data":{"at":"a5","type":"paragraph","runs":[{"t":"undo %d"}]}`,
			} {
				batch := func(tab string, more string) (ops []string) {
					for i := range live.MaxOps {
						n := i
						if tab == "plain" {
							n += live.MaxOps
						}
						ops = append(ops, "{"+fmt.Sprintf(op, target, n)+fmt.Sprintf(`,"coll":"blocks","base":{"runs":%s},"op_id":"%s%s.%d"%s}`, map[bool]string{true: "null", false: `[{"t":"zz"}]`}[kind == "undo"], tab, kind, i, more))
					}
					return ops
				}
				followed, plain := run(batch("follow", fmt.Sprintf(`,"seen":%d`, seen))), run(batch("plain", ""))
				t.Logf("%s, joined %v: %d x %s %v, not followed %v", c.name, joined, live.MaxOps, kind, followed, plain)
				if followed > 500*time.Millisecond+3*plain {
					t.Errorf("following took %v, without it %v", followed, plain)
				}
			}
		}
	}
}

func TestJoinsMadeAgainUseUpTheDailyCount(t *testing.T) {
	e, apply, _ := docPage(t, "one ", "two", "")
	if _, err := apply(1, "["+fmt.Sprintf(joinB2, "x.1")+"]"); err != nil {
		t.Fatal(err)
	}
	e.s.SpendOpIDs("p1", 1, 150)
	for i := range 3 {
		var ops []string
		for j := range live.MaxOps {
			ops = append(ops, fmt.Sprintf(joinB2, fmt.Sprintf("x.%d", 2+i*live.MaxOps+j)))
		}
		if res, err := apply(1, "["+strings.Join(ops, ",")+"]"); err != nil || len(res.Applied) != 0 {
			t.Fatalf("%+v %v", res, err)
		}
	}
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM live_moves`).Scan(&n); err != nil || n != 201 {
		t.Errorf("%d moves kept, %v", n, err)
	}
}

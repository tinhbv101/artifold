package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test json %s: %v", s, err)
	}
	return m
}

const pageID = "0f8fad5b-d9cb-469f-a165-70867728950e"

func TestValidate(t *testing.T) {
	many := func(n int, f func(i int) string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = f(i)
		}
		return strings.Join(parts, ",")
	}
	cases := []struct {
		name, coll, data string
		ok               bool
	}{
		{"column", "columns", `{"at":"a0","title":"Cần làm","color":"blue"}`, true},
		{"column no title", "columns", `{"at":"a0","title":" "}`, false},
		{"column long title", "columns", `{"at":"a0","title":"` + strings.Repeat("x", MaxColumnRunes+1) + `"}`, false},
		{"column bad color", "columns", `{"at":"a0","title":"A","color":"#f00"}`, false},
		{"column done", "columns", `{"at":"a0","title":"A","done":1}`, true},
		{"column not done", "columns", `{"at":"a0","title":"Xong","done":0}`, true},
		{"column bad done", "columns", `{"at":"a0","title":"A","done":2}`, false},
		{"column bad key", "columns", `{"at":"a00","title":"A"}`, false},
		{"column extra", "columns", `{"at":"a0","title":"A","x":1}`, false},
		{"card", "cards", `{"column":"c1","at":"a0","title":"Viết báo cáo"}`, true},
		{"card full", "cards", `{"column":"c1","at":"a0","title":"Viết","desc":[{"t":"xem "},{"t":"đây","a":"https://example.test/a"}],"assignees":[3,4],"due":"2026-12-20","labels":["l1"],"checklist":[{"t":"Mục","done":1},{"t":"Khác"}],"links":[{"id":"` + pageID + `","title":"Kế hoạch"}]}`, true},
		{"card no column", "cards", `{"at":"a0","title":"A"}`, false},
		{"card empty title", "cards", `{"column":"c1","at":"a0","title":""}`, false},
		{"card long title", "cards", `{"column":"c1","at":"a0","title":"` + strings.Repeat("x", MaxTitleRunes+1) + `"}`, false},
		{"desc js link", "cards", `{"column":"c1","at":"a0","title":"A","desc":[{"t":"x","a":"javascript:alert(1)"}]}`, false},
		{"desc too long", "cards", `{"column":"c1","at":"a0","title":"A","desc":[{"t":"` + strings.Repeat("x", MaxDescRunes+1) + `"}]}`, false},
		{"assignee zero", "cards", `{"column":"c1","at":"a0","title":"A","assignees":[0]}`, false},
		{"assignee text", "cards", `{"column":"c1","at":"a0","title":"A","assignees":["an"]}`, false},
		{"assignee dup", "cards", `{"column":"c1","at":"a0","title":"A","assignees":[3,3]}`, false},
		{"assignees max", "cards", `{"column":"c1","at":"a0","title":"A","assignees":[` + many(MaxAssignees, func(i int) string { return fmt.Sprint(i + 1) }) + `]}`, true},
		{"assignees over", "cards", `{"column":"c1","at":"a0","title":"A","assignees":[` + many(MaxAssignees+1, func(i int) string { return fmt.Sprint(i + 1) }) + `]}`, false},
		{"due bad", "cards", `{"column":"c1","at":"a0","title":"A","due":"2026-13-01"}`, false},
		{"due time", "cards", `{"column":"c1","at":"a0","title":"A","due":"2026-12-01T10:00"}`, false},
		{"label bad id", "cards", `{"column":"c1","at":"a0","title":"A","labels":["a b"]}`, false},
		{"labels over", "cards", `{"column":"c1","at":"a0","title":"A","labels":[` + many(MaxCardLabels+1, func(i int) string { return fmt.Sprintf(`"l%d"`, i) }) + `]}`, false},
		{"check empty", "cards", `{"column":"c1","at":"a0","title":"A","checklist":[{"t":""}]}`, false},
		{"check done 2", "cards", `{"column":"c1","at":"a0","title":"A","checklist":[{"t":"x","done":2}]}`, false},
		{"check extra", "cards", `{"column":"c1","at":"a0","title":"A","checklist":[{"t":"x","by":1}]}`, false},
		{"checklist over", "cards", `{"column":"c1","at":"a0","title":"A","checklist":[` + many(MaxChecklist+1, func(int) string { return `{"t":"x"}` }) + `]}`, false},
		{"link not page", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"id":"../x","title":"A"}]}`, false},
		{"link no title", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"id":"` + pageID + `"}]}`, false},
		{"link pr", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://github.com/o/r/pull/12"},{"url":"https://git.example.test/g/sub/p/-/merge_requests/3"},{"id":"` + pageID + `","title":"A"}]}`, true},
		{"link http pr", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"http://github.com/o/r/pull/12"}]}`, false},
		{"link not pr", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://github.com/o/r/issues/12"}]}`, false},
		{"link url and id", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://github.com/o/r/pull/1","id":"` + pageID + `"}]}`, false},
		{"link pr other host", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://evil.example.test/a/pull/1"}]}`, false},
		{"link mr one segment", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://gitlab.com/a/-/merge_requests/1"}]}`, false},
		{"link pr deep", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://github.com/a/b/c/pull/1"}]}`, false},
		{"link dotdot", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://git.example.test/a/../b/-/merge_requests/1"}]}`, false},
		{"link userinfo", "cards", `{"column":"c1","at":"a0","title":"A","links":[{"url":"https://u@github.com/o/r/pull/1"}]}`, false},
		{"links over", "cards", `{"column":"c1","at":"a0","title":"A","links":[` + many(MaxLinks+1, func(int) string { return `{"id":"` + pageID + `","title":"A"}` }) + `]}`, false},
		{"card null", "cards", `{"column":"c1","at":"a0","title":"A","due":null}`, false},
		{"card extra", "cards", `{"column":"c1","at":"a0","title":"A","html":"<b>"}`, false},
		{"label", "labels", `{"name":"Gấp","color":"pink"}`, true},
		{"label no color", "labels", `{"name":"Gấp"}`, false},
		{"label long", "labels", `{"name":"` + strings.Repeat("x", MaxLabelRunes+1) + `","color":"pink"}`, false},
		{"comment", "comments", `{"card":"k1","text":"Xem @an","by":"An","uid":3,"at":5}`, true},
		{"reply", "comments", `{"card":"k1","parent":"m1","text":"Ok","by":"An","uid":3,"at":5}`, true},
		{"comment no card", "comments", `{"text":"x","by":"An","uid":3,"at":5}`, false},
		{"comment empty", "comments", `{"card":"k1","text":" ","by":"An","uid":3,"at":5}`, false},
		{"other coll", "blocks", `{}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, "x1", obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestStampComments(t *testing.T) {
	now := time.Unix(1765000000, 0)
	an := live.Author{ID: 3, Name: "An"}
	got, err := Stamp(an, live.Op{Op: "set", Coll: "comments", ID: "m1"}, nil, obj(t, `{"card":"k1","text":"Hi","by":"Giả","uid":99,"at":1}`), now)
	if err != nil || string(got["by"]) != `"An"` || string(got["uid"]) != "3" || string(got["at"]) != "1765000000" {
		t.Fatalf("stamped = %v, %v", got, err)
	}
	moved := obj(t, `{"card":"k2","text":"Hi","by":"An","uid":3,"at":1765000000}`)
	if _, err := Stamp(an, live.Op{Op: "patch", Coll: "comments", ID: "m1"}, got, moved, now); err == nil {
		t.Error("moving a comment to another card allowed")
	}
	other := live.Author{ID: 4, Name: "Bình"}
	if _, err := Stamp(other, live.Op{Op: "patch", Coll: "comments", ID: "m1"}, got, obj(t, `{"card":"k1","text":"Đổi","by":"An","uid":3,"at":1765000000}`), now); err == nil {
		t.Error("another member edited the comment")
	}
	card := obj(t, `{"column":"c1","at":"a0","title":"A"}`)
	if m, err := Stamp(other, live.Op{Op: "set", Coll: "cards", ID: "k1"}, nil, card, now); err != nil || len(m) != 3 {
		t.Errorf("cards pass through: %v, %v", m, err)
	}
}

func TestKindPrivacyAndMarker(t *testing.T) {
	if !slices.Equal(Kind.Private, []string{"comments"}) {
		t.Errorf("private = %v", Kind.Private)
	}
	if Kind.Name != "tasks" || Kind.Marker != "_rt/tasks@1.js" || Kind.SeedFile != "tasks.json" || Kind.Label != "Bảng việc" {
		t.Errorf("kind = %+v", Kind)
	}
	if Kind.Guard == nil || Kind.Text == nil || Kind.Stamp == nil || Kind.ParseSeed == nil {
		t.Error("kind hooks missing")
	}
	markers := live.Markers([]live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, Kind})
	shell := `<script src="_rt/live@1.js"></script><script src="_rt/tasks-edit@1.js"></script><script src="_rt/tasks@1.js"></script>`
	if got := pages.LiveKind([]pages.File{{Path: "index.html", Data: []byte(shell)}}, markers); got != "tasks" {
		t.Errorf("LiveKind = %q", got)
	}
}

func TestGuardChecksOnlyAssigneeChanges(t *testing.T) {
	viewers := map[int64]bool{3: true, 4: true}
	var asked []int64
	canView := func(uid int64) (bool, error) {
		asked = append(asked, uid)
		return viewers[uid], nil
	}
	ok := []live.Op{
		{Op: "set", Coll: "cards", ID: "k1", Data: json.RawMessage(`{"column":"c1","at":"a0","title":"A","assignees":[3,4]}`)},
		{Op: "patch", Coll: "cards", ID: "k2", Fields: map[string]json.RawMessage{"title": json.RawMessage(`"B"`)}},
		{Op: "patch", Coll: "cards", ID: "k3", Fields: map[string]json.RawMessage{"assignees": json.RawMessage(`null`)}},
		{Op: "set", Coll: "comments", ID: "m1", Data: json.RawMessage(`{"card":"k1","text":"x","assignees":[9]}`)},
	}
	if err := Guard(ok, canView); err != nil || !slices.Equal(asked, []int64{3, 4}) {
		t.Fatalf("guard = %v, asked %v", err, asked)
	}
	bad := []live.Op{{Op: "patch", Coll: "cards", ID: "k2", Fields: map[string]json.RawMessage{"assignees": json.RawMessage(`[3,9]`)}}}
	var refused *live.RefusedError
	if err := Guard(bad, canView); !errors.As(err, &refused) || refused.IDs[0] != "k2" {
		t.Fatalf("stranger = %v", err)
	}
	boom := errors.New("db down")
	if err := Guard(ok[:1], func(int64) (bool, error) { return false, boom }); !errors.Is(err, boom) {
		t.Errorf("db error = %v", err)
	}
}

func rec(coll, id, data string) live.Record {
	return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func TestLoadOrdersColumnsAndCards(t *testing.T) {
	b := Load([]live.Record{
		rec("columns", "c2", `{"at":"a1","title":"Xong"}`),
		rec("columns", "c1", `{"at":"a0","title":"Cần làm"}`),
		rec("cards", "k2", `{"column":"c1","at":"a1","title":"Hai"}`),
		rec("cards", "k1", `{"column":"c1","at":"a0","title":"Một"}`),
		rec("cards", "k3", `{"column":"gone","at":"a0","title":"Mồ côi"}`),
		rec("cards", "k4", `{"column":"c2","at":"a0","title":"Bốn"}`),
		{Coll: "cards", ID: "k5", Deleted: true},
		rec("labels", "l1", `{"name":"Gấp","color":"pink"}`),
	})
	var got []string
	for _, c := range b.Columns() {
		got = append(got, c.ID+":")
		for _, k := range b.Cards(c.ID) {
			got = append(got, k.ID)
		}
	}
	if strings.Join(got, ",") != "c1:,k1,k3,k2,c2:,k4" {
		t.Errorf("order = %v", got)
	}
	if l, ok := b.Label("l1"); !ok || l.Name != "Gấp" {
		t.Errorf("label = %+v", l)
	}
}

func TestText(t *testing.T) {
	recs := []live.Record{
		rec("columns", "c1", `{"at":"a0","title":"Cần làm"}`),
		rec("cards", "k1", `{"column":"c1","at":"a0","title":"Viết báo cáo","desc":[{"t":"quý "},{"t":"bốn","b":1}],"checklist":[{"t":"Số liệu"}]}`),
		rec("comments", "m1", `{"card":"k1","text":"Góp ý","uid":3,"at":2}`),
		rec("comments", "m2", `{"card":"k1","text":"Đã gỡ","uid":3,"at":2,"gone":1}`),
	}
	if got, want := Text(recs), "Cần làm Viết báo cáo quý bốn Số liệu Góp ý"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

func TestParseSeed(t *testing.T) {
	ops, err := ParseSeed(nil)
	if err != nil || len(ops) != 3 {
		t.Fatalf("default seed = %v, %v", ops, err)
	}
	ops, err = ParseSeed([]byte(`{"columns":[{"title":"Cần làm"},{"title":"Xong","color":"green"}],"labels":[{"name":"Gấp","color":"pink"}],
		"cards":[{"column":0,"title":"Một","desc":"Xem **kỹ**","labels":["Gấp"],"checklist":["a","b"],"due":"2026-12-24"},{"column":1,"title":"Hai"},{"column":0,"title":"Ba"}]}`))
	if err != nil || len(ops) != 6 {
		t.Fatalf("seed = %v, %v", ops, err)
	}
	for _, o := range ops {
		if err := Validate(o.Coll, o.ID, obj(t, string(o.Data))); err != nil {
			t.Errorf("seed %s %s: %v", o.Coll, o.ID, err)
		}
	}
	b := Load(opsRecords(ops))
	cols := b.Columns()
	first := b.Cards(cols[0].ID)
	if len(cols) != 2 || len(first) != 2 || first[0].Title != "Một" || first[1].Title != "Ba" || len(first[0].Labels) != 1 || first[0].Desc[1].B != 1 {
		t.Errorf("seed board = %+v / %+v", cols, first)
	}
	if _, err := ParseSeed([]byte(`{bad`)); err != nil {
		t.Errorf("broken seed should fall back: %v", err)
	}
}

func opsRecords(ops []live.Op) []live.Record {
	out := make([]live.Record, len(ops))
	for i, o := range ops {
		out[i] = live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data, Seq: int64(i + 1)}
	}
	return out
}

func TestDueCards(t *testing.T) {
	recs := []live.Record{
		rec("columns", "c1", `{"at":"a0","title":"Cần làm"}`),
		rec("cards", "k1", `{"column":"c1","at":"a0","title":"Mai","due":"2026-12-20","assignees":[3,4]}`),
		rec("cards", "k2", `{"column":"c1","at":"a1","title":"Không ai","due":"2026-12-20"}`),
		rec("cards", "k3", `{"column":"c1","at":"a2","title":"Tuần sau","due":"2026-12-27","assignees":[3]}`),
		rec("cards", "k4", `{"column":"c1","at":"a3","title":"Hôm qua","due":"2026-12-18","assignees":[3]}`),
	}
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)
	got := DueSoon(recs, now)
	if len(got) != 1 || got[0].Card != "k1" || got[0].Due != "2026-12-20" || !slices.Equal(got[0].Assignees, []int64{3, 4}) {
		t.Errorf("due = %+v", got)
	}
}

func TestDoneColumnsGetNoReminders(t *testing.T) {
	recs := []live.Record{
		rec("columns", "c1", `{"at":"a0","title":"Cần làm"}`),
		rec("columns", "c2", `{"at":"a1","title":" xong "}`),
		rec("columns", "c3", `{"at":"a2","title":"Đã giao","done":1}`),
		rec("columns", "c4", `{"at":"a3","title":"Xong","done":0}`),
		rec("cards", "k1", `{"column":"c1","at":"a0","title":"Mở","due":"2026-12-20","assignees":[3]}`),
		rec("cards", "k2", `{"column":"c2","at":"a0","title":"Xong mặc định","due":"2026-12-20","assignees":[3]}`),
		rec("cards", "k3", `{"column":"c3","at":"a0","title":"Cột xong","due":"2026-12-20","assignees":[3]}`),
		rec("cards", "k4", `{"column":"c4","at":"a0","title":"Bỏ đánh dấu","due":"2026-12-20","assignees":[3]}`),
	}
	got := DueSoon(recs, time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local))
	var ids []string
	for _, d := range got {
		ids = append(ids, d.Card)
	}
	if !slices.Equal(ids, []string{"k1", "k4"}) {
		t.Fatalf("reminded %v", ids)
	}
	b := Load(recs)
	for _, c := range b.Columns() {
		if want := c.ID == "c2" || c.ID == "c3"; c.IsDone() != want {
			t.Errorf("%s done = %v", c.ID, c.IsDone())
		}
	}
	ops, err := ParseSeed(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ops[2].Data), `"done":1`) {
		t.Errorf("default Xong column is not marked done: %s", ops[2].Data)
	}
}

func TestAssigned(t *testing.T) {
	recs := []live.Record{
		rec("cards", "k1", `{"column":"c1","at":"a0","title":"A","assignees":[3,4]}`),
		rec("cards", "k2", `{"column":"c1","at":"a1","title":"B"}`),
		{Coll: "cards", ID: "k3", Deleted: true},
	}
	got := Assigned(recs)
	if len(got) != 3 || !slices.Equal(got["k1"], []int64{3, 4}) || got["k2"] != nil || got["k3"] != nil {
		t.Errorf("assigned = %v", got)
	}
	if _, ok := got["k3"]; !ok {
		t.Error("deleted card missing")
	}
}

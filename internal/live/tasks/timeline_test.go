package tasks

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"teampages/internal/live"
)

func TestValidateTimelineFields(t *testing.T) {
	base := `"column":"c1","at":"a0","title":"A"`
	many := make([]string, MaxDeps+1)
	for i := range many {
		many[i] = fmt.Sprintf(`"d%d"`, i)
	}
	cases := []struct {
		name, data string
		ok         bool
	}{
		{"start", `"start":"2026-12-01","due":"2026-12-05"`, true},
		{"start only", `"start":"2026-12-01"`, true},
		{"start same day", `"start":"2026-12-05","due":"2026-12-05"`, true},
		{"start after due", `"start":"2026-12-06","due":"2026-12-05"`, false},
		{"start bad", `"start":"2026-12-1"`, false},
		{"deps", `"deps":["k2","k3"]`, true},
		{"deps self", `"deps":["k1"]`, false},
		{"deps dup", `"deps":["k2","k2"]`, false},
		{"deps bad id", `"deps":["a b"]`, false},
		{"deps empty", `"deps":[]`, false},
		{"deps over", `"deps":[` + strings.Join(many, ",") + `]`, false},
		{"milestone", `"milestone":1`, true},
		{"milestone 2", `"milestone":2`, false},
		{"recur daily", `"recur":{"every":"daily","interval":2}`, true},
		{"recur weekly day", `"recur":{"every":"weekly","interval":1,"weekday":7}`, true},
		{"recur monthly day", `"recur":{"every":"monthly","interval":1,"day":31}`, true},
		{"recur yearly", `"recur":{"every":"yearly","interval":1}`, false},
		{"recur interval 0", `"recur":{"every":"daily","interval":0}`, false},
		{"recur interval big", `"recur":{"every":"daily","interval":1000}`, false},
		{"recur weekday on daily", `"recur":{"every":"daily","interval":1,"weekday":2}`, false},
		{"recur weekday 8", `"recur":{"every":"weekly","interval":1,"weekday":8}`, false},
		{"recur day on weekly", `"recur":{"every":"weekly","interval":1,"day":3}`, false},
		{"recur day 32", `"recur":{"every":"monthly","interval":1,"day":32}`, false},
		{"recur extra", `"recur":{"every":"daily","interval":1,"x":1}`, false},
		{"recur not object", `"recur":"daily"`, false},
		{"from", `"from":"k0"`, true},
		{"from bad", `"from":"a b"`, false},
	}
	for _, c := range cases {
		err := Validate("cards", "k1", obj(t, `{`+base+`,`+c.data+`}`))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func checkWith(recs []live.Record) func(coll string) ([]live.Record, error) {
	return func(coll string) ([]live.Record, error) {
		var out []live.Record
		for _, r := range recs {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}
}

func depsPatch(id, deps string) live.Op {
	return live.Op{Op: "patch", Coll: "cards", ID: id, Fields: map[string]json.RawMessage{"deps": json.RawMessage(deps)}}
}

func TestCheckRefusesUnknownDepsAndCycles(t *testing.T) {
	recs := []live.Record{
		rec("cards", "a", `{"column":"c1","at":"a0","title":"A"}`),
		rec("cards", "b", `{"column":"c1","at":"a1","title":"B","deps":["a"]}`),
		rec("cards", "c", `{"column":"c1","at":"a2","title":"C","deps":["b","gone"]}`),
	}
	if err := CheckDeps(func(string) ([]live.Record, error) { t.Fatal("read without a deps write"); return nil, nil },
		[]live.Op{{Op: "patch", Coll: "cards", ID: "c", Fields: map[string]json.RawMessage{"title": json.RawMessage(`"x"`)}}}); err != nil {
		t.Errorf("title patch: %v", err)
	}
	withDeps := func(id, deps string) []live.Record {
		out := make([]live.Record, len(recs))
		for i, r := range recs {
			out[i] = r
			if r.ID == id {
				var m map[string]json.RawMessage
				_ = json.Unmarshal(r.Data, &m)
				m["deps"] = json.RawMessage(deps)
				out[i].Data, _ = json.Marshal(m)
			}
		}
		return out
	}
	if err := CheckDeps(checkWith(withDeps("b", `["a","zzz"]`)), []live.Op{depsPatch("b", `["a","zzz"]`)}); err == nil {
		t.Error("unknown dependency accepted")
	}
	if err := CheckDeps(checkWith(withDeps("a", `["c"]`)), []live.Op{depsPatch("a", `["c"]`)}); err == nil || !strings.Contains(err.Error(), "vòng") {
		t.Errorf("cycle a→c→b→a: %v", err)
	}
	if err := CheckDeps(checkWith(withDeps("a", `[]`)), []live.Op{depsPatch("b", `["a"]`)}); err != nil {
		t.Errorf("acyclic with a dangling dep elsewhere: %v", err)
	}
	restored := live.Op{Op: "set", Coll: "cards", ID: "c", Data: recs[2].Data}
	if err := CheckDeps(checkWith(recs), []live.Op{restored}); err != nil {
		t.Errorf("a restored card keeping a dangling dep was refused: %v", err)
	}
	cyclic := live.Op{Op: "set", Coll: "cards", ID: "a", Data: json.RawMessage(`{"column":"c1","at":"a0","title":"A","deps":["c"]}`)}
	if err := CheckDeps(checkWith(withDeps("a", `["c"]`)), []live.Op{cyclic}); err == nil {
		t.Error("a set closing a cycle was accepted")
	}
	set := live.Op{Op: "set", Coll: "cards", ID: "d", Data: json.RawMessage(`{"column":"c1","at":"a3","title":"D","deps":["c"]}`)}
	if err := CheckDeps(checkWith(append(recs, rec("cards", "d", string(set.Data)))), []live.Op{set}); err != nil {
		t.Errorf("new card depending on c: %v", err)
	}
}

type recurCase struct {
	Base     string `json:"base"`
	Every    string `json:"every"`
	Interval int    `json:"interval"`
	Weekday  int    `json:"weekday"`
	Day      int    `json:"day"`
	Anchor   int    `json:"anchor"`
	Want     string `json:"want"`
}

func TestNextDateMatchesSharedCases(t *testing.T) {
	b, err := os.ReadFile("../../runtimes/testdata/recur_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []recurCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		got, err := NextDate(c.Base, Recur{Every: c.Every, Interval: c.Interval, Weekday: c.Weekday, Day: c.Day, Anchor: c.Anchor})
		if err != nil || got != c.Want {
			t.Errorf("%+v: got %q, %v", c, got, err)
		}
	}
}

func applyOps(recs []live.Record, ops []live.Op) []live.Record {
	out := append([]live.Record(nil), recs...)
	for _, o := range ops {
		i := -1
		for j, r := range out {
			if r.Coll == o.Coll && r.ID == o.ID {
				i = j
			}
		}
		switch o.Op {
		case "set":
			if i < 0 {
				out = append(out, live.Record{Coll: o.Coll, ID: o.ID})
				i = len(out) - 1
			}
			out[i].Data = o.Data
		case "patch":
			var m map[string]json.RawMessage
			_ = json.Unmarshal(out[i].Data, &m)
			for k, v := range o.Fields {
				if string(v) == "null" {
					delete(m, k)
				} else {
					m[k] = v
				}
			}
			out[i].Data, _ = json.Marshal(m)
		}
	}
	return out
}

func TestRecurOpsCreatesNextOccurrenceOnce(t *testing.T) {
	recs := []live.Record{
		rec("columns", "todo", `{"at":"a0","title":"Cần làm"}`),
		rec("columns", "done", `{"at":"a1","title":"Xong"}`),
		rec("cards", "k0", `{"column":"todo","at":"a0","title":"Khác"}`),
		rec("cards", "k1", `{"column":"done","at":"a0","title":"Họp tuần","start":"2026-01-29","due":"2026-01-31","assignees":[3],"checklist":[{"t":"Ghi chép","done":1}],"deps":["k0"],"milestone":1,"recur":{"every":"monthly","interval":1}}`),
		rec("cards", "k2", `{"column":"todo","at":"a1","title":"Chưa xong","due":"2026-01-31","recur":{"every":"daily","interval":1}}`),
	}
	n := 0
	ids := func() string { n++; return fmt.Sprintf("r%d", n) }
	ops, err := RecurOps(recs, ids, "2026-02-01", anyone)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 2 || ops[0].Op != "set" || ops[0].ID != "r1" || ops[1].Op != "patch" || ops[1].ID != "k1" {
		t.Fatalf("ops = %+v", ops)
	}
	for _, o := range ops {
		if o.Op == "set" {
			var m map[string]json.RawMessage
			_ = json.Unmarshal(o.Data, &m)
			if err := Validate(o.Coll, o.ID, m); err != nil {
				t.Errorf("new card invalid: %v", err)
			}
		}
	}
	after := applyOps(recs, ops)
	b := Load(after)
	todo := b.Cards("todo")
	next := todo[len(todo)-1]
	if next.ID != "r1" || next.Start != "2026-02-26" || next.Due != "2026-02-28" || next.From != "k1" || next.Recur == nil || next.Recur.Every != "monthly" ||
		next.Milestone != 1 || len(next.Deps) != 0 || next.Checklist[0].Done != 0 || next.Assignees[0] != 3 {
		t.Errorf("next = %+v", next)
	}
	if done := b.Cards("done"); done[0].Recur != nil {
		t.Errorf("completed card still recurs: %+v", done[0])
	}
	again, err := RecurOps(after, ids, "2026-02-01", anyone)
	if err != nil || len(again) != 0 {
		t.Errorf("second run = %+v, %v", again, err)
	}
}

func TestRecurOpsNeedsAnOpenColumnAndDefaultsToToday(t *testing.T) {
	onlyDone := []live.Record{
		rec("columns", "done", `{"at":"a0","title":"Xong"}`),
		rec("cards", "k1", `{"column":"done","at":"a0","title":"A","recur":{"every":"daily","interval":1}}`),
	}
	if ops, err := RecurOps(onlyDone, func() string { return "x" }, "2026-02-01", anyone); err != nil || len(ops) != 0 {
		t.Errorf("no open column: %+v, %v", ops, err)
	}
	undated := append([]live.Record{rec("columns", "todo", `{"at":"a1","title":"Cần làm","done":0}`)}, onlyDone...)
	ops, err := RecurOps(undated, func() string { return "x" }, "2026-02-01", anyone)
	if err != nil || len(ops) != 2 {
		t.Fatalf("ops = %+v, %v", ops, err)
	}
	next := Load(applyOps(undated, ops)).Cards("todo")[0]
	if next.Due != "2026-02-02" || next.Start != "" {
		t.Errorf("undated next = %+v", next)
	}
}

func anyone(int64) bool { return true }

func TestRepeatedCardDropsPeopleWhoCannotViewTheBoard(t *testing.T) {
	recs := []live.Record{
		rec("columns", "todo", `{"at":"a0","title":"Cần làm"}`),
		rec("columns", "done", `{"at":"a1","title":"Xong"}`),
		rec("cards", "k1", `{"column":"done","at":"a0","title":"Họp","assignees":[3,4],"recur":{"every":"daily","interval":1}}`),
		rec("cards", "k2", `{"column":"done","at":"a1","title":"Gọi","assignees":[4],"recur":{"every":"daily","interval":1}}`),
	}
	n := 0
	ops, err := RecurOps(recs, func() string { n++; return fmt.Sprintf("r%d", n) }, "2026-02-01", func(uid int64) bool { return uid != 4 })
	if err != nil {
		t.Fatal(err)
	}
	todo := Load(applyOps(recs, ops)).Cards("todo")
	if len(todo) != 2 || !slices.Equal(todo[0].Assignees, []int64{3}) || len(todo[1].Assignees) != 0 {
		t.Fatalf("next cards = %+v", todo)
	}
	for _, o := range ops {
		var m map[string]json.RawMessage
		if o.Op == "set" && (json.Unmarshal(o.Data, &m) != nil || Validate(o.Coll, o.ID, m) != nil) {
			t.Errorf("invalid next card %s", o.Data)
		}
	}
}

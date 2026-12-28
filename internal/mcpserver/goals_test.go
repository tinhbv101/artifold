package mcpserver

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/goals"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestMCP_Goals(t *testing.T) {
	e := newEnv(t)
	ann, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	p, err := e.pages.Create(context.Background(), ann, "Lương kín", []pages.File{{Path: "index.html", Data: []byte(`<script src="` + sheet.Kind.Marker + `"></script>`)}, {Path: sheet.Kind.SeedFile, Data: []byte(`[{"set":"B2","input":40}]`)}})
	if err != nil {
		t.Fatal(err)
	}
	title, owner, name, target, value := "Bán hàng", "b@example.com", "Doanh thu", 100.0, 20.0
	var out goals.ListJSON
	mustCall(t, a, "goal_write", GoalWriteIn{Action: "add", Body: goals.Body{Title: &title, Owner: &owner}, Results: []goals.ResultBody{{Title: &name, Target: &target, Value: &value}}}, &out)
	if len(out.Items) != 1 || *out.Items[0].Progress != 20 || out.Items[0].OwnerEmail != owner {
		t.Fatalf("added = %+v", out)
	}
	id, kr := out.Items[0].ID, out.Items[0].Results[0].ID
	boss := ann
	boss.IsAdmin = true
	ws, err := e.pages.CreateWorkspace(context.Background(), boss, "Kín")
	if err == nil {
		err = e.pages.AddWorkspaceMember(context.Background(), boss, ws.ID, ann.ID, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	mustCall(t, a, "goal_write", GoalWriteIn{Action: "add", Body: goals.Body{Title: &title, WorkspaceID: &ws.ID}, Results: []goals.ResultBody{{Title: &name, Target: &target}}}, &out)
	private := out.Items[0].ID
	bind := GoalWriteIn{Action: "bind", ID: id, ResultID: kr, Source: &goals.Source{Page: p.ID, Cell: "B2"}}
	asked := call(t, a, "goal_write", bind, nil)
	hash := regexp.MustCompile(`confirm: "([0-9a-f]+)"`).FindStringSubmatch(asked)
	if hash == nil || !strings.Contains(asked, "needs confirm") || !strings.Contains(asked, "Lương kín") {
		t.Fatalf("asked = %q", asked)
	}
	bind.Confirm = hash[1]
	mustCall(t, a, "goal_write", bind, &out)
	if r := out.Items[0].Results[0]; *r.Value != 40 || r.Source == nil || len(r.Points) != 1 {
		t.Fatalf("bound = %+v", r)
	}
	for _, in := range []GoalsIn{{}, {ID: id}, {Mine: true}} {
		out = goals.ListJSON{}
		mustCall(t, b, "goals", in, &out)
		raw, _ := json.Marshal(out)
		if len(out.Items) != 1 || *out.Items[0].Results[0].Value != 40 || strings.Contains(string(raw), p.ID) || strings.Contains(string(raw), "Lương kín") {
			t.Errorf("%+v for someone who cannot open the source = %s", in, raw)
		}
	}
	if msg := call(t, b, "goal_write", bind, nil); msg == "" || strings.Contains(msg, "Lương kín") || strings.Contains(msg, "internal error") {
		t.Errorf("someone else uses the answer: %q", msg)
	}
	if msg := call(t, c, "goal_write", GoalWriteIn{Action: "check_in", ID: id, Status: "on_track"}, nil); !strings.Contains(msg, "in charge") {
		t.Errorf("a reader checks in: %q", msg)
	}
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "check_in", ID: id, Status: "at_risk", CheckInNote: "chậm"}, &out)
	if g := out.Items[0]; g.Status != "at_risk" || len(g.CheckIns) != 1 || g.CheckIns[0].Note != "chậm" {
		t.Errorf("checked in = %+v", g)
	}
	other := "Khách"
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "add_result", ID: id, Result: &goals.ResultBody{Title: &other, Target: &target}}, &out)
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "edit_result", ID: id, ResultID: out.Items[0].Results[1].ID, Result: &goals.ResultBody{Value: &value}}, &out)
	if *out.Items[0].Results[1].Progress != 20 {
		t.Errorf("typed = %+v", out.Items[0].Results[1])
	}
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "unbind", ID: id, ResultID: kr}, &out)
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "delete_result", ID: id, ResultID: kr}, &out)
	if len(out.Items[0].Results) != 1 || out.Items[0].Results[0].Title != other {
		t.Errorf("left = %+v", out.Items[0].Results)
	}
	on := true
	out = goals.ListJSON{}
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "remind", Remind: &on}, &out)
	if !out.Reminder {
		t.Errorf("reminder = %+v", out)
	}
	out = goals.ListJSON{}
	mustCall(t, b, "goals", GoalsIn{ID: id}, &out)
	if !out.Reminder {
		t.Error("one goal is read without the reminder that is on")
	}
	hidden, none := call(t, c, "goal_write", GoalWriteIn{Action: "delete", ID: private}, nil), call(t, c, "goal_write", GoalWriteIn{Action: "delete", ID: "NOPE"}, nil)
	if hidden == "" || hidden != none {
		t.Errorf("a hidden goal (%q) differs from none (%q)", hidden, none)
	}
	if hidden, none := call(t, c, "goals", GoalsIn{ID: private}, nil), call(t, c, "goals", GoalsIn{ID: "NOPE"}, nil); hidden == "" || hidden != none {
		t.Errorf("a hidden goal (%q) differs from none (%q)", hidden, none)
	}
	for _, in := range []GoalWriteIn{{}, {Action: "x"}, {Action: "remind"}, {Action: "bind", ID: id, ResultID: kr}, {Action: "add_result", ID: id}, {Action: "edit_result", ID: id, ResultID: kr}} {
		if msg := call(t, b, "goal_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "goals", GoalsIn{ID: id}, &goals.ListJSON{})
	if msg := call(t, read, "goal_write", GoalWriteIn{Action: "delete", ID: id}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key writes: %q", msg)
	}
	out = goals.ListJSON{}
	mustCall(t, a, "goal_write", GoalWriteIn{Action: "delete", ID: id}, &out)
	if len(out.Items) != 0 {
		t.Errorf("after deleting = %+v", out)
	}
	if hidden := call(t, a, "goals", GoalsIn{ID: id}, nil); !strings.Contains(hidden, "not found") {
		t.Errorf("a deleted goal: %q", hidden)
	}
}

func TestMCP_AClosedGoal(t *testing.T) {
	e := newEnv(t)
	ann, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	p, err := e.pages.Create(context.Background(), ann, "Lương kín", []pages.File{{Path: "index.html", Data: []byte(`<script src="` + sheet.Kind.Marker + `"></script>`)}, {Path: sheet.Kind.SeedFile, Data: []byte(`[{"set":"B2","input":40}]`)}})
	if err != nil {
		t.Fatal(err)
	}
	title, owner, name, target, value := "Bán hàng", "b@example.com", "Doanh thu", 100.0, 9.0
	var out goals.ListJSON
	mustCall(t, a, "goal_write", GoalWriteIn{Action: "add", Body: goals.Body{Title: &title, Owner: &owner}, Results: []goals.ResultBody{{Title: &name, Target: &target}, {Title: &name, Target: &target}}}, &out)
	id, kr, typed := out.Items[0].ID, out.Items[0].Results[0].ID, out.Items[0].Results[1].ID
	confirm := func(msg string) string {
		t.Helper()
		m := regexp.MustCompile(`confirm: "([0-9a-f]+)"`).FindStringSubmatch(msg)
		if m == nil {
			t.Fatalf("not asked: %q", msg)
		}
		return m[1]
	}
	bind := GoalWriteIn{Action: "bind", ID: id, ResultID: kr, Source: &goals.Source{Page: p.ID, Cell: "B2"}}
	asked := call(t, a, "goal_write", bind, nil)
	if !strings.Contains(asked, "Trang tính 1") {
		t.Errorf("the tab is not named: %q", asked)
	}
	bind.Confirm = confirm(asked)
	mustCall(t, a, "goal_write", bind, &out)
	if _, err := e.db.Exec(`UPDATE goals SET quarter = '2025-Q1'; UPDATE goal_results SET kept = 1 WHERE bound = 1`); err != nil {
		t.Fatal(err)
	}
	if err := e.pages.Delete(context.Background(), ann, p.ID); err != nil {
		t.Fatal(err)
	}
	out = goals.ListJSON{}
	mustCall(t, b, "goals", GoalsIn{ID: id}, &out)
	if r := out.Items[0].Results[0]; r.Value == nil || *r.Value != 40 || !r.Kept || r.CanUnbind {
		t.Errorf("closed = %+v", r)
	}
	for _, s := range []*mcp.ClientSession{a, b} {
		if msg := call(t, s, "goal_write", GoalWriteIn{Action: "unbind", ID: id, ResultID: kr}, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("a frozen number is let go: %q", msg)
		}
	}
	if msg := call(t, b, "goal_write", GoalWriteIn{Action: "reopen", ID: id}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("the person in charge opens it: %q", msg)
	}
	open := GoalWriteIn{Action: "reopen", ID: id}
	open.Confirm = confirm(call(t, a, "goal_write", open, nil))
	out = goals.ListJSON{}
	mustCall(t, a, "goal_write", open, &out)
	if g := out.Items[0]; g.Closed || g.ReopenedUntil == "" {
		t.Errorf("opened = %+v", g)
	}
	mustCall(t, b, "goal_write", GoalWriteIn{Action: "edit_result", ID: id, ResultID: typed, Result: &goals.ResultBody{Value: &value}}, &out)
}

package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/pages"
	"teampages/internal/paths"
)

func TestMCP_ReadingPaths(t *testing.T) {
	e := newEnv(t)
	owner, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	var open, shut PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Trang mở", Files: site("x")}, &open)
	mustCall(t, a, "publish", PublishIn{Title: "Trang kín", Files: site("x")}, &shut)
	if err := e.pages.SetShare(context.Background(), owner, open.ID, "b@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	title, renamed := "Người mới", "Tuần đầu"
	var out PathsOut
	mustCall(t, a, "path_write", PathWriteIn{Action: "add", Body: paths.Body{Title: &title, Steps: []paths.StepInput{{PageID: open.ID}, {PageID: shut.ID}}}}, &out)
	if len(out.Items) != 1 || len(out.Items[0].Steps) != 2 {
		t.Fatalf("added = %+v", out)
	}
	id, first, second := out.Items[0].ID, out.Items[0].Steps[0].ID, out.Items[0].Steps[1].ID
	to := paths.AssignBody{People: []string{"b@example.com"}}
	out = PathsOut{}
	mustCall(t, a, "path_write", PathWriteIn{Action: "assign", ID: id, Assign: &to}, &out)
	if out.Assigned == nil || out.Assigned.Done || len(out.Assigned.Blocked) != 1 || len(out.Items[0].People) != 0 {
		t.Fatalf("asked = %+v", out)
	}
	to.Confirm = true
	out = PathsOut{}
	mustCall(t, a, "path_write", PathWriteIn{Action: "assign", ID: id, Assign: &to}, &out)
	if out.Assigned == nil || !out.Assigned.Done || len(out.Items[0].People) != 1 {
		t.Fatalf("assigned = %+v", out)
	}
	for _, in := range []PathsIn{{ID: id}, {}} {
		var raw map[string]any
		mustCall(t, b, "paths", in, &raw)
		if text := strings.ToLower(toJSON(t, raw)); strings.Contains(text, "kín") || strings.Contains(text, shut.ID) {
			t.Errorf("tells of a closed page: %s", text)
		}
	}
	var work map[string]any
	mustCall(t, b, "my_work", MyWorkIn{}, &work)
	if text := toJSON(t, work); !strings.Contains(text, id) || strings.Contains(text, "kín") {
		t.Errorf("my work = %s", text)
	}
	if msg := call(t, b, "path_write", PathWriteIn{Action: "read", ID: id, StepID: second}, nil); !strings.Contains(msg, "mở được") {
		t.Errorf("reading a closed step = %q", msg)
	}
	out = PathsOut{}
	mustCall(t, b, "path_write", PathWriteIn{Action: "read", ID: id, StepID: first}, &out)
	if out.Items[0].Done != 1 || out.Items[0].Total != 1 {
		t.Errorf("read = %+v", out)
	}
	mustCall(t, b, "path_write", PathWriteIn{Action: "unread", ID: id, StepID: first}, nil)
	for _, in := range []PathWriteIn{{Action: "edit", ID: id, Body: paths.Body{Title: &renamed}}, {Action: "assign", ID: id, Assign: &to}, {Action: "unassign", ID: id, Email: "b@example.com"},
		{Action: "lead", ID: id, Leads: []string{"c@example.com"}}, {Action: "delete", ID: id}} {
		if msg := call(t, c, "path_write", in, nil); !strings.Contains(msg, "forbidden") || strings.Contains(msg, "page") {
			t.Errorf("%s by someone else = %q", in.Action, msg)
		}
	}
	for _, in := range []PathWriteIn{{}, {Action: "nope"}, {Action: "assign", ID: id}, {Action: "edit", ID: id, Body: paths.Body{WorkspaceID: 4}}} {
		if msg := call(t, a, "path_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	if hidden, none := call(t, c, "paths", PathsIn{ID: "NOPE"}, nil), call(t, c, "path_write", PathWriteIn{Action: "delete", ID: "NOPE"}, nil); hidden != "not found" || none != "not found" {
		t.Errorf("missing = %q %q", hidden, none)
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "paths", PathsIn{}, nil)
	out = PathsOut{}
	mustCall(t, read, "paths", PathsIn{ID: id}, &out)
	if len(out.Items) != 1 || !out.Items[0].CanAssign || out.Items[0].People != nil {
		t.Errorf("a read-only key reads %+v", out)
	}
	out = PathsOut{}
	mustCall(t, a, "paths", PathsIn{ID: id}, &out)
	if len(out.Items[0].People) != 1 {
		t.Errorf("a full key reads %+v", out)
	}
	if msg := call(t, read, "path_write", PathWriteIn{Action: "delete", ID: id}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key deletes: %q", msg)
	}
	mustCall(t, a, "path_write", PathWriteIn{Action: "lead", ID: id, Leads: []string{"c@example.com"}}, nil)
	mustCall(t, a, "path_write", PathWriteIn{Action: "assign", ID: id, Assign: &paths.AssignBody{People: []string{"b@example.com"}, NoDue: true, Confirm: true}}, nil)
	mustCall(t, a, "path_write", PathWriteIn{Action: "unassign", ID: id, Email: "b@example.com"}, nil)
	out = PathsOut{}
	mustCall(t, a, "path_write", PathWriteIn{Action: "edit", ID: id, Body: paths.Body{Title: &renamed}}, &out)
	if x := out.Items[0]; x.Title != renamed || len(x.People) != 0 || len(x.Leads) != 1 {
		t.Errorf("edited = %+v", x)
	}
	mustCall(t, a, "path_write", PathWriteIn{Action: "delete", ID: id}, &out)
	if msg := call(t, a, "paths", PathsIn{ID: id}, nil); msg != "not found" {
		t.Errorf("deleted = %q", msg)
	}
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

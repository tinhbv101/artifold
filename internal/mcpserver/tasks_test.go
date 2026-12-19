package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const tasksShell = `<link rel="stylesheet" href="_rt/tasks@1.css"><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script>` +
	`<script src="_rt/design-comments@1.js" defer></script><script src="_rt/tasks-edit@1.js" defer></script><script src="_rt/tasks@1.js" defer></script><div id="tasks"></div>`

func tasksRead(t *testing.T, cs *mcp.ClientSession, id string) TasksReadOut {
	t.Helper()
	var out TasksReadOut
	mustCall(t, cs, "tasks_read", TasksReadIn{ID: id}, &out)
	return out
}

func tasksWrite(t *testing.T, cs *mcp.ClientSession, id string, ops ...TaskOp) TasksWriteOut {
	t.Helper()
	var out TasksWriteOut
	mustCall(t, cs, "tasks_write", TasksWriteIn{ID: id, Ops: ops}, &out)
	return out
}

func TestTasksReadWrite(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, edKey := e.user(t, "editor@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	e.user(t, "stranger@example.com")
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Dự án", Files: append(site(tasksShell),
		FileIn{Path: "tasks.json", Content: `{"columns":[{"title":"Cần làm"},{"title":"Xong","color":"green"}],"labels":[{"name":"Gấp","color":"pink"}]}`})}, &pub)
	for email, role := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.pages.SetShare(context.Background(), owner, pub.ID, email, role); err != nil {
			t.Fatal(err)
		}
	}
	es, vs := e.session(t, edKey), e.session(t, vKey)

	rd := tasksRead(t, vs, pub.ID)
	if rd.Title != "Dự án" || len(rd.Columns) != 2 || rd.Columns[1].Title != "Xong" || len(rd.Labels) != 1 || len(rd.Members) != 3 {
		t.Fatalf("first read = %+v", rd)
	}
	todo, done, urgent := rd.Columns[0].ID, rd.Columns[1].ID, rd.Labels[0].ID
	if rd.Columns[0].Done || !rd.Columns[1].Done {
		t.Fatalf("done flags = %v %v, want the Xong column done", rd.Columns[0].Done, rd.Columns[1].Done)
	}
	yes := true
	tasksWrite(t, es, pub.ID, TaskOp{UpdateColumn: &TaskColumnUpdate{ID: todo, Done: &yes}})
	if rd := tasksRead(t, es, pub.ID); !rd.Columns[0].Done {
		t.Fatal("update_column done not saved")
	}
	no := false
	tasksWrite(t, es, pub.ID, TaskOp{UpdateColumn: &TaskColumnUpdate{ID: todo, Done: &no}})

	out := tasksWrite(t, es, pub.ID,
		TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Viết báo cáo", Desc: "Xem **kỹ**", Assignees: []string{"viewer@example.com"}, Due: "2026-12-24",
			Labels: []string{"Gấp"}, Checklist: []string{"Số liệu", "Biểu đồ"}, Links: []TaskLink{{ID: pub.ID, Title: "Chính trang này"}}}},
		TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Họp", First: true}},
		TaskOp{AddColumn: &TaskColumnIn{Title: "Đang làm", After: todo}},
	)
	if len(out.IDs) != 3 {
		t.Fatalf("ids = %v", out.IDs)
	}
	report, meeting, doing := out.IDs[0], out.IDs[1], out.IDs[2]
	rd = tasksRead(t, es, pub.ID)
	if got := []string{rd.Columns[0].ID, rd.Columns[1].ID, rd.Columns[2].ID}; got[1] != doing || got[2] != done {
		t.Fatalf("columns = %v", got)
	}
	cards := rd.Columns[0].Cards
	if len(cards) != 2 || cards[0].ID != meeting || cards[1].ID != report {
		t.Fatalf("cards = %+v", cards)
	}
	c := cards[1]
	if c.Desc != "Xem **kỹ**" || len(c.Assignees) != 1 || c.Assignees[0].Email != "viewer@example.com" || c.Due != "2026-12-24" ||
		len(c.Labels) != 1 || c.Labels[0].ID != urgent || len(c.Checklist) != 2 || c.Links[0].ID != pub.ID {
		t.Fatalf("card = %+v", c)
	}

	tasksWrite(t, es, pub.ID,
		TaskOp{MoveCard: &TaskMove{ID: report, Column: doing}},
		TaskOp{UpdateCard: &TaskCardUpdate{ID: report, Checklist: []TaskCheck{{Text: "Số liệu", Done: true}}, Due: ptr("")}},
		TaskOp{Comment: &TaskComment{Card: report, Text: "Nhớ @viewer"}},
		TaskOp{DeleteLabel: urgent},
	)
	rd = tasksRead(t, es, pub.ID)
	moved := rd.Columns[1].Cards
	if len(moved) != 1 || moved[0].ID != report || moved[0].Due != "" || !moved[0].Checklist[0].Done || len(moved[0].Labels) != 0 || len(rd.Labels) != 0 {
		t.Fatalf("after move = %+v / labels %+v", moved, rd.Labels)
	}
	if len(rd.Threads) != 1 || rd.Threads[0].Card != report || rd.Threads[0].By != "editor@example.com" {
		t.Errorf("threads = %+v", rd.Threads)
	}

	for name, bad := range map[string]TaskOp{
		"stranger":     {UpdateCard: &TaskCardUpdate{ID: report, Assignees: []string{"stranger@example.com"}}},
		"unknown":      {UpdateCard: &TaskCardUpdate{ID: report, Assignees: []string{"nobody@example.com"}}},
		"no column":    {AddCard: &TaskCardIn{Column: "nope", Title: "x"}},
		"full column":  {DeleteColumn: doing},
		"empty":        {},
		"bad due":      {UpdateCard: &TaskCardUpdate{ID: report, Due: ptr("mai")}},
		"bad label":    {AddLabel: &TaskLabelIn{Name: "x", Color: "red"}},
		"missing card": {DeleteCard: "nope"},
	} {
		if msg := call(t, es, "tasks_write", TasksWriteIn{ID: pub.ID, Ops: []TaskOp{bad}}, nil); msg == "" {
			t.Errorf("%s accepted", name)
		}
	}
	if msg := call(t, vs, "tasks_write", TasksWriteIn{ID: pub.ID, Ops: []TaskOp{{DeleteCard: report}}}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("viewer write = %q", msg)
	}
	tasksWrite(t, es, pub.ID, TaskOp{DeleteCard: meeting}, TaskOp{DeleteColumn: todo})
	if rd = tasksRead(t, es, pub.ID); len(rd.Columns) != 2 {
		t.Errorf("columns after delete = %+v", rd.Columns)
	}
	if msg := call(t, es, "doc_read", DocReadIn{ID: pub.ID}, nil); !strings.Contains(msg, "tasks_read") {
		t.Errorf("doc_read on a task board = %q", msg)
	}
}

func TestPublishTaskBoardTemplate(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var p PublishOut
	mustCall(t, cs, "publish", map[string]any{"template": "bang-viec"}, &p)
	rd := tasksRead(t, cs, p.ID)
	if rd.Title != "Bảng việc" || len(rd.Columns) != 4 || len(rd.Columns[0].Cards) != 2 || len(rd.Labels) != 3 {
		t.Fatalf("template board = %+v", rd)
	}
}

func TestTasksDropAssigneeWhoLostAccess(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	e.user(t, "viewer@example.com")
	cs := e.session(t, oKey)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Dự án", Files: append(site(tasksShell),
		FileIn{Path: "tasks.json", Content: `{"columns":[{"title":"A"},{"title":"B"}],"labels":[{"name":"Gấp","color":"pink"}]}`})}, &pub)
	ctx := context.Background()
	if err := e.pages.SetShare(ctx, owner, pub.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	rd := tasksRead(t, cs, pub.ID)
	out := tasksWrite(t, cs, pub.ID, TaskOp{AddCard: &TaskCardIn{Column: rd.Columns[0].ID, Title: "Việc", Labels: []string{"Gấp"}, Assignees: []string{"viewer@example.com"}}})
	if err := e.pages.RemoveShare(ctx, owner, pub.ID, "viewer@example.com"); err != nil {
		t.Fatal(err)
	}
	tasksWrite(t, cs, pub.ID, TaskOp{MoveCard: &TaskMove{ID: out.IDs[0], Column: rd.Columns[1].ID}})
	tasksWrite(t, cs, pub.ID, TaskOp{DeleteLabel: rd.Labels[0].ID})
	if c := tasksRead(t, cs, pub.ID).Columns[1].Cards; len(c) != 1 || len(c[0].Assignees) != 0 {
		t.Fatalf("cards = %+v", c)
	}
}

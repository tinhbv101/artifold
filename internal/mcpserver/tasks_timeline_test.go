package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/live/tasks"
)

func TestTasksWriteTimelineFields(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Kế hoạch", Files: append(site(tasksShell),
		FileIn{Path: "tasks.json", Content: `{"columns":[{"title":"Cần làm"},{"title":"Xong"}]}`})}, &pub)
	todo := tasksRead(t, cs, pub.ID).Columns[0].ID
	out := tasksWrite(t, cs, pub.ID,
		TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Thiết kế", Start: "2026-12-01", Due: "2026-12-05"}},
		TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Ra mắt", Due: "2026-12-10", Milestone: true, Deps: []string{"Thiết kế"},
			Recur: &tasks.Recur{Every: "monthly", Interval: 1, Day: 31}}},
		TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Khác"}},
	)
	design, launch, other := out.IDs[0], out.IDs[1], out.IDs[2]
	card := func(id string) TaskCardOut {
		for _, c := range tasksRead(t, cs, pub.ID).Columns[0].Cards {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("no card %s", id)
		return TaskCardOut{}
	}
	got := card(launch)
	if !got.Milestone || len(got.Deps) != 1 || got.Deps[0] != design || got.Recur == nil || got.Recur.Day != 31 || card(design).Start != "2026-12-01" {
		t.Fatalf("launch = %+v", got)
	}
	tasksWrite(t, cs, pub.ID, TaskOp{UpdateCard: &TaskCardUpdate{ID: launch, Title: ptr("Ra mắt bản 1")}}, TaskOp{MoveCard: &TaskMove{ID: other, First: true}})
	if got := card(launch); len(got.Deps) != 1 || !got.Milestone || got.Recur == nil {
		t.Fatalf("a title edit and a sibling move lost timeline fields: %+v", got)
	}
	if msg := call(t, cs, "tasks_write", TasksWriteIn{ID: pub.ID, Ops: []TaskOp{{UpdateCard: &TaskCardUpdate{ID: design, Deps: []string{launch}}}}}, nil); !strings.Contains(msg, "vòng") {
		t.Fatalf("cycle = %q", msg)
	}
	if msg := call(t, cs, "tasks_write", TasksWriteIn{ID: pub.ID, Ops: []TaskOp{{UpdateCard: &TaskCardUpdate{ID: design, Deps: []string{"nope"}}}}}, nil); msg == "" {
		t.Fatal("unknown dependency accepted")
	}
	raw := map[string]any{"id": pub.ID, "ops": []any{map[string]any{"update_card": map[string]any{"id": launch, "recur": map[string]any{"every": ""}}}}}
	if msg := call(t, cs, "tasks_write", raw, nil); msg != "" {
		t.Fatalf("documented recur clear refused: %s", msg)
	}
	if got := card(launch); got.Recur != nil {
		t.Fatalf("recur not cleared: %+v", got.Recur)
	}
	no := false
	tasksWrite(t, cs, pub.ID, TaskOp{DeleteCard: design},
		TaskOp{UpdateCard: &TaskCardUpdate{ID: launch, Milestone: &no, Recur: &tasks.Recur{}, Start: ptr("2026-12-08")}})
	if got := card(launch); len(got.Deps) != 0 || got.Milestone || got.Recur != nil || got.Start != "2026-12-08" {
		t.Fatalf("after delete and clears = %+v", got)
	}
}

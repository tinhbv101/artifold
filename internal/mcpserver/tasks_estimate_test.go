package mcpserver

import "testing"

func TestTasksEstimate(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Kế hoạch", Files: append(site(tasksShell),
		FileIn{Path: "tasks.json", Content: `{"columns":[{"title":"Cần làm"}]}`})}, &pub)
	todo := tasksRead(t, cs, pub.ID).Columns[0].ID
	ids := tasksWrite(t, cs, pub.ID, TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Có", Estimate: 7.5}}, TaskOp{AddCard: &TaskCardIn{Column: todo, Title: "Không"}}).IDs
	estimate := func(id string) float64 {
		for _, c := range tasksRead(t, cs, pub.ID).Columns[0].Cards {
			if c.ID == id {
				return c.Estimate
			}
		}
		t.Fatalf("no card %s", id)
		return 0
	}
	tasksWrite(t, cs, pub.ID, TaskOp{UpdateCard: &TaskCardUpdate{ID: ids[0], Title: ptr("Có ước lượng")}}, TaskOp{MoveCard: &TaskMove{ID: ids[0]}})
	if estimate(ids[0]) != 7.5 || estimate(ids[1]) != 0 {
		t.Fatalf("estimates = %v %v", estimate(ids[0]), estimate(ids[1]))
	}
	if msg := call(t, cs, "tasks_write", TasksWriteIn{ID: pub.ID, Ops: []TaskOp{{UpdateCard: &TaskCardUpdate{ID: ids[0], Estimate: ptr(0.3)}}}}, nil); msg == "" {
		t.Fatal("0.3 hours accepted")
	}
	tasksWrite(t, cs, pub.ID, TaskOp{UpdateCard: &TaskCardUpdate{ID: ids[0], Estimate: ptr(0.0)}}, TaskOp{UpdateCard: &TaskCardUpdate{ID: ids[1], Estimate: ptr(1.25)}})
	if estimate(ids[0]) != 0 || estimate(ids[1]) != 1.25 {
		t.Fatalf("after update = %v %v", estimate(ids[0]), estimate(ids[1]))
	}
}

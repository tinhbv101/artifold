package events

import (
	"context"
	"encoding/json"
	"testing"

	"teampages/internal/live"
)

func rec(coll, id string, v any) live.Record {
	b, _ := json.Marshal(v)
	return live.Record{Coll: coll, ID: id, Data: b}
}

func TestMovesPublishesOnlyRealColumnChanges(t *testing.T) {
	var bus Bus
	var got []Event
	bus.Subscribe(func(ev Event) {
		if ev.Type == TaskMoved {
			got = append(got, ev)
		}
	})
	snap := []live.Record{
		rec("columns", "todo", map[string]any{"at": "a0", "title": "Cần làm"}),
		rec("columns", "done", map[string]any{"at": "a1", "title": "Xong"}),
		rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Viết báo cáo"}),
	}
	snapshots := 0
	m := NewMoves(&bus, func(context.Context, string) (int64, []live.Record, error) { snapshots++; return 1, snap, nil })
	ctx := context.Background()
	m.process(ctx, commit{page: "p1", actor: 3, applied: []live.Record{rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Viết báo cáo"})}})
	if len(got) != 0 || snapshots != 1 {
		t.Fatalf("first sight published %v (snapshots %d)", got, snapshots)
	}
	m.process(ctx, commit{page: "p1", actor: 3, applied: []live.Record{rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Viết báo cáo v2"})}})
	if len(got) != 0 {
		t.Fatalf("title edit published %v", got)
	}
	m.process(ctx, commit{page: "p1", actor: 4, applied: []live.Record{
		rec("cards", "c1", map[string]any{"column": "done", "at": "a0", "title": "Viết báo cáo v2"}),
		rec("cards", "c2", map[string]any{"column": "done", "at": "a1", "title": "Mới"}),
	}})
	if len(got) != 1 || snapshots != 1 {
		t.Fatalf("got %v snapshots %d", got, snapshots)
	}
	ev := got[0]
	if ev.Type != TaskMoved || ev.PageID != "p1" || ev.ActorID != 4 || ev.Data["card_id"] != "c1" || ev.Data["from_column"] != "todo" ||
		ev.Data["to_column"] != "done" || ev.Data["to_column_title"] != "Xong" || ev.Data["card_title"] != "Viết báo cáo v2" {
		t.Fatalf("event = %+v", ev)
	}
	m.process(ctx, commit{page: "p1", applied: []live.Record{{Coll: "cards", ID: "c2", Deleted: true}}})
	m.process(ctx, commit{page: "p1", applied: []live.Record{rec("cards", "c2", map[string]any{"column": "todo", "at": "a1", "title": "Mới"})}})
	if len(got) != 1 {
		t.Fatalf("a re-created card published %v", got[1:])
	}
}

func TestMovesCommittedNeverBlocks(t *testing.T) {
	m := NewMoves(&Bus{}, nil)
	for range movesQueue + 5 {
		m.Committed("p", live.Author{}, []live.Record{rec("cards", "c", map[string]any{})})
	}
	m.Committed("p", live.Author{}, []live.Record{rec("columns", "x", map[string]any{})})
	if len(m.queue) != movesQueue {
		t.Fatalf("queue = %d", len(m.queue))
	}
}

func TestMovesPublishesCreatedAndAssignedWithSource(t *testing.T) {
	var bus Bus
	var got []Event
	bus.Subscribe(func(ev Event) { got = append(got, ev) })
	snap := []live.Record{
		rec("columns", "todo", map[string]any{"at": "a0", "title": "Cần làm"}),
		rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Cũ", "assignees": []int64{7}}),
	}
	m := NewMoves(&bus, func(context.Context, string) (int64, []live.Record, error) { return 1, snap, nil })
	ctx := context.Background()
	m.process(ctx, commit{page: "p1", actor: 3, applied: snap[1:]})
	m.process(ctx, commit{page: "p1", actor: 3, source: live.SourceAutomation, applied: []live.Record{
		rec("cards", "c2", map[string]any{"column": "todo", "at": "a1", "title": "Mới", "assignees": []int64{8}}),
		rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Cũ", "assignees": []int64{7, 9}}),
	}})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	created, assigned := got[0], got[1]
	if created.Type != TaskCreated || created.Data["card_id"] != "c2" || created.Data["card_title"] != "Mới" || created.Data["column_title"] != "Cần làm" ||
		created.Source != live.SourceAutomation {
		t.Errorf("created = %+v", created)
	}
	ids, _ := assigned.Data["assignees"].([]int64)
	if assigned.Type != TaskAssigned || assigned.Data["card_id"] != "c1" || len(ids) != 1 || ids[0] != 9 || assigned.Source != live.SourceAutomation {
		t.Errorf("assigned = %+v", assigned)
	}
}

func TestCommittedKeepsAuthorSource(t *testing.T) {
	m := NewMoves(&Bus{}, nil)
	m.Committed("p", live.Author{ID: 2, Source: live.SourceAutomation}, []live.Record{rec("cards", "c", map[string]any{})})
	if c := <-m.queue; c.source != live.SourceAutomation || c.actor != 2 {
		t.Fatalf("commit = %+v", c)
	}
}

func TestMovesSeededBoardsReportTheFirstMoveAfterARestart(t *testing.T) {
	var bus Bus
	var got []Event
	bus.Subscribe(func(ev Event) { got = append(got, ev) })
	snap := []live.Record{
		rec("columns", "todo", map[string]any{"at": "a0", "title": "Cần làm"}),
		rec("columns", "done", map[string]any{"at": "a1", "title": "Xong"}),
		rec("cards", "c1", map[string]any{"column": "todo", "at": "a0", "title": "Viết"}),
	}
	m := NewMoves(&bus, func(context.Context, string) (int64, []live.Record, error) { return 1, snap, nil })
	ctx := context.Background()
	if err := m.Seed(ctx, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	m.process(ctx, commit{page: "p1", actor: 3, applied: []live.Record{rec("cards", "c1", map[string]any{"column": "done", "at": "a0", "title": "Viết"})}})
	if len(got) != 1 || got[0].Type != TaskMoved || got[0].Data["from_column"] != "todo" {
		t.Fatalf("first commit after a restart = %+v", got)
	}
}

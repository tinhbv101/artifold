package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestCompletingARecurringCardCreatesTheNextOnce(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	if err := a.store.AddAllowed(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	owner, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, owner, "Việc", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/tasks@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	write := func(ops ...live.Op) error {
		_, err := a.liveSrv.Update(ctx, owner.ID, p.ID, tasks.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
		return err
	}
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	if err := write(set("columns", "todo", `{"at":"a0","title":"Cần làm"}`), set("columns", "done", `{"at":"a1","title":"Xong"}`),
		set("cards", "k1", `{"column":"todo","at":"a0","title":"Họp","due":"2026-12-21","recur":{"every":"weekly","interval":1}}`),
		set("cards", "k2", `{"column":"todo","at":"a1","title":"Sau","deps":["k1"]}`),
		set("columns", "mid", `{"at":"a05","title":"Chờ duyệt"}`),
		set("cards", "k3", `{"column":"mid","at":"a0","title":"Báo cáo","due":"2026-12-21","recur":{"every":"daily","interval":1}}`)); err != nil {
		t.Fatal(err)
	}
	if err := write(live.Op{Op: "patch", Coll: "cards", ID: "k1", Fields: map[string]json.RawMessage{"deps": json.RawMessage(`["k2"]`)}}); err == nil {
		t.Fatal("a dependency cycle was accepted")
	}
	if err := write(live.Op{Op: "patch", Coll: "cards", ID: "k1", Fields: map[string]json.RawMessage{"column": json.RawMessage(`"done"`)}}); err != nil {
		t.Fatal(err)
	}
	successors := func(of string) []tasks.Card {
		_, recs, err := a.live.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		b := tasks.Load(recs)
		var out []tasks.Card
		for _, col := range b.Columns() {
			for _, c := range b.Cards(col.ID) {
				if c.From == of {
					out = append(out, c)
				}
			}
		}
		return out
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(successors("k1")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(successors("k1")) == 0 {
		t.Fatal("moving the card to a done column created no next occurrence")
	}
	done := make(chan struct{})
	for range 3 {
		go func() { recurTasks(ctx, a.liveSrv, a.pages, p.ID, time.Now()); done <- struct{}{} }()
	}
	for range 3 {
		<-done
	}
	if next := successors("k1"); len(next) != 1 || next[0].Due != "2026-12-28" || next[0].Recur == nil {
		t.Fatalf("next occurrences = %+v", next)
	}
	if err := write(live.Op{Op: "patch", Coll: "columns", ID: "mid", Fields: map[string]json.RawMessage{"done": json.RawMessage(`1`)}}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for len(successors("k3")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if next := successors("k3"); len(next) != 1 || next[0].Due != "2026-12-22" {
		t.Fatalf("marking the column done gave %+v", next)
	}
}

func TestOnlyRepeatingCardsAndColumnsNeedARecurrenceCheck(t *testing.T) {
	card := func(data string) []live.Record {
		return []live.Record{{Coll: "cards", ID: "k", Data: json.RawMessage(data)}}
	}
	for name, tc := range map[string]struct {
		recs []live.Record
		want bool
	}{
		"plain card":     {card(`{"column":"done"}`), false},
		"cleared repeat": {card(`{"column":"done","recur":null}`), false},
		"repeating card": {card(`{"column":"done","recur":{"every":"daily","interval":1}}`), true},
		"deleted card":   {[]live.Record{{Coll: "cards", ID: "k", Deleted: true}}, false},
		"column":         {[]live.Record{{Coll: "columns", ID: "c", Data: json.RawMessage(`{"done":1}`)}}, true},
		"comment":        {[]live.Record{{Coll: "comments", ID: "m", Data: json.RawMessage(`{"recur":1}`)}}, false},
	} {
		if got := mayRecur(tc.recs); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

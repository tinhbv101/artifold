package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestTaskBoardNotifications(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	newUser := func(email string) auth.User {
		if err := a.store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := a.store.UpsertUser(ctx, email, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	owner, v, stranger := newUser("owner@example.com"), newUser("v@example.com"), newUser("s@example.com")
	p, err := a.pages.Create(ctx, owner, "Việc", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/tasks@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, v.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	card := func(who ...int64) []live.Op {
		ids, _ := json.Marshal(who)
		return []live.Op{{Op: "set", Coll: "cards", ID: "k1", Data: json.RawMessage(`{"column":"col1","at":"a0","title":"Viết","due":"2026-12-20","assignees":` + string(ids) + `}`)}}
	}
	write := func(ops []live.Op) error {
		_, err := a.liveSrv.Update(ctx, owner.ID, p.ID, tasks.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
		return err
	}
	if err := write(card(stranger.ID)); err == nil {
		t.Fatal("assigning a member who cannot view the page was accepted")
	}
	if err := write(card(v.ID, owner.ID)); err != nil {
		t.Fatal(err)
	}
	notes := func(uid int64) string {
		list, err := a.notify.List(ctx, uid, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, n := range list {
			s = append(s, n.Kind+":"+n.Ref)
		}
		return fmt.Sprint(s)
	}
	for i := 0; notes(v.ID) != "[assign:kk1 share:]" && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if got := notes(v.ID); got != "[assign:kk1 share:]" {
		t.Fatalf("viewer notes = %s", got)
	}
	remindDue(ctx, a, time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local))
	if got := notes(v.ID); got != "[assign:kk1 share:]" {
		t.Errorf("reminded two days early: %s", got)
	}
	remindDue(ctx, a, time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local))
	remindDue(ctx, a, time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local))
	if got := notes(v.ID); got != "[due:kk1 assign:kk1 share:]" {
		t.Errorf("viewer notes after reminders = %s", got)
	}
	if got := notes(owner.ID); got != "[due:kk1]" {
		t.Errorf("owner notes = %s", got)
	}
}

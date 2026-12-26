package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/push"
)

type pushed chan push.Message

func (p pushed) Send(_ context.Context, _ push.Device, m push.Message) error {
	p <- m
	return nil
}

func TestFireRemindersTellsThePersonOnceAndTheirPhone(t *testing.T) {
	e := newClaimEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner, _ := e.user(t, "owner@example.com")
	bob, _ := e.user(t, "bob@example.com")
	gone, _ := e.user(t, "gone@example.com")
	p := e.page(t, owner, "Kế hoạch", pages.File{Path: "index.html", Data: []byte("x")})
	sent := make(pushed, 10)
	e.a.push = push.NewWorker(e.a.devices, map[string]push.Sender{"fcm": sent}, e.a.notify, e.a.pages, e.a.store)
	go e.a.push.Run(ctx)
	due := time.Now().Add(1100 * time.Millisecond)
	for _, u := range []int64{bob.ID, gone.ID} {
		if err := e.a.devices.Register(ctx, u, 0, "fcm", fmt.Sprint("phone-", u)); err != nil {
			t.Fatal(err)
		}
	}
	for _, email := range []string{bob.Email, gone.Email} {
		if err := e.a.pages.SetShare(ctx, owner, p.ID, email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{bob.ID, gone.ID} {
		if _, err := e.a.notify.AddReminder(ctx, e.a.pages, id, notify.Reminder{PageID: p.ID, Note: "gọi An", At: due}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.a.store.RemoveAllowed(ctx, gone.Email); err != nil {
		t.Fatal(err)
	}
	fireReminders(ctx, e.a)
	if open, err := e.a.notify.Reminders(ctx, e.a.pages, bob.ID); err != nil || len(open) != 1 {
		t.Fatalf("sent before the time: %+v %v", open, err)
	}
	time.Sleep(time.Until(due))
	fireReminders(ctx, e.a)
	fireReminders(ctx, e.a)
	for _, id := range []int64{bob.ID, gone.ID} {
		items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, id, 0, 10)
		if err != nil || len(items) == 0 || items[0].Kind != notify.KindReminder || items[0].Memo != "gọi An" {
			t.Fatalf("feed = %+v %v", items, err)
		}
		if lost := id == gone.ID; lost != (items[0].PageID == "") || lost != (items[0].PageTitle == "") || len(items) > 1 && items[1].Kind == notify.KindReminder {
			t.Errorf("feed of %d = %+v", id, items)
		}
	}
	select {
	case m := <-sent:
		if m.Title != "Kế hoạch" || m.PageID != p.ID {
			t.Errorf("push = %+v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no push")
	}
	select {
	case m := <-sent:
		t.Errorf("another push: %+v", m)
	case <-time.After(200 * time.Millisecond):
	}
}

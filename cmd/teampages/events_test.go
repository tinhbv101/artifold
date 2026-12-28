package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/teamevents"
)

func TestTheReminderJobTellsAboutAnEventOnce(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	an, _ := e.user(t, "an@example.com")
	bob, _ := e.user(t, "bob@example.com")
	d, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	now := time.Now()
	e.a.meets = teamevents.New(teamevents.Deps{DB: d, Pages: e.a.pages, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: func() time.Time { return now },
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func([]notify.Note) {}})
	start := now.UTC().Add(2 * time.Hour)
	if _, err := e.a.meets.Create(ctx, an, teamevents.Input{Title: "Họp", Start: start.Format(time.RFC3339), End: start.Add(time.Hour).Format(time.RFC3339), Zone: "UTC", Remind: 10, People: []int64{bob.ID}}); err != nil {
		t.Fatal(err)
	}
	notes := func(id int64) (n int) {
		items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, id, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Kind == notify.KindEvent {
				n++
			}
		}
		return n
	}
	fireReminders(ctx, e.a)
	if a, b := notes(an.ID), notes(bob.ID); a != 0 || b != 1 {
		t.Fatalf("before the time = %d %d, want only the invitation", a, b)
	}
	now = start.Add(-5 * time.Minute)
	fireReminders(ctx, e.a)
	fireReminders(ctx, e.a)
	if a, b := notes(an.ID), notes(bob.ID); a != 1 || b != 2 {
		t.Errorf("after the time = %d %d, want one reminder each", a, b)
	}
}

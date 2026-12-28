package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/teamevents"
	"teampages/internal/timechoice"
	"teampages/internal/timeoff"
)

func TestTheReminderJobTellsAboutAMeetingTimeOnce(t *testing.T) {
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
	clock := func() time.Time { return now }
	quiet := func(context.Context, int64, string, string, map[string]any) {}
	push := func([]notify.Note) {}
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: e.a.pages, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: clock, Audit: quiet, Push: push})
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: e.cfg.AdminEmail, Now: clock, Notify: e.a.notify, Audit: quiet, Push: push})
	e.a.asks = timechoice.New(timechoice.Deps{DB: d, Events: meets, TimeOff: off, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: clock, Push: push})
	last := now.UTC().Add(72 * time.Hour)
	if _, err := e.a.asks.Ask(ctx, an, timechoice.Input{Title: "Họp", Zone: "UTC", Minutes: 60, Starts: []string{last.Add(-time.Hour * 5).Format(time.RFC3339), last.Format(time.RFC3339)}, People: []int64{bob.ID}}); err != nil {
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
		t.Fatalf("before the last day = %d %d, want only the question", a, b)
	}
	now = last.Add(-time.Hour)
	fireReminders(ctx, e.a)
	fireReminders(ctx, e.a)
	if a, b := notes(an.ID), notes(bob.ID); a != 0 || b != 2 {
		t.Errorf("in the last day = %d %d, want one reminder for bob", a, b)
	}
}

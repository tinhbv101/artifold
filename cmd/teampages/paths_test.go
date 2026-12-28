package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
)

func TestTheReminderJobTellsAboutAReadingPathOnce(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	an, _ := e.user(t, "an@example.com")
	bob, _ := e.user(t, "bob@example.com")
	d, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	now := time.Now().In(pages.LinkZone)
	clock := func() time.Time { return now }
	quiet := func(context.Context, int64, string, string, map[string]any) {}
	push := func([]notify.Note) {}
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: e.a.pages, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: clock, Audit: quiet, Push: push})
	e.a.paths = paths.New(paths.Deps{DB: d, Events: meets, Pages: e.a.pages, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: clock, Audit: quiet, Push: push})
	page, err := e.a.pages.Create(ctx, an, "T", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err == nil {
		err = e.a.pages.SetShare(ctx, an, page.ID, bob.Email, pages.RoleView)
	}
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.a.paths.Create(ctx, an, paths.Input{Title: "Người mới", Steps: []paths.StepInput{{PageID: page.ID}}})
	if err == nil {
		_, err = e.a.paths.Assign(ctx, an, p.ID, paths.AssignInput{People: []int64{bob.ID}, Due: now.AddDate(0, 0, 3).Format(time.DateOnly)})
	}
	if err != nil {
		t.Fatal(err)
	}
	notes := func() (n int) {
		items, _, err := e.a.notify.Feed(ctx, e.a.pages, e.a.store, bob.ID, 0, 10)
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
	if n := notes(); n != 1 {
		t.Fatalf("%d notices before the day before, want only the first", n)
	}
	day := now.AddDate(0, 0, 2)
	now = time.Date(day.Year(), day.Month(), day.Day(), 8, 1, 0, 0, pages.LinkZone)
	fireReminders(ctx, e.a)
	fireReminders(ctx, e.a)
	if n := notes(); n != 2 {
		t.Errorf("%d notices the day before, want one reminder", n)
	}
}

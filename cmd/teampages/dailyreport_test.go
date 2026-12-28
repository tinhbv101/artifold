package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/dailyreport"
	"teampages/internal/notify"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

func TestTheAppAsksForReportsAndForgetsOldOnes(t *testing.T) {
	e := newLockEnv(t)
	ctx := context.Background()
	bob, now := mustUser(t, e.a, "bob@example.com"), time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	clock, quiet := func() time.Time { return now }, func([]notify.Note) {}
	e.a.notify = notify.NewStore(e.db, clock)
	meets := teamevents.New(teamevents.Deps{DB: e.db, Notify: e.a.notify, AdminEmail: e.a.store.AdminEmail(), Now: clock, Push: quiet})
	off := timeoff.New(timeoff.Deps{DB: e.db, AdminEmail: e.a.store.AdminEmail(), Now: clock, Notify: e.a.notify, Push: quiet})
	e.a.reports = dailyreport.New(dailyreport.Deps{DB: e.db, Events: meets, TimeOff: off, Notify: e.a.notify, AdminEmail: e.a.store.AdminEmail(), Now: clock, Push: quiet})
	r, err := e.a.reports.Create(ctx, e.owner, dailyreport.Input{Title: "Họp nhanh", Zone: "UTC", Time: "09:00", Weekdays: dailyreport.Weekdays(), Questions: []string{"Hôm nay?"}, People: []int64{bob.ID}})
	if err != nil {
		t.Fatal(err)
	}
	told := func() (n int) {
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
	if n := told(); n != 0 {
		t.Fatalf("before the hour = %d notices", n)
	}
	now = now.Add(2 * time.Hour)
	fireReminders(ctx, e.a)
	fireReminders(ctx, e.a)
	if n := told(); n != 1 {
		t.Fatalf("after the hour = %d notices, want one", n)
	}
	now = now.AddDate(1, 0, 3)
	maintain(ctx, e.a, now, time.Hour)
	if r, err = e.a.reports.Get(ctx, e.owner, r.ID, ""); err != nil || r.Day != nil {
		t.Errorf("after a year = %+v %v, want a report without days", r.Day, err)
	}
}

func TestTheAppMakesADocumentFromAReport(t *testing.T) {
	e := newLockEnv(t)
	ctx, now := context.Background(), time.Now().UTC()
	ahead, zone := 12-now.Hour(), "Etc/GMT"
	if ahead != 0 {
		zone += fmt.Sprintf("%+d", -ahead)
	}
	day := now.Add(time.Duration(ahead) * time.Hour).Format(time.DateOnly)
	r, err := e.a.reports.Create(ctx, e.owner, dailyreport.Input{Title: "Họp nhanh", Zone: zone, Time: "12:00", Weekdays: dailyreport.Weekdays(), Questions: []string{"Hôm nay?"}, People: []int64{e.owner.ID}})
	e.must(err)
	fireReminders(ctx, e.a)
	e.must(e.a.reports.Answer(ctx, e.owner, r.ID, day, 0, []string{"xong @owner"}))
	id, err := e.a.reports.Document(ctx, e.owner, r.ID, day, false, "vi")
	e.must(err)
	var kind string
	e.must(e.db.QueryRow(`SELECT live_kind FROM pages WHERE id = ?`, id).Scan(&kind))
	if got := e.contentOf(id); kind != "doc" || !strings.Contains(got, "xong @owner") || !strings.Contains(got, "Họp nhanh") {
		t.Errorf("a %s with %s", kind, got)
	}
}

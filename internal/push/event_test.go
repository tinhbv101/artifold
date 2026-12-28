package push

import (
	"context"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/teamevents"
)

func TestWorkerSendsAnEventNoteOnlyWhileItMayBeSeen(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{reply: func(context.Context, Device, int) error { return nil }}
	w, _, _ := newWorker(t, f, rec)
	var got []notify.Note
	meets := teamevents.New(teamevents.Deps{DB: f.d, Pages: f.ps, Notify: w.notes, AdminEmail: f.store.AdminEmail(), Now: time.Now,
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func(n []notify.Note) { got = append(got, n...) }})
	day := time.Now().UTC().AddDate(0, 0, 3)
	var ids []string
	for range 2 {
		e, err := meets.Create(ctx, f.alice, teamevents.Input{Title: "Họp kín", Start: day.Format(time.DateOnly), End: day.Format(time.DateOnly), AllDay: true, Zone: "UTC", Private: true, People: []int64{f.bob.ID}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	if len(got) != 2 {
		t.Fatalf("notes = %+v", got)
	}
	if _, err := meets.Update(ctx, f.alice, ids[1], teamevents.Change{People: &[]int64{}}); err != nil {
		t.Fatal(err)
	}
	for _, n := range got {
		w.deliver(ctx, n)
	}
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("sends = %+v", calls)
	}
	if m := calls[0].msg; m.Kind != notify.KindAutomation || m.Ref != "p" || m.PageID != "" || m.Body != "Alice mời bạn dự “Họp kín”, "+day.Format("02/01/2006") || m.Badge != 1 {
		t.Errorf("message = %+v", m)
	}
}

func TestTheQueueHoldsSeveralLargeMeetings(t *testing.T) {
	w, _, _ := newWorker(t, newFixture(t), nil)
	w.Enqueue(make([]notify.Note, 4*teamevents.MaxPeople))
	if n := len(w.queue); n != 4*teamevents.MaxPeople {
		t.Errorf("%d notes queued", n)
	}
}

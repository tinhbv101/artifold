package push

import (
	"context"
	"testing"

	"teampages/internal/notify"
)

func TestWorkerTellsThatDaysAwayWereChanged(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{reply: func(context.Context, Device, int) error { return nil }}
	w, _, _ := newWorker(t, f, rec)
	notes, err := w.notes.Insert(ctx, []notify.Note{notify.TimeOffNote(notify.TimeOffChanged, f.alice.ID, f.bob.ID)})
	if err != nil {
		t.Fatal(err)
	}
	w.deliver(ctx, notes[0])
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("sends = %+v", calls)
	}
	if m := calls[0].msg; m.Kind != notify.KindAutomation || m.Ref != "p" || m.PageID != "" || m.Body != "Alice đã sửa ngày vắng của bạn" || m.Badge != 1 {
		t.Errorf("message = %+v", m)
	}
}

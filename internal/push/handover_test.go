package push

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestWorkerTellsBothPeopleAboutAHandover(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, id := range []int64{f.alice.ID, f.bob.ID} {
		if err := f.devices.Register(ctx, id, 0, "fcm", "tok"+string(rune('a'+id))); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recSender{reply: func(context.Context, Device, int) error { return nil }}
	w, nt, got := newWorker(t, f, rec)
	nt.Handover(ctx, pages.HandoverEvent{Actor: f.alice, From: f.alice, To: f.bob, Pages: []pages.HandoverPage{{ID: "gone", Title: "A"}, {ID: "gone2", Title: "B"}}})
	for _, n := range *got {
		w.deliver(ctx, n)
	}
	calls := rec.calls()
	if len(calls) != 2 {
		t.Fatalf("sends = %+v", calls)
	}
	for i, want := range []string{"đã được chuyển cho", "đã chuyển 2 trang cho bạn"} {
		if m := calls[i].msg; !strings.Contains(m.Body, want) || m.PageID != "" || m.Kind != notify.KindAutomation {
			t.Errorf("message = %+v, want %q", m, want)
		}
	}
}

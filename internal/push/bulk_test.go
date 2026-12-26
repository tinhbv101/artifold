package push

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestWorkerSendsOnePushForABatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"Một", "Hai"} {
		p, err := f.ps.Create(ctx, f.alice, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.ps.SetShare(ctx, f.alice, p.ID, f.bob.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	rec := &recSender{reply: func(context.Context, Device, int) error { return nil }}
	w, nt, got := newWorker(t, f, rec)
	nt.Batch(ctx, pages.Batch{Actor: f.alice, Shared: map[string][]string{f.bob.Email: ids}})
	if len(*got) != 1 {
		t.Fatalf("notes = %+v", *got)
	}
	w.deliver(ctx, (*got)[0])
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("sends = %+v", calls)
	}
	if m := calls[0].msg; !strings.Contains(m.Body, "2 trang với bạn: “Một”, “Hai”") || m.PageID != "" || m.Kind != notify.KindAutomation || m.Ref != "p" || m.Badge != 1 {
		t.Errorf("message = %+v", m)
	}
	for _, id := range ids {
		if err := f.ps.RemoveShare(ctx, f.alice, id, f.bob.Email); err != nil {
			t.Fatal(err)
		}
	}
	w.deliver(ctx, (*got)[0])
	if n := len(rec.calls()); n != 1 {
		t.Errorf("a person who lost the pages gets %d pushes", n-1)
	}
}

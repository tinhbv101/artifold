package push

import (
	"context"
	"testing"
)

func TestWorkerDeliversAPasskeyNoteWithoutAPage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "good"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{reply: func(context.Context, Device, int) error { return nil }}
	w, nt, got := newWorker(t, f, rec)
	nt.PasskeyAdded(ctx, f.bob.ID, "Laptop")
	if len(*got) != 1 {
		t.Fatalf("notes = %+v", *got)
	}
	w.deliver(ctx, (*got)[0])
	calls := rec.calls()
	if len(calls) != 1 {
		t.Fatalf("sends = %+v", calls)
	}
	want := Message{Title: "Artifold", Body: "Passkey “Laptop” vừa được thêm vào tài khoản của bạn", Ref: "Laptop", Collapse: "passkey", Badge: 1, Kind: "passkey"}
	if calls[0].msg != want {
		t.Errorf("message = %+v, want %+v", calls[0].msg, want)
	}
}

func TestWorkerDeliversAPasskeyRemoval(t *testing.T) {
	f := newFixture(t)
	w, nt, got := newWorker(t, f, &recSender{})
	nt.PasskeyRemoved(context.Background(), f.bob.ID, "Laptop")
	m, ok, err := w.message(context.Background(), (*got)[0])
	if err != nil || !ok || m.Body != "Passkey “Laptop” vừa bị gỡ khỏi tài khoản của bạn" || m.PageID != "" {
		t.Errorf("message = %+v %v %v", m, ok, err)
	}
}

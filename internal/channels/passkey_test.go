package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestPasskeyNotesStayPrivate(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindPasskey, "", "Laptop", f.alice.ID)})
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindPasskeyRemoved, "", "Laptop", f.alice.ID)})
	if len(f.svc.pending) != 0 {
		t.Errorf("queued for channels: %+v", f.svc.pending)
	}
}

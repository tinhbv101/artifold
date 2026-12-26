package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestRemindersStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindReminder, "p", `{"note":"x"}`, f.alice.ID)})
	if len(f.svc.pending) != 0 {
		t.Errorf("queued for channels: %+v", f.svc.pending)
	}
}

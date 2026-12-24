package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestAccessRequestsStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindAccessRequest, "p", "x3", f.alice.ID)})
	if len(f.svc.pending) != 0 {
		t.Errorf("queued for channels: %+v", f.svc.pending)
	}
}

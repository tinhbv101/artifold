package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestChangedDaysAwayStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindTimeOff, "", notify.TimeOffChanged, f.alice.ID)})
	if n := len(f.svc.pending); n != 0 {
		t.Errorf("%d notes queued", n)
	}
}

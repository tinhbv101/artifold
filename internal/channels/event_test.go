package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestEventsStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindEvent, "", `{"w":"asked","e":"ABC","t":"Kín"}`, f.bob.ID)})
	if n := len(f.svc.pending); n != 0 {
		t.Errorf("%d notes queued", n)
	}
}

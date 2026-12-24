package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestHandoversStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindOwner, "p", `{"n":1,"title":"Kín","to":"Bình"}`, f.alice.ID)})
	if n := len(f.svc.pending); n != 0 {
		t.Errorf("%d notes queued", n)
	}
}

package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestGoalRemindersStayOutOfTeamChannels(t *testing.T) {
	f := newFixture(t)
	f.svc.Enqueue([]notify.Note{notify.GoalNote(f.alice.ID, 1)})
	if n := len(f.svc.pending); n != 0 {
		t.Errorf("%d notes queued", n)
	}
}

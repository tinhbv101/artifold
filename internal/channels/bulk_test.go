package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestABatchOfSharesQueuesEachPageOnce(t *testing.T) {
	f := newFixture(t)
	ref := `{"shared":[{"id":"a"},{"id":"b"}],"opened":[{"id":"c"}]}`
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindBulk, "", ref, f.alice.ID)})
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindBulk, "", ref, f.alice.ID)})
	want := []event{{f.alice.ID, "a", "share"}, {f.alice.ID, "b", "share"}}
	if len(f.svc.pending) != 2 || f.svc.pending[0] != want[0] || f.svc.pending[1] != want[1] {
		t.Errorf("queued %+v", f.svc.pending)
	}
}

package channels

import (
	"context"
	"errors"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestPostSendsEscapedTextAndSkipsAutomationNotes(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	ctx := context.Background()
	list, err := f.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slack := list[0]
	if slack.Kind != KindSlack {
		slack = list[1]
	}
	if err := f.svc.Post(ctx, slack.ID, "Thẻ <!channel> & xong"); err != nil {
		t.Fatal(err)
	}
	hits := f.slack.got()
	if len(hits) != 1 || hits[0].body["text"] != "Thẻ &lt;!channel&gt; &amp; xong" {
		t.Fatalf("hits = %+v", hits)
	}
	if err := f.svc.Post(ctx, 999, "x"); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("unknown channel: %v", err)
	}
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindAutomation, f.teamPage.ID, "ax", f.bob.ID)})
	if len(f.svc.pending) != 0 {
		t.Errorf("automation note queued for channels: %+v", f.svc.pending)
	}
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindVersion, f.teamPage.ID, "v2", f.bob.ID)})
	if len(f.svc.pending) != 0 {
		t.Errorf("watch version note queued for channels: %+v", f.svc.pending)
	}
}

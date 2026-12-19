package channels

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/notify"
)

func TestFlushPostsReviewEvents(t *testing.T) {
	f := newFixture(t)
	f.addBoth(t)
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindReviewRequest, f.teamPage.ID, "r1", f.bob.ID)})
	f.svc.Enqueue([]notify.Note{note(f.bob.ID, notify.KindReviewDecision, f.teamPage.ID, "r1", f.alice.ID)})
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, notify.KindReviewRequest, f.private.ID, "r1", f.bob.ID)})
	f.svc.flush(context.Background())
	sh := f.slack.got()
	if len(sh) != 1 {
		t.Fatalf("slack hits = %d", len(sh))
	}
	text := sh[0].body["text"].(string)
	if !strings.Contains(text, "yêu cầu duyệt") || !strings.Contains(text, "phản hồi yêu cầu duyệt") || strings.Count(text, "\n") != 1 {
		t.Errorf("slack text = %q", text)
	}
}

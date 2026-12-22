package notify

import (
	"context"
	"testing"
)

func TestAttachmentComment(t *testing.T) {
	s, st, _ := newTestService(t, uA, uB, uC, uO)
	s.AttachmentComment(context.Background(), "p1", uA, 7, "xem giúp @c", []int64{uA.ID, uB.ID})
	eq(t, kinds(t, st), "2:reply:f7:1", "3:mention:f7:1", "4:comment:f7:1")
}

func TestAttachmentCommentSkipsNonViewers(t *testing.T) {
	s, st, _ := newTestService(t, uA, uO)
	s.AttachmentComment(context.Background(), "p1", uA, 7, "@b @c", []int64{uB.ID})
	eq(t, kinds(t, st), "4:comment:f7:1")
}

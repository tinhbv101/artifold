package web

import (
	"testing"

	"teampages/internal/notify"
)

func TestTaskActivityLink(t *testing.T) {
	for _, kind := range []string{notify.KindAssign, notify.KindDue} {
		n := notify.Item{Note: notify.Note{PageID: "p1", Kind: kind, Ref: "kcard:1"}}
		if got := activityHref(n); got != "/a/p1#card=card:1" {
			t.Errorf("%s href = %q", kind, got)
		}
		n.Ref = "bblock:1"
		if got := activityHref(n); got != "/a/p1#block=block:1" {
			t.Errorf("%s in a document: href = %q", kind, got)
		}
	}
}

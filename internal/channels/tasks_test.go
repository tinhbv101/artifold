package channels

import (
	"testing"

	"teampages/internal/notify"
)

func TestTaskActions(t *testing.T) {
	if got := action(notify.KindAssign); got != "giao việc trong" {
		t.Errorf("assign = %q", got)
	}
	if rank[notify.KindAssign] <= rank["comment"] {
		t.Error("assign ranks below a comment")
	}
}

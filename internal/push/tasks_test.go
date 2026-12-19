package push

import (
	"testing"

	"teampages/internal/notify"
)

func TestTaskActionLines(t *testing.T) {
	if got := actionLine(notify.KindAssign, "An"); got != "An giao việc cho bạn" {
		t.Errorf("assign = %q", got)
	}
	if got := actionLine(notify.KindDue, notify.GuestName); got != "Một việc của bạn sắp đến hạn" {
		t.Errorf("due = %q", got)
	}
}

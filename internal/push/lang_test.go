package push

import (
	"testing"

	"teampages/internal/notify"
)

func TestActionLineFollowsTheRecipientsLanguage(t *testing.T) {
	if got := actionLine("mention", "An", "en"); got != "An mentioned you" {
		t.Fatalf("en = %q", got)
	}
	if got := actionLine("mention", "An", "vi"); got != "An nhắc bạn" {
		t.Fatalf("vi = %q", got)
	}
	if got := actionLine(notify.KindDue, "An", "en"); got != "A task of yours is due soon" {
		t.Fatalf("due = %q", got)
	}
}

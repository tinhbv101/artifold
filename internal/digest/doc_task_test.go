package digest

import (
	"testing"

	"teampages/internal/notify"
)

func TestAnAssignmentLinksToItsCardOrDocumentTask(t *testing.T) {
	for ref, want := range map[string]string{"kc1": "#card=c1", "bb1": "#block=b1", "b": "", "x1": "", "": ""} {
		if _, got := noteLine(notify.Item{Note: notify.Note{Kind: notify.KindAssign, Ref: ref}, PageTitle: "Biên bản"}, "vi"); got != want {
			t.Errorf("ref %q links to %q, want %q", ref, got, want)
		}
	}
}

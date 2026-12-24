package digest

import (
	"strings"
	"testing"

	"teampages/internal/notify"
)

func TestNoteLineAndLinkOfAnAccessRequest(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindAccessRequest, PageID: "p", Ref: "x3"}, ActorName: "An", PageTitle: "Kế hoạch"}
	if text, _ := noteLine(it, "en"); !strings.HasPrefix(text, "An asks to view your page") {
		t.Errorf("en = %q", text)
	}
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if got := s.noteLink(it, ""); got != "https://app.example.test/activity#access-3" {
		t.Errorf("link = %q", got)
	}
}

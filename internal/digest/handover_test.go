package digest

import (
	"strings"
	"testing"

	"teampages/internal/notify"
)

func TestNoteLineOfAHandover(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindOwner, Ref: `{"new":true,"n":3,"to":"Bình","stops":{"Links":1}}`}, ActorName: "An"}
	text, fragment := noteLine(it, "en")
	if text != "An gave you 3 pages. You are the new owner, and only you can give them back. Turned off: public link." || strings.Contains(fragment, "/a/") {
		t.Errorf("line = %q %q", text, fragment)
	}
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if got := s.noteLink(it, ""); got != "https://app.example.test/" {
		t.Errorf("link = %q", got)
	}
}

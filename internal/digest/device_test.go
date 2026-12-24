package digest

import (
	"testing"

	"teampages/internal/notify"
)

func TestNoteLineAndLinkOfANewDevice(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindNewDevice, Ref: "Chrome, macOS"}}
	if text, _ := noteLine(it, "en"); text != "Your account was signed in to on a new device (Chrome, macOS). If it was not you, end that session." {
		t.Errorf("en = %q", text)
	}
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if got := s.noteLink(it, ""); got != "https://app.example.test/settings/devices" {
		t.Errorf("link = %q", got)
	}
}

package digest

import (
	"strings"
	"testing"

	"teampages/internal/notify"
)

func TestNoteLineAndLinkOfAPasskey(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindPasskey, Ref: "Laptop"}, ActorName: "An"}
	if text, _ := noteLine(it, "vi"); text != "Passkey “Laptop” vừa được thêm vào tài khoản của bạn" {
		t.Errorf("vi = %q", text)
	}
	if text, _ := noteLine(it, "en"); text != "The passkey “Laptop” was added to your account" {
		t.Errorf("en = %q", text)
	}
	gone := notify.Item{Note: notify.Note{Kind: notify.KindPasskeyRemoved, Ref: "Laptop"}}
	if text, _ := noteLine(gone, "en"); text != "The passkey “Laptop” was removed from your account" {
		t.Errorf("removed = %q", text)
	}
	if text, _ := noteLine(notify.Item{Note: notify.Note{Kind: notify.KindPasskeyClone, Ref: "Laptop"}}, "en"); !strings.Contains(text, "“Laptop”") || !strings.Contains(text, "Remove this passkey") {
		t.Errorf("clone = %q", text)
	}
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if got := s.noteLink(it, ""); got != "https://app.example.test/settings/passkeys" {
		t.Errorf("link = %q", got)
	}
	if s.noteLink(gone, "") != s.noteLink(it, "") {
		t.Error("a removal links elsewhere")
	}
}

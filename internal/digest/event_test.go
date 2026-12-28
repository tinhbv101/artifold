package digest

import (
	"testing"

	"teampages/internal/notify"
)

func TestAnEventIsOneLineOfTheDigest(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindEvent, Ref: `{"w":"changed","e":"ABC","d":"2026-12-31","t":"Họp","s":1798680600,"z":"Asia/Ho_Chi_Minh"}`}, ActorName: "An"}
	if text, _ := noteLine(it, "en"); text != "An changed the time or place of “Họp”, now 08:30 Dec 31, 2026 (Asia/Ho_Chi_Minh)" {
		t.Errorf("line = %q", text)
	}
	s := &Service{o: Options{AppOrigin: "https://app.test"}}
	if link := s.noteLink(it, ""); link != "https://app.test/calendar/events/ABC?day=2026-12-31" {
		t.Errorf("link = %q", link)
	}
}

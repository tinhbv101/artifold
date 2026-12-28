package digest

import (
	"testing"

	"teampages/internal/notify"
)

func TestDigestTellsThatDaysAwayWereChanged(t *testing.T) {
	it := notify.Item{Note: notify.Note{Kind: notify.KindTimeOff, Ref: notify.TimeOffAdded}, ActorName: "An"}
	text, fragment := noteLine(it, "en")
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if link := s.noteLink(it, fragment); text != "An added days off for you" || link != "https://app.example.test/time-off" {
		t.Errorf("%q %q", text, link)
	}
}

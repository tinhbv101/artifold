package digest

import (
	"testing"

	"teampages/internal/notify"
)

func TestDigestRemindsOfGoals(t *testing.T) {
	it := notify.Item{Note: notify.GoalNote(1, 3), ActorName: "An"}
	text, fragment := noteLine(it, "en")
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	if link := s.noteLink(it, fragment); text != "Time to say how the goals you are in charge of are going this week (3)" || link != "https://app.example.test/goals?mine=1" {
		t.Errorf("line = %q %q", text, link)
	}
}

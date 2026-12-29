package tasks

import "testing"

func TestAMonthlyCardComesBackToItsDayAfterAShortMonth(t *testing.T) {
	first := &Recur{Every: "monthly", Interval: 1}
	card := Card{ID: "a", Due: "2026-01-31", Recur: first}
	for _, want := range []string{"2026-02-28", "2026-03-31", "2026-04-30", "2026-05-31"} {
		next, err := nextCard(card, "2026-01-01")
		if err != nil || next.Due != want {
			t.Fatalf("after %s comes %s %v, want %s", card.Due, next.Due, err, want)
		}
		card = next
	}
	if first.Day != 0 {
		t.Errorf("the finished card's rule changed: %+v", first)
	}
	next, err := nextCard(Card{Due: "2026-01-15", Recur: &Recur{Every: "monthly", Interval: 1}}, "")
	if err != nil || next.Due != "2026-02-15" || next.Recur.Day != 0 {
		t.Errorf("a day every month has = %+v %v", next, err)
	}
}

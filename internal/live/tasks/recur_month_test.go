package tasks

import (
	"encoding/json"
	"testing"
)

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
	if *first != (Recur{Every: "monthly", Interval: 1}) {
		t.Errorf("the finished card's rule changed: %+v", first)
	}
	next, err := nextCard(Card{Due: "2026-01-15", Recur: &Recur{Every: "monthly", Interval: 1}}, "")
	if err != nil || next.Due != "2026-02-15" || next.Recur.Anchor != 0 {
		t.Errorf("a day every month has = %+v %v", next, err)
	}
}

func TestAMonthlyCardMovedToAnotherDayFollowsIt(t *testing.T) {
	feb, err := nextCard(Card{ID: "a", Due: "2026-01-31", Recur: &Recur{Every: "monthly", Interval: 1}}, "")
	if err != nil {
		t.Fatal(err)
	}
	feb.Due = "2026-03-05"
	next, err := nextCard(feb, "")
	if err != nil || next.Due != "2026-04-05" || next.Recur.Anchor != 0 {
		t.Errorf("after a move to 5 March comes %s %+v %v", next.Due, next.Recur, err)
	}
}

func TestTheDayAShortMonthMovedIsForMonthlyRulesOnly(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"every":"monthly","interval":1,"anchor":31}`: true, `{"every":"monthly","interval":1,"anchor":32}`: false, `{"every":"weekly","interval":1,"anchor":31}`: false,
	} {
		if err := validRecur(json.RawMessage(raw)); (err == nil) != ok {
			t.Errorf("%s = %v", raw, err)
		}
	}
}

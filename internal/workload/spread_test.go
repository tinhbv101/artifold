package workload

import "testing"

func at(t *testing.T, date string) int64 {
	t.Helper()
	d, ok := dayOf(date)
	if !ok {
		t.Fatalf("bad date %s", date)
	}
	return d
}

func TestWeeksStartOnMonday(t *testing.T) {
	for date, want := range map[string]string{
		"2026-12-20": "2026-12-14", "2026-12-21": "2026-12-21", "2026-12-23": "2026-12-21", "2026-12-27": "2026-12-21",
		"2027-01-01": "2026-12-28", "0001-01-01": "0001-01-01",
	} {
		if got := dateOf(monday(at(t, date))); got != want {
			t.Errorf("week of %s = %s, want %s", date, got, want)
		}
	}
}

func TestSpread(t *testing.T) {
	cases := []struct {
		name, start, due string
		hours            float64
		weeks            map[string]float64
	}{
		{"one week", "2026-12-21", "2026-12-25", 8, map[string]float64{"2026-12-14": 0, "2026-12-21": 8, "2026-12-28": 0}},
		{"two weeks by working days", "2026-12-24", "2026-12-30", 10, map[string]float64{"2026-12-21": 4, "2026-12-28": 6}},
		{"weekends at both ends", "2026-12-19", "2026-12-27", 5, map[string]float64{"2026-12-14": 0, "2026-12-21": 5, "2026-12-28": 0}},
		{"due only", "", "2026-12-23", 3, map[string]float64{"2026-12-14": 0, "2026-12-21": 3, "2026-12-28": 0}},
		{"due on a Sunday", "", "2026-12-27", 3, map[string]float64{"2026-12-21": 3, "2026-12-28": 0}},
		{"Saturday to Sunday", "2026-12-26", "2026-12-27", 3, map[string]float64{"2026-12-21": 3, "2026-12-28": 0}},
		{"parts that do not divide", "2026-12-24", "2027-01-05", 1, map[string]float64{"2026-12-21": 0.22, "2026-12-28": 0.55, "2027-01-04": 0.23}},
	}
	for _, c := range cases {
		k := Card{Start: c.start, Due: c.due}
		for week, want := range c.weeks {
			if got := k.in(toHours(c.hours), at(t, week), at(t, "2026-12-14")); got != toHours(want) {
				t.Errorf("%s: week %s = %s, want %v", c.name, week, got, want)
			}
		}
	}
}

func TestOverdueCountsInTheCurrentWeek(t *testing.T) {
	today := at(t, "2026-12-23")
	late := Card{Start: "2026-12-01", Due: "2026-12-22"}
	for week, want := range map[string]float64{"2026-11-30": 0, "2026-12-14": 0, "2026-12-21": 8, "2026-12-28": 0} {
		if got := late.in(toHours(8), at(t, week), today); got != toHours(want) {
			t.Errorf("late: week %s = %s, want %v", week, got, want)
		}
	}
	if !late.overdue(today) || (Card{Due: "2026-12-23"}).overdue(today) {
		t.Error("a card is overdue from the day after its due day")
	}
}

func TestSplitsAlwaysAddUp(t *testing.T) {
	first := at(t, "2026-10-26")
	for _, total := range []Hours{25, 100, 775, 3325, 100000} {
		for people := 1; people <= 10; people++ {
			for length := int64(0); length < 40; length++ {
				k := Card{Start: dateOf(first + 3), Due: dateOf(first + 3 + length)}
				var sum Hours
				for i := range people {
					part := share(total, people, i)
					if d := part - total/Hours(people); d < 0 || d > 1 {
						t.Fatalf("share %d of %s among %d = %s", i, total, people, part)
					}
					for w := range int64(8) {
						sum += k.in(part, first+7*w, first)
					}
				}
				if sum != total {
					t.Fatalf("%s among %d over %d days adds up to %s", total, people, length+1, sum)
				}
			}
		}
	}
}

func TestVeryLongRange(t *testing.T) {
	k := Card{Start: "0000-01-01", Due: "9999-12-31"}
	if got := k.in(toHours(1000), at(t, "2026-12-21"), at(t, "2026-12-23")); got < 0 || got > 1 {
		t.Errorf("share = %s", got)
	}
}

func TestHoursText(t *testing.T) {
	for h, want := range map[Hours]string{0: "0", 25: "0.25", 750: "7.5", 4000: "40", 33: "0.33", 100000: "1000"} {
		if h.String() != want {
			t.Errorf("%d = %s, want %s", int64(h), h, want)
		}
	}
}

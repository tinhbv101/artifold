package teamevents

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func date(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, ok := Zone(name)
	if !ok {
		t.Fatalf("no zone %s", name)
	}
	return loc
}

func days(slots []slot) string {
	var out []string
	for _, s := range slots {
		out = append(out, s.day)
	}
	return strings.Join(out, " ")
}

func (r *rule) on(from, to string) []slot {
	return r.between(date(from), date(to), func(s slot) bool { return s.inDays(date(from), date(to), r.loc) })
}

func TestRepeatingDays(t *testing.T) {
	utc := time.UTC
	for _, c := range []struct {
		name     string
		r        rule
		from, to string
		want     string
	}{
		{"once", rule{first: date("2026-12-30"), last: date("2026-12-30")}, "2026-12-01", "2027-01-31", "2026-12-30"},
		{"daily over a year end", rule{first: date("2026-12-30"), last: date("2027-01-02"), every: Daily}, "2026-12-31", "2027-01-31", "2026-12-31 2027-01-01 2027-01-02"},
		{"weekly on two days", rule{first: date("2026-12-28"), last: date("2027-01-10"), every: Weekly, weekdays: 1<<time.Monday | 1<<time.Thursday}, "2026-12-01", "2027-02-01", "2026-12-28 2026-12-31 2027-01-04 2027-01-07"},
		{"monthly on the 31st", rule{first: date("2026-12-31"), last: date("2027-04-30"), every: Monthly, monthDay: 31}, "2026-12-01", "2027-12-31", "2026-12-31 2027-01-31 2027-02-28 2027-03-31 2027-04-30"},
		{"monthly in a leap year", rule{first: date("2028-01-30"), last: date("2028-03-30"), every: Monthly, monthDay: 30}, "2028-01-01", "2028-12-31", "2028-01-30 2028-02-29 2028-03-30"},
	} {
		c.r.loc, c.r.clock, c.r.length = utc, 9*time.Hour, time.Hour
		if got := days(c.r.on(c.from, c.to)); got != c.want {
			t.Errorf("%s = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAWeeklyMeetingKeepsItsClockWhenTheClocksChange(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	r := rule{loc: berlin, first: date("2026-10-19"), last: date("2026-11-02"), clock: 9 * time.Hour, length: time.Hour, every: Weekly, weekdays: 1 << time.Monday}
	var got []string
	for _, s := range r.on("2026-10-01", "2026-11-30") {
		got = append(got, s.start.UTC().Format("01-02T15:04"))
	}
	if want := "10-19T07:00 10-26T08:00 11-02T08:00"; strings.Join(got, " ") != want {
		t.Errorf("starts = %s, want %s", got, want)
	}
}

func TestAnHourThatIsSkippedOrComesTwice(t *testing.T) {
	berlin, newYork := zone(t, "Europe/Berlin"), zone(t, "America/New_York")
	for _, c := range []struct {
		loc   *time.Location
		day   string
		clock time.Duration
		want  string
	}{
		{berlin, "2026-03-29", 2*time.Hour + 30*time.Minute, "2026-03-29T01:30:00Z"},
		{berlin, "2026-10-25", 2*time.Hour + 30*time.Minute, "2026-10-25T00:30:00Z"},
		{newYork, "2026-03-08", 2*time.Hour + 30*time.Minute, "2026-03-08T07:30:00Z"},
		{newYork, "2026-11-01", time.Hour + 30*time.Minute, "2026-11-01T05:30:00Z"},
		{newYork, "2026-11-01", 9 * time.Hour, "2026-11-01T14:00:00Z"},
		{zone(t, "America/Havana"), "2026-03-08", 0, "2026-03-08T05:00:00Z"},
		{zone(t, "Asia/Ho_Chi_Minh"), "2027-01-01", 0, "2026-12-31T17:00:00Z"},
	} {
		if got := wall(date(c.day), c.clock, c.loc).UTC().Format(time.RFC3339); got != c.want {
			t.Errorf("%s %s %s = %s, want %s", c.loc, c.day, c.clock, got, c.want)
		}
	}
}

func TestMovedAndCancelledDays(t *testing.T) {
	r := rule{loc: time.UTC, first: date("2026-12-28"), last: date("2027-01-31"), clock: 9 * time.Hour, length: time.Hour, every: Weekly, weekdays: 1 << time.Monday}
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02T15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	r.changes = map[string]change{
		"2027-01-04": {cancelled: true},
		"2027-01-11": {start: at("2027-01-19T14:00"), end: at("2027-01-19T15:00")},
		"2027-01-25": {start: at("2027-03-02T09:00"), end: at("2027-03-02T10:00")},
	}
	if got := days(r.on("2027-01-01", "2027-01-31")); got != "2027-01-18 2027-01-11" {
		t.Errorf("January = %s", got)
	}
	if got := days(r.on("2027-03-01", "2027-03-31")); got != "2027-01-25" {
		t.Errorf("a day moved out of the series = %s", got)
	}
	if got := days(r.on("2027-01-11", "2027-01-11")); got != "" {
		t.Errorf("the old place of a moved day = %s", got)
	}
}

func TestWholeDaysAreTheSameDaysEverywhere(t *testing.T) {
	r := rule{allDay: true, loc: zone(t, "Pacific/Kiritimati"), first: date("2026-12-31"), last: date("2026-12-31"), length: 48 * time.Hour}
	for _, c := range []struct{ from, to, want string }{
		{"2026-12-30", "2026-12-30", ""}, {"2026-12-31", "2026-12-31", "2026-12-31"}, {"2027-01-01", "2027-01-01", "2026-12-31"}, {"2027-01-02", "2027-01-05", ""},
	} {
		for _, viewer := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago", "UTC"} {
			loc := zone(t, viewer)
			got := days(r.between(date(c.from), date(c.to), func(s slot) bool { return s.inDays(date(c.from), date(c.to), loc) }))
			if got != c.want {
				t.Errorf("%s in %s = %q, want %q", c.from, viewer, got, c.want)
			}
		}
	}
}

func TestATimedEventIsSeenOnTheDaysOfTheViewer(t *testing.T) {
	r := rule{loc: time.UTC, first: date("2026-12-31"), last: date("2026-12-31"), clock: 17*time.Hour + 30*time.Minute, length: 30 * time.Minute}
	ict := zone(t, "Asia/Ho_Chi_Minh")
	s := r.on("2026-12-31", "2026-12-31")[0]
	if s.inDays(date("2026-12-31"), date("2026-12-31"), ict) || !s.inDays(date("2027-01-01"), date("2027-01-01"), ict) {
		t.Error("00:30 in +07 is on the wrong day")
	}
	if from, to := s.civil(ict); from != "2027-01-01" || to != "2027-01-01" {
		t.Errorf("days = %s %s", from, to)
	}
	late := slot{start: time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC), end: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	if from, to := late.civil(time.UTC); from != "2026-12-31" || to != "2026-12-31" || late.inDays(date("2027-01-01"), date("2027-01-01"), time.UTC) {
		t.Errorf("an end at midnight takes the next day: %s %s", from, to)
	}
}

func TestAHostileSeriesStaysCheap(t *testing.T) {
	r := rule{loc: zone(t, "Europe/Berlin"), first: date("0001-01-01"), last: date("9999-12-31"), clock: 9 * time.Hour, length: time.Hour, every: Daily}
	began := time.Now()
	for range 200 {
		if n := len(r.on("2026-12-01", "2026-12-31")); n != 31 {
			t.Fatalf("days = %d", n)
		}
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestNextReminder(t *testing.T) {
	ict := zone(t, "Asia/Ho_Chi_Minh")
	r := rule{loc: ict, first: date("2026-12-31"), last: date("2027-01-02"), clock: 9 * time.Hour, length: time.Hour, every: Daily,
		changes: map[string]change{"2027-01-01": {cancelled: true}, "2027-01-02": {start: time.Date(2027, 1, 5, 1, 0, 0, 0, ict), end: time.Date(2027, 1, 5, 2, 0, 0, 0, ict)}}}
	next := func(after string) string {
		at, err := time.Parse(time.RFC3339, after)
		if err != nil {
			t.Fatal(err)
		}
		due, ok := r.nextDue(at, at, time.Hour)
		if !ok {
			return ""
		}
		return due.In(ict).Format("01-02T15:04")
	}
	var got []string
	for _, at := range []string{"2026-12-01T00:00:00+07:00", "2026-12-31T08:00:00+07:00", "2027-01-05T00:00:00+07:00"} {
		got = append(got, next(at))
	}
	if want := []string{"12-31T08:00", "01-05T00:00", ""}; !slices.Equal(got, want) {
		t.Errorf("next = %q, want %q", got, want)
	}
}

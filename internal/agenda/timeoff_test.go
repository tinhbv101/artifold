package agenda

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/timeoff"
)

func (e *env) offText(u auth.User, q Range) string {
	e.t.Helper()
	q.Zone = ict
	l, err := e.Range(ctx, u, q)
	e.check(err)
	var out []string
	for _, x := range l.Entries {
		if x.Kind == KindAway {
			out = append(out, fmt.Sprintf("%s-%s %s %v %d mine=%v %s", x.Day[5:], x.Away.To[5:], x.Title, x.Away.UserID == 0, x.Away.Part, x.Mine, x.Path))
		}
	}
	return strings.Join(out, "\n")
}

func TestDaysAwayAreOnTheCalendarOfMembers(t *testing.T) {
	e := newEnv(t)
	admin, an, binh := e.user("admin@example.com"), e.user("an@example.com"), e.user("binh@example.com")
	save := func(u auth.User, from, to string, part timeoff.Part) {
		t.Helper()
		_, err := e.off.Save(ctx, u, timeoff.Input{From: from, To: to, Part: part})
		e.check(err)
	}
	save(an, "2026-12-30", "2027-01-05", timeoff.Whole)
	save(binh, "2026-12-31", "2026-12-31", timeoff.Morning)
	save(binh, "2027-02-01", "2027-02-01", timeoff.Whole)
	e.check(e.off.AddHoliday(ctx, admin, timeoff.Holiday{From: "2027-01-01", To: "2027-01-01", Name: "Tết"}))
	q := Range{From: "2026-12-31", To: "2027-01-31"}
	if got, want := e.offText(an, q), "12-30-01-05 an false 3 mine=true /time-off\n12-31-12-31 binh false 1 mine=false \n01-01-01-01 Tết true 3 mine=true "; got != want {
		t.Errorf("an sees:\n%s\nwant:\n%s", got, want)
	}
	if got := e.offText(admin, q); !strings.Contains(got, fmt.Sprintf("mine=false /time-off?person=%d", binh.ID)) {
		t.Errorf("an administrator sees:\n%s", got)
	}
	q.Mine = true
	if got := e.offText(binh, q); strings.Contains(got, " an ") || !strings.Contains(got, "binh") || !strings.Contains(got, "Tết") {
		t.Errorf("only mine:\n%s", got)
	}
	q.Mine, q.Kind = false, KindCard
	if got := e.offText(an, q); got != "" {
		t.Errorf("cards only:\n%s", got)
	}
	page := e.page(an, "", "Trang", "")
	if got := e.offText(an, Range{From: q.From, To: q.To, Page: page}); got != "" {
		t.Errorf("one page:\n%s", got)
	}
	guest := auth.User{ID: binh.ID, External: true}
	for _, kind := range []string{"", KindAway} {
		if got := e.offText(guest, Range{From: q.From, To: q.To, Kind: kind}); got != "" {
			t.Errorf("a guest sees with kind %q:\n%s", kind, got)
		}
	}
	if slices.Contains(MineKinds, KindAway) {
		t.Error("days away are in My work")
	}
}

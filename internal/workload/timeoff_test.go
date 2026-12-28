package workload

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/timeoff"
)

func (e *env) away(u auth.User, from, to string, part timeoff.Part) {
	e.t.Helper()
	_, err := e.off.Save(ctx, u, timeoff.Input{From: from, To: to, Part: part})
	e.check(err)
}

func limits(v View) string {
	var out []string
	for _, r := range v.Rows {
		line := r.Name + ":"
		for _, c := range r.Cells {
			line += " " + c.Limit.String()
			if c.Over > 0 {
				line += "+" + c.Over.String()
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestDaysAwayLowerTheLimitOfTheirWeek(t *testing.T) {
	e := newEnv(t)
	an, binh, chi, dung := e.user("an@example.com", "An"), e.user("binh@example.com", "Bình"), e.user("chi@example.com", "Chi"), e.user("dung@example.com", "Dũng")
	admin := e.user("admin@example.com", "Quản trị")
	id := e.board(an, "Dự án")
	for _, u := range []auth.User{binh, chi, dung, admin} {
		e.check(e.ps.SetShare(ctx, an, id, u.Email, pages.RoleView))
	}
	e.add(an, id, card("Việc", "col1", `"start":"2026-12-21","due":"2027-01-29","estimate":600`, an, binh, chi, dung))
	hours := func(u auth.User, h float64) { e.check(e.SetHours(ctx, u, u.ID, &h)) }
	hours(binh, 0)
	hours(chi, 40.25)
	before := e.view(an, Query{})
	expect(t, "no time off", limits(before), "An: 40 40 40 40 40 40\nBình: 0+25 0+25 0+25 0+25 0+25 0+25\nChi: 40.25 40.25 40.25 40.25 40.25 40.25\nDũng: 40 40 40 40 40 40")

	e.away(an, "2026-12-24", "2026-12-28", timeoff.Whole)
	e.away(an, "2026-12-28", "2026-12-29", timeoff.Morning)
	e.away(an, "2027-01-04", "2027-01-08", timeoff.Whole)
	e.away(an, "2027-01-13", "2027-01-13", timeoff.Morning)
	e.away(an, "2027-01-13", "2027-01-13", timeoff.Afternoon)
	e.away(an, "2027-01-23", "2027-01-24", timeoff.Whole)
	e.away(an, "2027-02-01", "2027-02-05", timeoff.Whole)
	e.away(binh, "2027-01-04", "2027-01-05", timeoff.Whole)
	e.away(chi, "2027-01-15", "2027-01-15", timeoff.Morning)
	after := e.view(an, Query{})
	expect(t, "time off", limits(after), "An: 24+1 28 0+25 32 40 40\nBình: 0+25 0+25 0+25 0+25 0+25 0+25\nChi: 40.25 40.25 40.25 36.23 40.25 40.25\nDũng: 40 40 40 40 40 40")
	spread := func(v View) string {
		var out []string
		for _, r := range v.Rows {
			for _, c := range r.Cells {
				out = append(out, fmt.Sprint(c.Hours, c.Overdue))
			}
			out = append(out, r.Limit.String())
		}
		return strings.Join(out, " ")
	}
	expect(t, "hours and own limits", spread(after), spread(before))

	for _, h := range []timeoff.Holiday{{From: "2027-01-01", To: "2027-01-02", Name: "Tết"}, {From: "2027-01-05", To: "2027-01-05", Name: "Lễ"}, {From: "2027-01-16", To: "2027-01-17", Name: "Cuối tuần"}} {
		e.check(e.off.AddHoliday(ctx, admin, h))
	}
	expect(t, "holidays", limits(e.view(an, Query{})), "An: 24+1 20+5 0+25 32 40 40\nBình: 0+25 0+25 0+25 0+25 0+25 0+25\nChi: 40.25 32.2 32.2 36.23 40.25 40.25\nDũng: 40 32 32 40 40 40")
}

func TestSomeoneWithoutALimitGetsNoneFromDaysAway(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com", "An"), e.user("binh@example.com", "Bình")
	id := e.board(an, "Dự án")
	e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	e.add(an, id, card("Việc", "col1", `"due":"2026-12-25","estimate":45`, binh))
	e.away(binh, "2026-12-25", "2026-12-25", timeoff.Whole)
	e.check(e.users.RemoveAllowed(ctx, binh.Email))
	r := e.view(an, Query{}).Rows[0]
	if r.HasLimit || r.Cells[0].Limit != 0 || r.Cells[0].Over != 0 || r.Cells[0].Hours != 4500 {
		t.Errorf("row = %+v", r)
	}
}

func TestAHolidayLowersTheLimitOfAGuestToo(t *testing.T) {
	e := newEnv(t)
	an, guest, admin := e.user("an@example.com", "An"), e.user("khach@example.com", "Khách"), e.user("admin@example.com", "Quản trị")
	id := e.board(an, "Dự án")
	e.check(e.ps.SetShare(ctx, an, id, guest.Email, pages.RoleView))
	e.add(an, id, card("Việc", "col1", `"start":"2026-12-21","due":"2027-01-29","estimate":60`, an, guest))
	e.away(guest, "2027-01-11", "2027-01-15", timeoff.Whole)
	_, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = ?`, guest.Email)
	e.check(err)
	e.check(e.ps.InviteGuest(ctx, an, id, guest.Email, "view", time.Now().Add(time.Hour)))
	expect(t, "no holiday", limits(e.view(an, Query{})), "An: 40 40 40 40 40 40\nKhách: 40 40 40 40 40 40")
	e.check(e.off.AddHoliday(ctx, admin, timeoff.Holiday{From: "2027-01-05", To: "2027-01-05", Name: "Lễ"}))
	expect(t, "a holiday", limits(e.view(an, Query{})), "An: 40 40 32 40 40 40\nKhách: 40 40 32 40 40 40")
}

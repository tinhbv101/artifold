package pages

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
)

func TestAddMonthsStopsAtTheEndOfTheMonth(t *testing.T) {
	for _, c := range []struct {
		from string
		n    int
		want string
	}{
		{"2026-01-31", 1, "2026-02-28"}, {"2028-01-31", 1, "2028-02-29"}, {"2026-08-31", 6, "2027-02-28"}, {"2026-03-31", 3, "2026-06-30"},
		{"2028-02-29", 12, "2029-02-28"}, {"2026-12-15", 1, "2027-01-15"}, {"2026-11-30", 3, "2027-02-28"},
	} {
		from, err := time.Parse(time.DateOnly, c.from)
		must(t, err)
		if got := addMonths(from, c.n).Format(time.DateOnly); got != c.want {
			t.Errorf("%s + %d = %s, want %s", c.from, c.n, got, c.want)
		}
	}
}

func newFreshEnv(t *testing.T) *readEnv {
	t.Helper()
	e := newReadEnv(t)
	e.clock.t = time.Date(2026, 1, 31, 10, 0, 0, 0, time.Local)
	e.svc.OnReviewDay(func(pageID string, userID int64) error {
		if e.down != nil {
			return e.down
		}
		e.sent = append(e.sent, fmt.Sprintf("%d", userID))
		return nil
	})
	return e
}

func (e *readEnv) plan(u auth.User, person auth.User, months int, day string) {
	e.t.Helper()
	must(e.t, e.svc.SetFreshness(e.ctx, u, e.page.ID, FreshnessPlan{Person: person.Email, Months: months, Day: day}))
}

func (e *readEnv) fresh(u auth.User) Freshness {
	e.t.Helper()
	f, err := e.svc.FreshnessOf(e.ctx, u, e.page.ID)
	must(e.t, err)
	return f
}

func (e *readEnv) outdated(u auth.User) bool {
	e.t.Helper()
	p, err := e.svc.Get(e.ctx, u, e.page.ID)
	must(e.t, err)
	l, err := e.svc.List(e.ctx, u, ListFilter{Tab: TabAll})
	must(e.t, err)
	i := slices.IndexFunc(l, func(x Page) bool { return x.ID == p.ID })
	if i < 0 || l[i].Outdated != p.Outdated {
		e.t.Errorf("the list and the page disagree: %v %v", l, p.Outdated)
	}
	return p.Outdated
}

func TestReviewDayComesAndStillRightStartsTheNextInterval(t *testing.T) {
	e := newFreshEnv(t)
	e.plan(e.ed, e.an, 1, "")
	if f := e.fresh(e.binh); f.Due != "2026-02-28" || f.PersonID != e.an.ID || f.CanEdit || f.CanConfirm {
		t.Errorf("a reader sees %+v", f)
	}
	if e.outdated(e.binh) {
		t.Error("outdated before the day")
	}
	e.clock.t = time.Date(2026, 2, 28, 9, 0, 0, 0, time.Local)
	if !e.outdated(e.binh) {
		t.Error("not outdated on the day")
	}
	if _, err := e.svc.NewVersion(e.ctx, e.owner, e.page.ID, 1, site("mới"), nil); err != nil || !e.outdated(e.binh) {
		t.Errorf("an edit alone ended it, %v", err)
	}
	if err := e.svc.ConfirmFreshness(e.ctx, e.binh, e.page.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("a reader confirms: %v", err)
	}
	if !e.fresh(e.an).CanConfirm {
		t.Error("the person in charge may not confirm with view access")
	}
	must(t, e.svc.ConfirmFreshness(e.ctx, e.an, e.page.ID))
	if f := e.fresh(e.an); f.Due != "2026-03-28" || f.CheckedBy == "" || e.outdated(e.an) {
		t.Errorf("after confirming = %+v", f)
	}
	must(t, e.svc.ClearFreshness(e.ctx, e.ed, e.page.ID))
	if f := e.fresh(e.an); f.PersonID != 0 || f.CanConfirm {
		t.Errorf("after clearing = %+v", f)
	}
	if err := e.svc.ConfirmFreshness(e.ctx, e.ed, e.page.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("confirming nothing = %v", err)
	}
}

func TestAFixedDayHasNoNextInterval(t *testing.T) {
	e := newFreshEnv(t)
	e.plan(e.owner, e.an, 0, "2026-02-01")
	must(t, e.svc.ConfirmFreshness(e.ctx, e.owner, e.page.ID))
	if f := e.fresh(e.an); f.Due != "2026-02-01" || f.CheckedAt.IsZero() {
		t.Errorf("confirming early dropped the day: %+v", f)
	}
	e.plan(e.owner, e.an, 0, "2026-01-31")
	if !e.outdated(e.an) {
		t.Error("today does not count as the day")
	}
	must(t, e.svc.ConfirmFreshness(e.ctx, e.owner, e.page.ID))
	if f := e.fresh(e.an); f.Due != "" || f.PersonID != e.an.ID || e.outdated(e.an) {
		t.Errorf("after confirming = %+v", f)
	}
}

func TestSetFreshnessRefusals(t *testing.T) {
	e := newFreshEnv(t)
	guest := e.ed
	guest.External = true
	x := e.user(t, "x@example.com")
	for name, c := range map[string]struct {
		u    auth.User
		p    FreshnessPlan
		want error
	}{
		"reader":        {e.an, FreshnessPlan{Person: e.an.Email, Months: 1}, ErrForbidden},
		"stranger":      {x, FreshnessPlan{Person: e.an.Email, Months: 1}, ErrNotFound},
		"guest":         {guest, FreshnessPlan{Person: e.an.Email, Months: 1}, ErrNotFound},
		"no access":     {e.owner, FreshnessPlan{Person: x.Email, Months: 1}, ErrInvalid},
		"nobody":        {e.owner, FreshnessPlan{Months: 1}, ErrInvalid},
		"two months":    {e.owner, FreshnessPlan{Person: e.an.Email, Months: 2}, ErrInvalid},
		"no day":        {e.owner, FreshnessPlan{Person: e.an.Email}, ErrInvalid},
		"yesterday":     {e.owner, FreshnessPlan{Person: e.an.Email, Day: "2026-01-30"}, ErrInvalid},
		"both together": {e.owner, FreshnessPlan{Person: e.an.Email, Months: 1, Day: "2026-05-01"}, ErrInvalid},
	} {
		if err := e.svc.SetFreshness(e.ctx, c.u, e.page.ID, c.p); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := e.svc.FreshnessOf(e.ctx, guest, e.page.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a guest reads it: %v", err)
	}
}

func TestReviewDayTellsOnePersonOnce(t *testing.T) {
	e := newFreshEnv(t)
	e.plan(e.owner, e.an, 1, "")
	sweep := func(what string, want ...string) {
		t.Helper()
		e.sent = nil
		must(t, e.svc.SweepFreshness(e.ctx))
		must(t, e.svc.SweepFreshness(e.ctx))
		if !slices.Equal(e.sent, want) {
			t.Errorf("%s: told %v, want %v", what, e.sent, want)
		}
	}
	an, owner, binh := fmt.Sprint(e.an.ID), fmt.Sprint(e.owner.ID), fmt.Sprint(e.binh.ID)
	at := func(m time.Month, d, h int) { e.clock.t = time.Date(2026, m, d, h, 0, 0, 0, time.Local) }
	sweep("the first day")
	at(2, 28, 7)
	sweep("before the morning")
	at(2, 28, 8)
	e.down = errors.New("down")
	if err := e.svc.SweepFreshness(e.ctx); !errors.Is(err, e.down) {
		t.Errorf("a failed notice = %v", err)
	}
	e.down = nil
	sweep("the day", an)
	at(3, 1, 9)
	sweep("the day after")
	e.plan(e.owner, e.an, 1, "")
	sweep("saved again without a change")
	if e.fresh(e.an).Due != "2026-02-28" {
		t.Error("saving the same interval moved the day")
	}
	e.plan(e.owner, e.binh, 1, "")
	sweep("another person", binh)
	must(t, e.svc.ConfirmFreshness(e.ctx, e.owner, e.page.ID))
	must(t, e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.binh.Email))
	if f := e.fresh(e.owner); f.PersonID != e.owner.ID || !f.Replaced {
		t.Errorf("the owner does not stand in: %+v", f)
	}
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	at(4, 1, 9)
	sweep("in the trash")
	must(t, e.svc.Restore(e.ctx, e.owner, e.page.ID, ""))
	sweep("restored", owner)
}

func (e *readEnv) told() string {
	e.t.Helper()
	e.sent = nil
	must(e.t, e.svc.SweepFreshness(e.ctx))
	must(e.t, e.svc.SweepFreshness(e.ctx))
	return fmt.Sprint(e.sent)
}

func TestReviewDayWaitsForAMemberWhenTheOwnerLeft(t *testing.T) {
	e := newFreshEnv(t)
	e.plan(e.owner, e.owner, 0, "2026-01-31")
	must(t, e.users.RemoveAllowed(e.ctx, e.owner.Email))
	if got := e.told(); got != "[]" {
		t.Errorf("told %s after the owner left", got)
	}
	f := e.fresh(e.ed)
	if !f.Planned || f.PersonID != 0 || f.Person != "" || f.Due != "2026-01-31" || !f.CanConfirm {
		t.Errorf("nobody in charge = %+v", f)
	}
	if e.fresh(e.an).CanConfirm {
		t.Error("a reader may confirm")
	}
	e.exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, e.ed.ID, e.page.ID)
	if got, want := e.told(), fmt.Sprintf("[%d]", e.ed.ID); got != want {
		t.Errorf("after a handover told %s, want %s", got, want)
	}
	must(t, e.svc.ConfirmFreshness(e.ctx, e.ed, e.page.ID))
}

func TestReviewDayTellsAStandInOnce(t *testing.T) {
	e := newFreshEnv(t)
	e.plan(e.owner, e.an, 0, "2026-01-31")
	step := func(what string, want ...int64) {
		t.Helper()
		if got := e.told(); got != fmt.Sprint(want) {
			t.Errorf("%s: told %s, want %v", what, got, want)
		}
	}
	step("the day", e.an.ID)
	must(t, e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.an.Email))
	step("the owner stands in", e.owner.ID)
	must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.an.Email, RoleView))
	step("the person is back")
	must(t, e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.an.Email))
	step("the owner stands in again")
	e.exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, e.ed.ID, e.page.ID)
	step("a new owner", e.ed.ID)
}

func TestOutdatedFilterWorksWithParts(t *testing.T) {
	e := newFreshEnv(t)
	var want []string
	for i := range 5 {
		p := e.create(t, e.owner, fmt.Sprintf("Trang %d", i))
		day := "2026-01-31"
		if i%2 == 1 {
			day = "2026-02-01"
		} else {
			want = append(want, p.ID)
		}
		must(t, e.svc.SetFreshness(e.ctx, e.owner, p.ID, FreshnessPlan{Person: e.owner.Email, Day: day}))
	}
	var got []string
	part, parts := Part{Limit: 2}, 0
	for {
		l, next, err := e.svc.ListPart(e.ctx, e.owner, ListFilter{Tab: TabMine, Outdated: true}, part)
		must(t, err)
		for _, p := range l {
			got = append(got, p.ID)
		}
		if parts++; next == "" {
			break
		}
		part.After = next
	}
	slices.Sort(got)
	slices.Sort(want)
	if parts != 2 || !slices.Equal(got, want) {
		t.Errorf("%d parts, %v, want %v", parts, got, want)
	}
	f, err := ParseFilter(ListFilter{Tab: TabMine, Outdated: true}.Values())
	if err != nil || !f.Outdated || !f.Narrowed() {
		t.Errorf("filter = %+v %v", f, err)
	}
	must(t, e.svc.Delete(e.ctx, e.owner, want[0]))
	if l, err := e.svc.List(e.ctx, e.owner, ListFilter{Tab: TabTrash}); err != nil || len(l) != 1 || l[0].Outdated {
		t.Errorf("in the trash = %+v %v", l, err)
	}
	guest := e.owner
	guest.External = true
	if l, err := e.svc.List(e.ctx, guest, ListFilter{Tab: TabAll}); err != nil || slices.ContainsFunc(l, func(p Page) bool { return p.Outdated }) {
		t.Errorf("a guest sees the badge: %v", err)
	}
	if l, err := e.svc.List(e.ctx, guest, ListFilter{Tab: TabAll, Outdated: true}); err != nil || len(l) != 0 {
		t.Errorf("the filter tells a guest: %+v %v", l, err)
	}
}

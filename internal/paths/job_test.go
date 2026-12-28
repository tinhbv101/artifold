package paths

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/live/form"
)

func TestOneReminderTheDayBefore(t *testing.T) {
	for name, c := range map[string]struct {
		zone *time.Location
		from string
		due  string
		at   string
	}{
		"plus seven, year end":  {ict, "2026-12-28T00:05", "2027-01-01", "2026-12-31T08:00"},
		"utc, just after night": {time.UTC, "2026-12-28T00:05", "2027-01-01", "2026-12-31T08:00"},
		"month end":             {ict, "2027-02-27T00:01", "2027-03-01", "2027-02-28T08:00"},
	} {
		t.Run(name, func(t *testing.T) {
			at := func(s string) time.Time {
				v, err := time.ParseInLocation("2006-01-02T15:04", s, c.zone)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			e := newEnvAt(t, at(c.from))
			p := e.path(e.an, 0, e.page(e.an, "A", e.binh))
			e.assign(e.an, p.ID, c.due, e.binh)
			e.now = at(c.at).Add(-time.Minute)
			e.check(e.SendReminders(ctx))
			if e.pushed != 1 {
				t.Fatalf("%d pushed before the time", e.pushed)
			}
			e.now = at(c.at)
			e.check(e.SendReminders(ctx))
			e.check(e.SendReminders(ctx))
			if e.pushed != 2 || strings.Count(e.told(e.binh), "còn bước chưa xong") != 1 {
				t.Errorf("%d pushed: %s", e.pushed, e.told(e.binh))
			}
		})
	}
}

func TestNoReminderWithoutAReason(t *testing.T) {
	e := newEnv(t)
	a, shut, q := e.page(e.an, "A", e.binh), e.page(e.an, "K"), e.quiz(e.an, "Q", e.binh)
	done, closed, after, today, quiz := e.path(e.an, 0, a), e.path(e.an, 0, shut), e.path(e.an, 0, a), e.path(e.an, 0, a), e.path(e.an, 0)
	quiz, err := e.Update(ctx, e.an, quiz.ID, Patch{Steps: []StepInput{{PageID: q, Quiz: yes(true)}}})
	e.check(err)
	for _, p := range []Path{done, closed, quiz} {
		e.assign(e.an, p.ID, "2026-12-30", e.binh)
	}
	e.assign(e.an, today.ID, "2026-12-28", e.binh)
	_, err = e.Tick(ctx, e.binh, done.ID, done.Steps[0].ID, true)
	e.check(err)
	e.result(e.binh, q, form.ResultPassed)
	sent := e.pushed
	e.now = time.Date(2026, 12, 29, 9, 0, 0, 0, ict)
	e.check(e.SendReminders(ctx))
	if e.pushed != sent {
		t.Errorf("told of something done, closed or due today: %s", e.told(e.binh))
	}
	e.now = time.Date(2026, 12, 28, 10, 0, 0, 0, ict)
	_, err = e.Tick(ctx, e.binh, done.ID, done.Steps[0].ID, false)
	e.check(err)
	e.assign(e.an, after.ID, "2026-12-30", e.binh)
	sent = e.pushed
	e.now = time.Date(2027, 1, 2, 9, 0, 0, 0, ict)
	e.check(e.SendReminders(ctx))
	if e.pushed != sent {
		t.Error("told after the day, once the server was back")
	}
}

func TestANewDayGetsItsOwnReminder(t *testing.T) {
	e := newEnv(t)
	p := e.path(e.an, 0, e.page(e.an, "A", e.binh))
	e.assign(e.an, p.ID, "2026-12-30", e.binh)
	e.assign(e.an, p.ID, "2027-01-05", e.binh)
	e.now = time.Date(2026, 12, 29, 9, 0, 0, 0, ict)
	e.check(e.SendReminders(ctx))
	if e.pushed != 1 {
		t.Errorf("%d pushed for a day that moved", e.pushed)
	}
	e.now = time.Date(2027, 1, 5, 7, 0, 0, 0, ict)
	e.check(e.SendReminders(ctx))
	if e.pushed != 2 {
		t.Errorf("%d pushed on the day itself after a pause", e.pushed)
	}
}

func TestOneBrokenPathDoesNotHoldUpTheOthers(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh, e.chi)
	bad, good := e.path(e.an, 0, a), e.path(e.an, 0, a)
	if bad.ID > good.ID {
		bad, good = good, bad
	}
	e.assign(e.an, bad.ID, "2026-12-30", e.binh)
	e.assign(e.an, good.ID, "2026-12-30", e.chi)
	e.exec(`CREATE TRIGGER broken BEFORE INSERT ON notifications WHEN new.user_id = ` + strconv.FormatInt(e.binh.ID, 10) + ` BEGIN SELECT RAISE(ABORT, 'broken'); END`)
	e.now = time.Date(2026, 12, 29, 9, 0, 0, 0, ict)
	sent := e.pushed
	if err := e.SendReminders(ctx); err == nil || strings.Contains(err.Error(), "Người mới") {
		t.Errorf("error = %v", err)
	}
	if e.pushed != sent+1 || !strings.Contains(e.told(e.chi), "còn bước") {
		t.Errorf("the other path told nobody: %q", e.told(e.chi))
	}
	e.exec(`DROP TRIGGER broken`)
	e.check(e.SendReminders(ctx))
	if e.pushed != sent+2 {
		t.Error("the failed one was not tried again")
	}
}

func TestTheJobForgetsOldSends(t *testing.T) {
	e := newEnv(t)
	p := e.path(e.an, 0, e.page(e.an, "A", e.binh))
	e.assign(e.an, p.ID, "", e.binh)
	e.now = e.now.Add(25 * time.Hour)
	e.check(e.SendReminders(ctx))
	var n int
	e.check(e.d.QueryRow(`SELECT count(*) FROM path_sent`).Scan(&n))
	if n != 0 {
		t.Errorf("%d old sends are kept", n)
	}
}

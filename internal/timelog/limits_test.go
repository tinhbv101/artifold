package timelog

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestTheClockCountsTowardsTheDay(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	for range MaxPerDay {
		e.add(an, board, "k0", 0.25, "", "")
	}
	c, err := e.Start(ctx, an, board, "k0")
	e.must(err)
	e.now = e.now.Add(time.Hour)
	_, err = e.Stop(ctx, an, c.ID, 0, "")
	e.refused("one more on a full day", err, pages.ErrInvalid)
	if got, _ := e.Clock(ctx, an); got == nil || got.ID != c.ID {
		t.Fatal("the clock is lost")
	}
	w := e.week(an, "")
	e.must(e.Delete(ctx, an, w.Entries[0].ID))
	if x, err := e.Stop(ctx, an, c.ID, 0, ""); err != nil || x.Hours != 100 {
		t.Errorf("after making room = %+v %v", x, err)
	}
	if 7*MaxPerDay > MaxListed {
		t.Error("a week no longer fits in its list and its CSV")
	}
}

func TestADayHasAtMost24Hours(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	x := e.add(an, board, "k0", 20, "", "")
	full := func(what string, err error) {
		t.Helper()
		e.refused(what, err, pages.ErrInvalid)
		if err != nil && !strings.Contains(err.Error(), "24 giờ") {
			t.Errorf("%s = %v", what, err)
		}
	}
	_, err := e.Add(ctx, an, Input{Page: board, Card: "k0", Hours: 4.01})
	full("adding", err)
	e.add(an, board, "k0", 2, "", "")
	hours, today := 22.01, "2027-01-01"
	full("changing", e.change(an, x.ID, Patch{Hours: &hours}))
	hours = 22
	e.must(e.change(an, x.ID, Patch{Hours: &hours}))
	other := e.add(an, board, "k0", 24, "2026-12-31", "")
	full("moving to the day", e.change(an, other.ID, Patch{Day: &today}))
	hours = 19
	e.must(e.change(an, x.ID, Patch{Hours: &hours}))

	c, err := e.Start(ctx, an, board, "k0")
	e.must(err)
	e.now = e.now.Add(5 * time.Hour)
	_, err = e.Stop(ctx, an, c.ID, 0, "")
	full("stopping", err)
	_, err = e.Stop(ctx, an, c.ID, 3.5, "")
	full("stopping with too many hours", err)
	if got, _ := e.Clock(ctx, an); got == nil || got.ID != c.ID {
		t.Fatal("the clock is lost")
	}
	if got, err := e.Stop(ctx, an, c.ID, 3, "đúng"); err != nil || got.Hours != 300 {
		t.Errorf("the right duration = %+v %v", got, err)
	}
	if w := e.week(an, ""); w.Days[4] != MaxHours {
		t.Errorf("the day = %v", w.Days[4])
	}
}

func TestAServerClockThatMovedBackWritesNoFutureDay(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	for _, zone := range []*time.Location{ict, time.UTC} {
		e.now = time.Date(2027, 1, 1, 0, 5, 0, 0, zone)
		c, err := e.Start(ctx, an, board, "k0")
		e.must(err)
		e.now = e.now.Add(-10 * time.Minute)
		if x, err := e.Stop(ctx, an, c.ID, 1, ""); err != nil || x.Day != "2026-12-31" {
			t.Errorf("%v: stopped = %+v %v", zone, x, err)
		}
	}
}

func TestASecondStopWithOtherValuesIsRefused(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	c, err := e.Start(ctx, an, board, "k0")
	e.must(err)
	first, err := e.Stop(ctx, an, c.ID, 2, "một")
	e.must(err)
	for _, x := range []struct {
		hours float64
		note  string
		same  bool
	}{{0, "", true}, {2, "một", true}, {2, "", true}, {0, " một ", true}, {7, "hai", false}, {7, "một", false}, {2, "hai", false}, {0, "hai", false}} {
		got, err := e.Stop(ctx, an, c.ID, x.hours, x.note)
		if x.same {
			if err != nil || !reflect.DeepEqual(got, first) {
				t.Errorf("%+v = %+v %v", x, got, err)
			}
			continue
		}
		var gone *StoppedError
		if !errors.As(err, &gone) || !reflect.DeepEqual(gone.Saved, first) || !strings.Contains(err.Error(), "2 giờ") || !strings.Contains(err.Error(), "một") {
			t.Errorf("%+v = %+v %v", x, got, err)
		}
	}
	if w := e.week(an, ""); w.Total != 200 || w.Entries[0].Note != "một" {
		t.Errorf("week = %+v", w)
	}
}

func TestJoinedEmojiAreAllowedInNotes(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	const note = "họp 👨‍👩‍👧 ❤️"
	if x, err := e.Add(ctx, an, Input{Page: board, Card: "k0", Hours: 1, Note: note}); err != nil || x.Note != note {
		t.Errorf("note = %q %v", x.Note, err)
	}
	if x, err := e.Add(ctx, an, Input{Page: board, Card: "k0", Hours: 1, Note: " \u200d \u200d"}); err != nil || x.Note != "" {
		t.Errorf("a note of joiners = %q %v", x.Note, err)
	}
	for _, hidden := range []string{"a\u202eb", "a\u200fb", "a\u200bb"} {
		_, err := e.Add(ctx, an, Input{Page: board, Card: "k0", Hours: 1, Note: hidden})
		e.refused("a hidden character", err, pages.ErrInvalid)
	}
}

func TestTheReportOfABoardNeverWalksSealedEntries(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	board := e.board(an, "B", `"title":"Việc"`)
	rows, err := e.db.Query(`EXPLAIN QUERY PLAN `+boardSums, board, an.ID, "2027-01-01", "2027-01-07")
	e.must(err)
	steps, err := collect(rows, nil, func(x *Entry) []any { return []any{new(int), new(int), new(int), &x.Note} })
	e.must(err)
	if !slices.ContainsFunc(steps, func(s Entry) bool {
		return strings.Contains(s.Note, "time_log_page (page_id=? AND sealed=? AND day>? AND day<?)")
	}) {
		t.Errorf("plan = %+v", steps)
	}
}

func TestTheCardDialogNeverWalksTheEntriesOfOthers(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	board := e.board(an, "B", `"title":"Việc"`)
	_, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3000)
		INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, created_at) SELECT 'x' || i, ?, ?, 'k0', '2027-01-01', 25, 1 FROM n`, an.ID, board)
	e.must(err)
	for _, stats := range []string{`SELECT 1`, `ANALYZE`} {
		_, err := e.db.Exec(stats)
		e.must(err)
		for name, query := range map[string]string{"sum": cardSum, "entries": ownQuery(ownCard)} {
			rows, err := e.db.Query(`EXPLAIN QUERY PLAN `+query, binh.ID, board, "k0")
			e.must(err)
			steps, err := collect(rows, nil, func(x *Entry) []any { return []any{new(int), new(int), new(int), &x.Note} })
			e.must(err)
			var plan string
			for _, s := range steps {
				plan += s.Note + "\n"
			}
			if !strings.Contains(plan, "time_log_card (user_id=? AND page_id=? AND card_id=?)") || strings.Contains(plan, "SCAN time_log") {
				t.Errorf("%s after %s:\n%s", name, stats, plan)
			}
		}
	}
}

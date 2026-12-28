package teamevents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
)

const newYork = "America/New_York"

func (e *env) invitedTo(id string) string {
	e.t.Helper()
	var got string
	e.check(e.d.QueryRow(`SELECT COALESCE(group_concat(name, ' '), '') FROM (SELECT u.name FROM team_event_people p JOIN users u ON u.id = p.user_id WHERE p.event_id = ? ORDER BY u.name)`, id).Scan(&got))
	return got
}

func TestALostMembershipEndsTheInvitation(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.binh, e.em)
	g, err := e.ps.CreateGroup(ctx, e.admin, "Nhóm")
	e.check(err)
	both := e.user("both@example.com")
	for _, u := range []auth.User{e.admin, both} {
		e.check(e.ps.AddGroupMember(ctx, e.admin, g.ID, u.ID))
	}
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, 0, g.ID))
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, both.ID, 0))
	in := meeting("Riêng", e.binh.ID, e.em.ID, e.admin.ID, both.ID)
	in.Private, in.Workspace = true, ws
	ev := e.make(e.an, in)
	open := e.make(e.an, meeting("Đội", e.binh.ID, e.em.ID))

	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	want(t, "after leaving the workspace", e.invitedTo(ev.ID), "admin an both em")
	e.check(e.ps.RemoveGroupMember(ctx, e.admin, g.ID, both.ID))
	want(t, "still a member on their own", e.invitedTo(ev.ID), "admin an both em")
	e.check(e.ps.DeleteGroup(ctx, e.admin, g.ID))
	want(t, "after the group is gone", e.invitedTo(ev.ID), "an both em")
	want(t, "another event", e.invitedTo(open.ID), "an binh em")

	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	want(t, "after rejoining the workspace", e.list(e.binh, "2026-12-28", "2026-12-28"), "Đội@12-28T09:00")
	e.check(e.users.RemoveAllowed(ctx, e.em.Email))
	e.check(e.users.AddAllowed(ctx, e.em.Email))
	want(t, "after rejoining the team", e.list(e.em, "2026-12-28", "2026-12-28"), "Đội@12-28T09:00")
	want(t, "the team event", e.invitedTo(open.ID), "an binh")

	_, err = e.Update(ctx, e.an, ev.ID, Change{Workspace: ptr(int64(0))})
	e.check(err)
	want(t, "after the move to the team", e.list(e.binh, "2026-12-28", "2026-12-28"), "Đội@12-28T09:00")
}

func TestSomeoneWhoLeftDoesNotBlockAMove(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.binh)
	ev := e.make(e.an, meeting("Họp", e.binh.ID, e.em.ID))
	e.check(e.users.RemoveAllowed(ctx, e.em.Email))
	got, err := e.Update(ctx, e.an, ev.ID, Change{Workspace: &ws})
	if err != nil || got.WorkspaceID != ws || len(got.People) != 2 {
		t.Errorf("moved = %+v %v", got.People, err)
	}
}

func (e *env) clocks(u auth.User, zone, from, to string) string {
	e.t.Helper()
	loc, _ := Zone(zone)
	l, _, err := e.List(ctx, u, Query{From: from, To: to, Zone: loc})
	e.check(err)
	var out []string
	for _, ev := range l {
		out = append(out, ev.Start.In(loc).Format("01-02T15:04")+"–"+ev.End.In(loc).Format("15:04"))
	}
	return strings.Join(out, " ")
}

func TestANewTitleNeverMovesATime(t *testing.T) {
	e := newEnv(t)
	at := func(start, end string) Input {
		return Input{Title: "Trực", Start: start, End: end, Zone: newYork, People: []int64{e.binh.ID}, Repeat: Repeat{Every: Weekly, Times: 4}}
	}
	ev := e.make(e.an, at("2027-03-07T02:30", "2027-03-07T03:30"))
	next, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-03-14", Scope: Following, Title: ptr("Trực đêm")})
	e.check(err)
	want(t, "a start in the skipped hour", e.clocks(e.an, newYork, "2027-03-01", "2027-04-30"), "03-07T02:30–03:30 03-14T03:30–04:30 03-21T02:30–03:30 03-28T02:30–03:30")
	_, err = e.Update(ctx, e.an, next.ID, Change{Day: "2027-03-14", Scope: Following, Note: ptr("x"), Start: ptr("2027-03-14T03:30")})
	e.check(err)
	want(t, "the same start sent back", e.clocks(e.an, newYork, "2027-03-15", "2027-04-30"), "03-21T02:30–03:30 03-28T02:30–03:30")
}

func TestANightShiftEndsAtItsClockTime(t *testing.T) {
	e := newEnv(t)
	for _, first := range []string{"2027-03-06", "2027-03-13"} {
		in := Input{Title: "Ca đêm", Start: first + "T22:00", End: date(first).AddDate(0, 0, 1).Format(time.DateOnly) + "T06:00", Zone: newYork, Repeat: Repeat{Every: Weekly, Until: "2027-03-20"}}
		ev := e.make(e.an, in)
		wanted := "03-13T22:00–06:00 03-20T22:00–06:00"
		want(t, "from "+first, e.clocks(e.an, newYork, "2027-03-13", "2027-03-31"), wanted)
		_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-03-13", Scope: Following, Title: ptr("Ca")})
		e.check(err)
		want(t, "after a new title", e.clocks(e.an, newYork, "2027-03-13", "2027-03-31"), wanted)
		_, err = e.d.Exec(`DELETE FROM team_events`)
		e.check(err)
	}
}

func TestExceptionsStayUnlessTimeOrRepeatChanges(t *testing.T) {
	for _, from := range []string{"2026-12-28", "2027-01-04"} {
		e := newEnv(t)
		ev := e.make(e.an, weekly("Họp", e.binh.ID))
		e.check(e.Answer(ctx, e.binh, ev.ID, Yes))
		_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-11", Scope: One, Start: ptr("2027-01-12T15:00")})
		e.check(err)
		e.check(e.Cancel(ctx, e.an, ev.ID, "2027-01-18", One, nil))
		base := e.stored()
		rest := "Họp@01-12T15:00 Họp@01-25T09:00 Họp@02-01T09:00"
		next, err := e.Update(ctx, e.an, ev.ID, Change{Day: from, Scope: Following, Note: ptr("x"), Repeat: &Repeat{Every: Weekly, Until: "2027-02-05"}})
		e.check(err)
		want(t, "after a new note", e.list(e.binh, "2027-01-05", "2027-03-01"), rest)
		if e.stored() != base {
			t.Error("a new note told people")
		}
		next, err = e.Update(ctx, e.an, next.ID, Change{Day: from, Scope: Following, Place: ptr("Phòng 2")})
		e.check(err)
		want(t, "after a new place", e.list(e.binh, "2027-01-05", "2027-03-01"), rest)
		if e.stored() != base+1 {
			t.Errorf("a new place: %d notes", e.stored()-base)
		}
		e.check(e.Answer(ctx, e.binh, next.ID, Yes))
		e.check(e.notes.MarkRead(ctx, e.binh.ID, nil))
		next, err = e.Update(ctx, e.an, next.ID, Change{Day: from, Scope: Following, Repeat: &Repeat{Every: Weekly, Until: "2027-01-31"}})
		e.check(err)
		want(t, "after a new end", e.list(e.binh, "2027-01-05", "2027-03-01"), "Họp@01-11T09:00 Họp@01-18T09:00 Họp@01-25T09:00")
		got, err := e.Get(ctx, e.binh, next.ID, "")
		if err != nil || got.Answer != Yes || e.stored() != base+2 {
			t.Errorf("a new end: answer %q %v, %d notes", got.Answer, err, e.stored()-base)
		}
	}
}

func TestMakingPrivateDoesNotNameAClosedPage(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp")
	in.Page = e.page(e.an, "Kín")
	ev := e.make(e.an, in)
	got, err := e.Update(ctx, e.admin, ev.ID, Change{Private: ptr(true)})
	if err != nil || got.PageID != "" || got.PageTitle != "" {
		t.Errorf("page = %q %q %v", got.PageID, got.PageTitle, err)
	}
}

func TestAHiddenCancellationStaysHidden(t *testing.T) {
	e := newEnv(t)
	in := weekly("Riêng", e.binh.ID, e.em.ID)
	in.Private = true
	ev := e.make(e.an, in)
	e.check(e.Cancel(ctx, e.an, ev.ID, "2027-01-04", One, nil))
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2026-12-28", Scope: Following, People: ptr([]int64{e.em.ID})})
	e.check(err)
	want(t, "taken off", e.told(e.binh), "")
	e.check(e.Cancel(ctx, e.an, ev.ID, "2026-12-28", Following, nil))
	want(t, "after the end of the event", e.told(e.binh), "")
	if told := e.told(e.em); !strings.Contains(told, "đã huỷ “Riêng” từ") {
		t.Errorf("the invited are told %q", told)
	}
}

func TestChangesInARowLeaveOneUnreadNote(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp", e.binh.ID))
	for i := range 5 {
		_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2026-12-28", Scope: Following, Place: ptr(fmt.Sprint("Phòng ", i))})
		e.check(err)
		_, err = e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-04", Scope: One, Start: ptr(fmt.Sprintf("2027-01-04T1%d:00", i))})
		e.check(err)
	}
	if n := e.stored(); n != 3 {
		t.Errorf("%d notes, want an invitation, a change and a move:\n%s", n, e.told(e.binh))
	}
	e.check(e.notes.MarkRead(ctx, e.binh.ID, nil))
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2026-12-28", Scope: Following, Place: ptr("Phòng 9")})
	e.check(err)
	if n := e.stored(); n != 4 {
		t.Errorf("%d notes, a read one must stay", n)
	}
}

func TestAnAdministratorIsNotToldHowManyEventsTheAuthorHas(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp"))
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO team_events(id, title, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at, author_id, private)
		SELECT 'x' || i, 'x', 'UTC', 1830000000, 1830003600, '2027-12-28', 1830000000, 1830003600, 1, ?, 1 FROM n`, MaxOwn, e.an.ID)
	e.check(err)
	change := Change{Day: "2027-01-11", Scope: Following, Title: ptr("Mới")}
	if _, err := e.Update(ctx, e.an, ev.ID, change); err == nil {
		t.Error("the author passes the limit")
	}
	_, err = e.Update(ctx, e.admin, ev.ID, change)
	e.check(err)
}

func TestABrokenEventBreaksNoList(t *testing.T) {
	e := newEnv(t)
	in := meeting("Hỏng", e.binh.ID)
	in.Remind = 60
	bad := e.make(e.an, in)
	in.Title = "Lành"
	e.make(e.an, in)
	for _, damage := range []string{`zone = 'Mars/Base'`, `zone = 'UTC', start_at = 'x'`} {
		_, err := e.d.Exec(`UPDATE team_events SET `+damage+` WHERE id = ?`, bad.ID)
		e.check(err)
		want(t, damage, e.list(e.binh, "2026-12-28", "2026-12-28"), "Lành@12-28T09:00")
	}
	base := e.stored()
	e.now = time.Date(2026, 12, 28, 8, 5, 0, 0, ict)
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO team_events(id, title, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at, remind, remind_at)
		SELECT 'x' || i, 'x', 'Mars/Base', 1, 2, '1970-01-01', 1, 2, 1, 10, 1 FROM n`, remindAtOnce)
	e.check(err)
	limited, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	e.check(e.SendReminders(limited))
	if got := e.stored() - base; got != 2 {
		t.Errorf("%d reminders beside the broken events, want 2", got)
	}
}

func TestZoneNamesOfOneMachineAreRefused(t *testing.T) {
	for _, name := range []string{"posixrules", "localtime", "posix/Asia/Tokyo", "right/Asia/Tokyo", "asia/tokyo"} {
		if _, ok := Zone(name); ok {
			t.Errorf("%s is taken", name)
		}
	}
}

func TestTheAuditLogDoesNotTellCancelledFromPrivate(t *testing.T) {
	e := newEnv(t)
	last := func() string {
		t.Helper()
		if len(e.audited) == 0 {
			t.Fatal("nothing logged")
		}
		return strings.Split(e.audited[len(e.audited)-1], " ")[0]
	}
	for _, c := range []struct {
		day, want string
	}{{"2026-12-28", "event_delete"}, {"2027-01-11", "event_edit"}} {
		one, two := e.make(e.an, weekly("A")), e.make(e.an, weekly("A"))
		e.check(e.Cancel(ctx, e.an, one.ID, c.day, Following, nil))
		want(t, "cancelled from "+c.day, last(), c.want)
		cancelled := strings.ReplaceAll(e.audited[len(e.audited)-1], one.ID, "ID")
		_, err := e.Update(ctx, e.an, two.ID, Change{Day: c.day, Scope: Following, Private: ptr(true)})
		e.check(err)
		want(t, "private from "+c.day, strings.ReplaceAll(e.audited[len(e.audited)-1], two.ID, "ID"), cancelled)
	}
	ev := e.make(e.an, weekly("A"))
	e.check(e.Cancel(ctx, e.an, ev.ID, "2027-01-04", One, nil))
	want(t, "one occurrence cancelled", last(), "event_edit")
}

func TestBusyInsideATransactionSaysWhereItStops(t *testing.T) {
	e := newEnv(t)
	for i := range 3 {
		e.make(e.an, Input{Title: "x", Start: fmt.Sprintf("2026-12-28T0%d:00", i), End: fmt.Sprintf("2026-12-28T0%d:30", i), Repeat: Repeat{Every: Daily, Times: 300}, People: []int64{e.binh.ID}})
	}
	tx, err := e.d.BeginTx(ctx, nil)
	e.check(err)
	defer tx.Rollback()
	limited, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, ict)
	to := from.AddDate(0, 0, 300)
	spans, until, err := e.Busy(limited, tx, e.binh.ID, from, to)
	e.check(err)
	if wanted := from.AddDate(0, 0, 166).Add(2 * time.Hour); !until.Equal(wanted) || len(spans) != MaxListed+1 {
		t.Fatalf("%d spans until %s, want %s", len(spans), until, wanted)
	}
	if last := spans[MaxListed]; !last.Start.Equal(until) || !last.End.Equal(to) {
		t.Errorf("the unknown rest is offered as free: %+v", last)
	}
	if _, _, err := e.Busy(limited, tx, e.binh.ID, from, from.AddDate(2, 0, 0)); err == nil {
		t.Error("two years at once")
	}
}

func TestABrokenChangeBreaksNoList(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp"))
	_, err := e.d.Exec(`INSERT INTO team_event_changes(event_id, day, start_at, end_at) VALUES (?, '2027-01-04', 'x', 'y'), (?, 'x', 1, 2)`, ev.ID, ev.ID)
	e.check(err)
	want(t, "list", e.list(e.an, "2026-12-28", "2027-01-05"), "Họp@12-28T09:00 Họp@01-04T09:00")
}

func TestSixPushesAnHourForChangesOfOneEvent(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp", e.binh.ID))
	other := e.make(e.an, weekly("Khác", e.binh.ID))
	id, day := ev.ID, "2026-12-28"
	place := func(event, day, to string) string {
		t.Helper()
		got, err := e.Update(ctx, e.an, event, Change{Day: day, Scope: Following, Place: &to})
		e.check(err)
		return got.ID
	}
	pushes := func(what string, wanted int, do func()) {
		t.Helper()
		before := e.pushed
		do()
		if got := e.pushed - before; got != wanted {
			t.Errorf("%s: %d pushes, want %d", what, got, wanted)
		}
	}
	pushes("ten changes and moves", 6, func() {
		for i := range 5 {
			place(id, day, fmt.Sprint("Phòng ", i))
			_, err := e.Update(ctx, e.an, id, Change{Day: "2027-01-04", Scope: One, Start: ptr(fmt.Sprintf("2027-01-04T1%d:00", i))})
			e.check(err)
		}
	})
	if told := e.told(e.binh); !strings.Contains(told, "sang 14:00 04/01/2027") {
		t.Errorf("the inbox is behind: %s", told)
	}
	pushes("another event", 1, func() { place(other.ID, day, "P") })
	pushes("the rest as a new series", 0, func() { id, day = place(id, "2027-01-04", "Q"), "2027-01-04" })
	pushes("a new person", 1, func() {
		_, err := e.Update(ctx, e.an, id, Change{Day: day, Scope: Following, People: ptr([]int64{e.binh.ID, e.em.ID})})
		e.check(err)
	})
	pushes("only the new person's", 1, func() { place(id, day, "R") })
	e.now = e.now.Add(time.Hour)
	pushes("an hour later", 2, func() { place(id, day, "S") })
	for i := range 6 {
		place(id, day, fmt.Sprint("T", i))
	}
	pushes("a cancellation", 2, func() { e.check(e.Cancel(ctx, e.an, id, day, Following, nil)) })
}

func TestMovingOnlyTheStartOverMidnight(t *testing.T) {
	for _, c := range []struct {
		name, start, end, moved string
		repeat                  Repeat
		from, to, want          string
	}{
		{"past midnight", "2027-01-01T22:00", "2027-01-02T06:00", "2027-01-02T01:00", Repeat{Every: Weekly, Times: 3}, "2027-01-01", "2027-01-31",
			"01-02T01:00–01-02T06:00 01-09T01:00–01-09T06:00 01-16T01:00–01-16T06:00"},
		{"before midnight, over a clock change", "2027-03-06T01:00", "2027-03-06T06:00", "2027-03-05T22:00", Repeat{Every: Weekly, On: []string{"sat"}, Times: 3}, "2027-03-01", "2027-03-31",
			"03-05T22:00–03-06T06:00 03-12T22:00–03-13T06:00 03-19T22:00–03-20T06:00"},
		{"before midnight, into the night of a clock change", "2027-03-07T01:00", "2027-03-07T06:00", "2027-03-06T22:00", Repeat{Every: Weekly, Times: 3}, "2027-03-01", "2027-03-31",
			"03-06T22:00–03-07T06:00 03-13T22:00–03-14T06:00 03-20T22:00–03-21T06:00"},
		{"over a month end", "2027-01-31T22:00", "2027-02-01T06:00", "2027-02-01T01:00", Repeat{Every: Monthly, Times: 3}, "2027-01-01", "2027-05-31",
			"02-01T01:00–02-01T06:00 03-01T01:00–03-01T06:00 04-01T01:00–04-01T06:00"},
	} {
		e := newEnv(t)
		ev := e.make(e.an, Input{Title: "Ca", Start: c.start, End: c.end, Zone: newYork, Repeat: c.repeat})
		_, err := e.Update(ctx, e.an, ev.ID, Change{Day: c.start[:10], Scope: Following, Start: &c.moved, End: &c.end})
		e.check(err)
		loc, _ := Zone(newYork)
		l, _, err := e.List(ctx, e.an, Query{From: c.from, To: c.to, Zone: loc})
		e.check(err)
		var got []string
		for _, x := range l {
			got = append(got, x.Start.In(loc).Format("01-02T15:04")+"–"+x.End.In(loc).Format("01-02T15:04"))
		}
		want(t, c.name, strings.Join(got, " "), c.want)
	}

	e := newEnv(t)
	ev := e.make(e.an, Input{Title: "Trại", Start: "2027-01-29", End: "2027-01-31", AllDay: true, Repeat: Repeat{Every: Weekly, Times: 3}})
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-29", Scope: Following, Start: ptr("2027-01-30"), End: ptr("2027-01-31")})
	e.check(err)
	l, _, err := e.List(ctx, e.an, Query{From: "2027-01-01", To: "2027-02-28", Zone: ict})
	e.check(err)
	var got []string
	for _, x := range l {
		got = append(got, x.FromDay+"–"+x.ToDay)
	}
	want(t, "whole days", strings.Join(got, " "), "2027-01-30–2027-01-31 2027-02-06–2027-02-07 2027-02-13–2027-02-14")
}

func TestTheLastPushOfTheHourNamesNoTime(t *testing.T) {
	e := newEnv(t)
	var l pushLimit
	var last string
	for i := range pushesPerSpan + 1 {
		notes, err := notify.EventNotes(notify.EventRef{What: notify.EventMoved, ID: "x", Title: "Họp", Start: e.now.Unix(), Zone: "UTC"}, 1, []int64{2})
		e.check(err)
		out := l.allow("x", "x", notes, e.now)
		if (len(out) == 1) != (i < pushesPerSpan) {
			t.Fatalf("change %d: %d pushes", i+1, len(out))
		}
		if len(out) == 1 {
			vi := notify.EventText("vi", out[0], "An")
			if dated := strings.Contains(vi, "27/12/2026"); dated != (i < pushesPerSpan-1) {
				t.Errorf("push %d = %q", i+1, vi)
			}
			last = vi + "\n" + notify.EventText("en", out[0], "An")
		}
	}
	want(t, "the last push", last, "Sự kiện “Họp” đã thay đổi nhiều lần, hãy mở để xem giờ và nơi hiện tại\n“Họp” has changed several times; open it to see the current time and place")
}

package agenda

import (
	"context"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/teamevents"
)

func (e *env) event(u auth.User, title, start, end string, people ...int64) string {
	e.t.Helper()
	ev, err := e.meets.Create(ctx, u, teamevents.Input{Title: title, Start: start, End: end, AllDay: len(start) == 10, Zone: "Asia/Ho_Chi_Minh", People: people})
	e.check(err)
	return ev.ID
}

func names(list []Entry) string {
	var out []string
	for _, x := range list {
		if x.Kind == KindEvent {
			out = append(out, x.Day+" "+x.Title)
		}
	}
	return strings.Join(out, "\n")
}

func TestEventsInMyWork(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	e.event(an, "Đã qua", "2026-12-23T07:00", "2026-12-23T08:00", binh.ID)
	e.event(an, "Đang họp", "2026-12-23T08:30", "2026-12-23T09:30", binh.ID)
	e.event(an, "Hội thảo", "2026-12-21", "2026-12-24", binh.ID)
	e.event(an, "Chủ nhật", "2026-12-27T09:00", "2026-12-27T10:00", binh.ID)
	e.event(an, "Tuần sau", "2026-12-28T09:00", "2026-12-28T10:00", binh.ID)
	e.event(an, "Không mời Bình", "2026-12-23T15:00", "2026-12-23T16:00")
	e.check(e.meets.Answer(ctx, binh, e.event(an, "Từ chối", "2026-12-23T15:00", "2026-12-23T16:00", binh.ID), teamevents.No))
	l, err := e.Mine(ctx, binh, "", ict)
	e.check(err)
	if got, want := names(l.Entries), "2026-12-23 Hội thảo\n2026-12-23 Đang họp\n2026-12-27 Chủ nhật"; got != want {
		t.Errorf("events:\n%s\nwant:\n%s", got, want)
	}
	if g := l.Entries[0].Group(l.Today); g != GroupToday {
		t.Errorf("an event under way is %s", g)
	}
	if l, err = e.Mine(ctx, binh, KindCard, ict); err != nil || len(l.Entries) != 0 {
		t.Errorf("cards only = %+v %v", l.Entries, err)
	}
}

func TestMyWorkForOldClientsKeepsItsItems(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	id := e.event(an, "Họp", "2026-12-23T15:00", "2026-12-23T16:00", binh.ID)
	for _, kind := range []string{"", KindEvent} {
		w, err := e.Work(ctx, binh, kind, "Asia/Ho_Chi_Minh", "https://app.example.test", true)
		if err != nil || len(w.Items) != 0 || len(w.Events) != 1 || w.Events[0].ID != id || w.Events[0].Start != "2026-12-23T15:00:00+07:00" ||
			w.Events[0].URL != "https://app.example.test/calendar/events/"+id+"?day=2026-12-23" {
			t.Errorf("kind %q = %+v %v", kind, w, err)
		}
	}
	if w, err := e.Work(ctx, binh, KindCard, "", "", true); err != nil || w.Events == nil || len(w.Events) != 0 {
		t.Errorf("cards only = %+v %v", w, err)
	}
}

func TestEventsInTheCalendar(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	e.event(an, "Mời Bình", "2026-12-23T15:00", "2026-12-23T16:00", binh.ID)
	e.event(an, "Nửa đêm", "2026-12-31T23:00", "2027-01-01T01:00")
	hidden, err := e.meets.Create(ctx, an, teamevents.Input{Title: "Kín", Start: "2026-12-23T15:00", End: "2026-12-23T16:00", Zone: "UTC", Private: true})
	e.check(err)
	q := Range{From: "2026-12-01", To: "2026-12-31", Zone: ict}
	for _, c := range []struct {
		kind, page string
		mine       bool
		want       string
	}{
		{"", "", false, "2026-12-23 Mời Bình\n2026-12-31 Nửa đêm"}, {KindEvent, "", true, "2026-12-23 Mời Bình"}, {KindCard, "", false, ""},
	} {
		q.Kind, q.Page, q.Mine = c.kind, c.page, c.mine
		l, err := e.Range(ctx, binh, q)
		e.check(err)
		if got := names(l.Entries); got != c.want || strings.Contains(got, hidden.Title) {
			t.Errorf("%+v:\n%s", c, got)
		}
	}
	e.now = time.Date(2027, 1, 1, 0, 10, 0, 0, ict).UTC()
	l, err := e.Mine(ctx, an, KindEvent, ict)
	e.check(err)
	if got := names(l.Entries); got != "2027-01-01 Nửa đêm" {
		t.Errorf("just after midnight = %q", got)
	}
}

func TestEventsTakeNoRoomFromTheRest(t *testing.T) {
	c := collector{s: newEnv(t).Service, zone: ict, own: true, waiting: true}
	for i := range MaxEntries + 10 {
		c.add(Entry{Kind: KindCard, Day: "2026-12-24", ID: strings.Repeat("x", i%7)})
		if i < 300 {
			c.add(Entry{Kind: KindEvent, Day: "2026-12-23"})
		}
	}
	l, err := c.run(ctx, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if events := strings.Count(names(l.Entries), "2026"); events != 300 || len(l.Entries) != MaxEntries+300 || !l.Partial {
		t.Errorf("%d entries with %d events, partial %v", len(l.Entries), events, l.Partial)
	}
}

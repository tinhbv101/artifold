package dailyreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

var (
	ctx   = context.Background()
	ict   = time.FixedZone("ICT", 7*3600)
	every = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
)

const saigon = "Asia/Ho_Chi_Minh"

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type env struct {
	*Service
	t                          *testing.T
	d                          *sql.DB
	users                      *auth.Store
	ps                         *pages.Service
	live                       *live.Server
	notes                      *notify.Store
	off                        *timeoff.Service
	now                        time.Time
	audited                    []string
	pushed                     []notify.Note
	admin, an, binh, chi, dung auth.User
}

func newEnv(t *testing.T) *env { return newEnvAt(t, time.Date(2026, 12, 28, 8, 0, 0, 0, ict)) }

func newEnvAt(t *testing.T, now time.Time) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, now: now}
	clock := func() time.Time { return e.now }
	const admin = "admin@example.com"
	kinds := []live.Kind{doc.Kind}
	e.users = auth.NewStore(d, admin, time.Hour, time.Now)
	audit := func(_ context.Context, _ int64, action, page string, details map[string]any) {
		b, _ := json.Marshal(details)
		e.audited = append(e.audited, action+" "+string(b))
	}
	push := func(n []notify.Note) { e.pushed = append(e.pushed, n...) }
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 5}, live.Markers(kinds), clock)
	e.ps.OnAudit(audit)
	e.live = live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{e.ps, e.users}, []byte("k"), kinds, time.Now)
	e.notes = notify.NewStore(d, clock)
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: e.ps, Notify: e.notes, AdminEmail: admin, Now: clock, Audit: audit, Push: push})
	e.off = timeoff.New(timeoff.Deps{DB: d, AdminEmail: admin, Now: clock, Notify: e.notes, Audit: audit, Push: push})
	e.Service = New(Deps{DB: d, Events: meets, TimeOff: e.off, Pages: e.ps, Live: e.live, Notify: e.notes, AdminEmail: admin, Now: clock, Push: push})
	e.admin = e.user(admin)
	e.admin.IsAdmin = true
	e.an, e.binh, e.chi, e.dung = e.user("an@example.com"), e.user("binh@example.com"), e.user("chi@example.com"), e.user("dung@example.com")
	return e
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) refuses(what string, err, want error) {
	e.t.Helper()
	if !errors.Is(err, want) {
		e.t.Errorf("%s = %v, want %v", what, err, want)
	}
}

func (e *env) user(email string) auth.User {
	e.t.Helper()
	e.check(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
	e.check(err)
	return u
}

func (e *env) workspace(name string, people ...auth.User) int64 {
	e.t.Helper()
	ws, err := e.ps.CreateWorkspace(ctx, e.admin, name)
	e.check(err)
	for _, u := range people {
		e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws.ID, u.ID, 0))
	}
	return ws.ID
}

func (e *env) at(day, clock string) {
	e.t.Helper()
	now, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, e.now.Location())
	e.check(err)
	e.now = now
}

func daily(people ...auth.User) Input {
	in := Input{Title: "Họp nhanh", Zone: saigon, Time: "09:00", Weekdays: every, Questions: []string{"Hôm qua?", "Hôm nay?"}}
	for _, u := range people {
		in.People = append(in.People, u.ID)
	}
	return in
}

func (e *env) create(u auth.User, in Input) string {
	e.t.Helper()
	r, err := e.Create(ctx, u, in)
	e.check(err)
	if r.ID == "" {
		e.t.Fatal("a report without an id")
	}
	return r.ID
}

func (e *env) get(u auth.User, id, day string) Report {
	e.t.Helper()
	r, err := e.Get(ctx, u, id, day)
	e.check(err)
	return r
}

func (e *env) run() {
	e.t.Helper()
	e.check(e.Run(ctx))
}

func (e *env) told(u auth.User) string {
	e.t.Helper()
	items, _, err := e.notes.Feed(ctx, e.ps, e.users, u.ID, 0, 50)
	e.check(err)
	var out []string
	for _, it := range items {
		out = append(out, notify.EventText("vi", it.Note, it.ActorName)+" "+notify.EventPath(it.Note))
	}
	return strings.Join(out, "\n")
}

func (e *env) asked() string {
	e.t.Helper()
	var out string
	e.check(e.d.QueryRow(`SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT a.day || ':' || u.name || CASE a.away WHEN 1 THEN ':away' ELSE '' END AS x
		FROM daily_report_answers a JOIN users u ON u.id = a.user_id ORDER BY 1)`).Scan(&out))
	return out
}

func (e *env) stored() (n int) {
	e.t.Helper()
	e.check(e.d.QueryRow(`SELECT count(*) FROM notifications`).Scan(&n))
	return n
}

func (e *env) wantAsked(when, want string) {
	e.t.Helper()
	if got := e.asked(); got != want {
		e.t.Errorf("%s asked %q, want %q", when, got, want)
	}
}

func entries(r Report) string {
	if r.Day == nil {
		return "no day"
	}
	var out []string
	for _, x := range r.Day.Entries {
		text := x.Name + ":" + strings.Join(x.Answers, "|")
		if x.Away {
			text += "(away)"
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

func set[T any](v T) *T { return &v }

func TestAskOnceAnswerAndRead(t *testing.T) {
	e := newEnv(t)
	in := daily(e.binh, e.chi, e.binh)
	in.Title = "  Họp   nhanh "
	id := e.create(e.an, in)
	r := e.get(e.an, id, "")
	if r.Title != "Họp nhanh" || !r.Mine || r.Day != nil || r.Waiting || len(r.People) != 2 || r.Time() != "09:00" || !r.Next.Equal(time.Date(2026, 12, 28, 9, 0, 0, 0, ict)) || !slices.Equal(r.Weekdays, every) {
		t.Fatalf("created = %+v", r)
	}
	e.run()
	e.wantAsked("before the hour", "")
	e.at("2026-12-28", "09:00")
	e.run()
	e.run()
	e.wantAsked("at the hour", "2026-12-28:binh 2026-12-28:chi")
	want := "Đến lúc trả lời “Họp nhanh”, sửa được tới 00:00 29/12/2026 (Asia/Ho_Chi_Minh) /daily-reports/" + id + "?day=2026-12-28"
	if got := e.told(e.binh); got != want || e.told(e.an) != "" || len(e.pushed) != 2 {
		t.Errorf("told %q, the author %q, pushed %d", got, e.told(e.an), len(e.pushed))
	}
	if r := e.get(e.binh, id, ""); !r.Waiting || r.Mine || r.Day == nil || !r.Day.Open || r.Day.Mine == nil || r.Day.Mine.Version != 0 || entries(r) != "binh: chi:" {
		t.Errorf("binh reads %+v", r)
	}
	e.refuses("no answer at all", e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{" ", ""}), pages.ErrInvalid)
	e.refuses("one answer too few", e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a"}), pages.ErrInvalid)
	e.refuses("too long", e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{strings.Repeat("ă", MaxAnswer+1), ""}), pages.ErrInvalid)
	e.refuses("a hidden character", e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a\u202eb", ""}), pages.ErrInvalid)
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"xong\r\nviệc", ""}))
	if got := e.told(e.binh); got != "" {
		t.Errorf("still told after answering: %q", got)
	}
	r = e.get(e.chi, id, "2026-12-28")
	if entries(r) != "binh:xong\nviệc| chi:" || !slices.Equal(r.Day.Questions, in.Questions) || !r.Waiting {
		t.Errorf("chi reads %s", entries(r))
	}
	e.refuses("the author who is not asked", e.Answer(ctx, e.an, id, "2026-12-28", 0, []string{"a", "b"}), pages.ErrInvalid)
	if len(e.audited) != 0 {
		t.Errorf("in the audit log: %q", e.audited)
	}
}

func TestTwoTabsDoNotOverwriteEachOther(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "10:00")
	e.run()
	const day = "2026-12-28"
	e.check(e.Answer(ctx, e.binh, id, day, 0, []string{"một", ""}))
	e.check(e.Answer(ctx, e.binh, id, day, 0, []string{"một", ""}))
	e.refuses("an old tab", e.Answer(ctx, e.binh, id, day, 0, []string{"hai", ""}), ErrStale)
	r := e.get(e.binh, id, day)
	if entries(r) != "binh:một|" || r.Day.Mine.Version != 1 {
		t.Fatalf("stored %s, version %d", entries(r), r.Day.Mine.Version)
	}
	e.check(e.Answer(ctx, e.binh, id, day, 1, []string{"hai", ""}))
	if got := entries(e.get(e.binh, id, day)); got != "binh:hai|" {
		t.Errorf("changed to %s", got)
	}
}

func TestAnswersEndWithTheDayOfTheReport(t *testing.T) {
	for _, server := range []*time.Location{time.UTC, ict} {
		e := newEnvAt(t, time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC).In(server))
		id := e.create(e.an, daily(e.binh))
		e.now = time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC).In(server)
		e.run()
		e.wantAsked("on the last day of the year", "2026-12-31:binh")
		e.now = time.Date(2026, 12, 31, 16, 59, 59, 0, time.UTC).In(server)
		e.check(e.Answer(ctx, e.binh, id, "2026-12-31", 0, []string{"a", "b"}))
		e.now = e.now.Add(time.Second)
		e.refuses("after midnight", e.Answer(ctx, e.binh, id, "2026-12-31", 1, []string{"c", "d"}), pages.ErrInvalid)
		if r := e.get(e.binh, id, ""); r.Day.Open || r.Waiting || entries(r) != "binh:a|b" {
			t.Errorf("the day after = %+v", r.Day)
		}
		e.run()
		e.wantAsked("just after midnight", "2026-12-31:binh")
		e.now = time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC).In(server)
		e.run()
		e.wantAsked("in the new year", "2026-12-31:binh 2027-01-01:binh")
		if r := e.get(e.binh, id, ""); r.Day.Day != "2027-01-01" || r.Day.Prev != "2026-12-31" || r.Day.Next != "" {
			t.Errorf("the days = %+v", r.Day)
		}
		if r := e.get(e.binh, id, "2026-12-31"); r.Day.Prev != "" || r.Day.Next != "2027-01-01" {
			t.Errorf("the days before = %+v", r.Day)
		}
	}
}

func TestAServerThatWasDown(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "23:59")
	e.run()
	e.wantAsked("late on the day", "2026-12-28:binh")
	e.at("2026-12-31", "08:59")
	e.run()
	e.wantAsked("days later, before the hour", "2026-12-28:binh")
	if got := e.told(e.binh); got != "" {
		t.Errorf("told about a day that is over: %q", got)
	}
	e.at("2026-12-31", "15:00")
	e.run()
	e.wantAsked("days later, after the hour", "2026-12-28:binh 2026-12-31:binh")
	if r := e.get(e.an, id, ""); !r.Next.Equal(time.Date(2027, 1, 1, 9, 0, 0, 0, ict)) {
		t.Errorf("next = %v", r.Next)
	}
	if e.stored() != 1 {
		t.Errorf("%d notes are kept, want the last one", e.stored())
	}
}

func TestTheHourAndTheDaysChangeOnTheSameDay(t *testing.T) {
	e := newEnv(t)
	in := daily(e.binh)
	in.Weekdays = []string{"mon", "wed"}
	id := e.create(e.an, in)
	e.at("2026-12-28", "10:00")
	_, err := e.Update(ctx, e.an, id, Patch{Title: set("Tên mới")})
	e.check(err)
	e.run()
	e.wantAsked("a new name between the hour and the job", "2026-12-28:binh")
	_, err = e.Update(ctx, e.an, id, Patch{Time: set("11:00")})
	e.check(err)
	e.at("2026-12-28", "11:30")
	e.run()
	if len(e.pushed) != 1 {
		t.Errorf("a later hour asks again: %d", len(e.pushed))
	}
	e.at("2026-12-29", "12:00")
	e.run()
	e.wantAsked("on a day that is not chosen", "2026-12-28:binh")
	r, err := e.Update(ctx, e.an, id, Patch{Weekdays: &[]string{"tue", "mon"}})
	e.check(err)
	if !slices.Equal(r.Weekdays, []string{"mon", "tue"}) {
		t.Errorf("days = %v", r.Weekdays)
	}
	e.run()
	e.wantAsked("once today is chosen", "2026-12-28:binh 2026-12-29:binh")
	_, err = e.Update(ctx, e.an, id, Patch{Weekdays: &[]string{"mon"}})
	e.check(err)
	e.check(e.Answer(ctx, e.binh, id, "2026-12-29", 0, []string{"a", ""}))
	if r := e.get(e.an, id, ""); !r.Next.Equal(time.Date(2027, 1, 4, 11, 0, 0, 0, ict)) {
		t.Errorf("next = %v", r.Next)
	}
}

func TestClockChangesAskOnceOnTheRightDay(t *testing.T) {
	for _, c := range []struct{ zone, clock, day, asks, ends string }{
		{"America/New_York", "02:30", "2027-03-14", "2027-03-14T07:30:00Z", "2027-03-15T04:00:00Z"},
		{"America/New_York", "09:00", "2027-03-14", "2027-03-14T13:00:00Z", "2027-03-15T04:00:00Z"},
		{"America/New_York", "01:30", "2027-11-07", "2027-11-07T05:30:00Z", "2027-11-08T05:00:00Z"},
		{"Africa/Cairo", "00:30", "2027-04-30", "2027-04-29T22:30:00Z", "2027-04-30T21:00:00Z"},
	} {
		asks, err := time.Parse(time.RFC3339, c.asks)
		if err != nil {
			t.Fatal(err)
		}
		ends, _ := time.Parse(time.RFC3339, c.ends)
		e := newEnvAt(t, asks.Add(-time.Minute))
		in := daily(e.binh)
		in.Zone, in.Time = c.zone, c.clock
		id := e.create(e.an, in)
		e.run()
		e.wantAsked(c.zone+" a minute before "+c.clock, "")
		for e.now = asks; e.now.Before(ends); e.now = e.now.Add(30 * time.Minute) {
			e.run()
		}
		e.wantAsked(c.zone+" at "+c.clock, c.day+":binh")
		e.now = ends.Add(-time.Second)
		if r := e.get(e.binh, id, c.day); !r.Day.Open || !r.Day.Ends.Equal(ends) {
			t.Errorf("%s ends %v, want %v", c.day, r.Day.Ends, ends)
		}
	}
}

func TestPeopleWhoAreAwayAreNotAsked(t *testing.T) {
	e := newEnv(t)
	away := func(u auth.User, from, to string, part timeoff.Part) {
		t.Helper()
		_, err := e.off.Save(ctx, u, timeoff.Input{From: from, To: to, Part: part})
		e.check(err)
	}
	id := e.create(e.an, daily(e.an, e.binh, e.chi, e.dung))
	away(e.binh, "2026-12-28", "2026-12-28", timeoff.Whole)
	away(e.chi, "2026-12-28", "2026-12-28", timeoff.Morning)
	away(e.dung, "2026-12-28", "2026-12-28", timeoff.Afternoon)
	e.at("2026-12-28", "15:00")
	e.run()
	e.wantAsked("late, by the half of the hour", "2026-12-28:an 2026-12-28:binh:away 2026-12-28:chi:away 2026-12-28:dung")
	if e.told(e.binh) != "" || e.told(e.dung) == "" || len(e.pushed) != 2 {
		t.Errorf("told away %q, at work %q, pushed %d", e.told(e.binh), e.told(e.dung), len(e.pushed))
	}
	r := e.get(e.binh, id, "")
	if r.Waiting || entries(r) != "an: binh:(away) chi:(away) dung:" {
		t.Errorf("binh reads %s, waiting %t", entries(r), r.Waiting)
	}
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"vẫn làm", ""}))
	e.check(e.off.AddHoliday(ctx, e.admin, timeoff.Holiday{From: "2026-12-29", To: "2026-12-29", Name: "Nghỉ"}))
	e.at("2026-12-29", "09:00")
	e.run()
	if len(e.pushed) != 2 {
		t.Errorf("asked on a holiday: %d", len(e.pushed))
	}
}

func TestQuestionsChangeFromTheNextDay(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	r, err := e.Update(ctx, e.an, id, Patch{Questions: &[]string{"Mới 1?"}})
	e.check(err)
	if !slices.Equal(r.Later, []string{"Mới 1?"}) || r.LaterFrom != "2026-12-29" || len(r.Questions) != 2 {
		t.Errorf("before the hour = %+v", r)
	}
	e.at("2026-12-28", "09:00")
	e.run()
	if r := e.get(e.binh, id, ""); len(r.Day.Questions) != 2 {
		t.Errorf("today's questions = %q", r.Day.Questions)
	}
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a", "b"}))
	_, err = e.Update(ctx, e.an, id, Patch{Questions: &[]string{"Mới 2?", "Và?", "Nữa?"}})
	e.check(err)
	e.at("2026-12-29", "08:00")
	if r := e.get(e.an, id, ""); len(r.Questions) != 3 || r.Later != nil {
		t.Errorf("the next morning = %+v", r)
	}
	_, err = e.Update(ctx, e.an, id, Patch{Questions: &[]string{"Mới 3?"}})
	e.check(err)
	e.at("2026-12-29", "09:00")
	e.run()
	e.at("2026-12-30", "09:00")
	e.run()
	var got []string
	for _, day := range []string{"2026-12-28", "2026-12-29", "2026-12-30"} {
		got = append(got, strings.Join(e.get(e.an, id, day).Day.Questions, ","))
	}
	if !slices.Equal(got, []string{"Hôm qua?,Hôm nay?", "Mới 2?,Và?,Nữa?", "Mới 3?"}) {
		t.Errorf("questions by day = %q", got)
	}
	if got := entries(e.get(e.an, id, "2026-12-28")); got != "binh:a|b" {
		t.Errorf("old answers = %s", got)
	}
}

func TestNobodyElseLearnsOfAReport(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	guest := auth.User{ID: e.chi.ID, External: true}
	for name, u := range map[string]auth.User{"another member": e.chi, "an administrator": e.admin, "a guest": guest} {
		for _, x := range []string{id, "NOPE"} {
			_, err := e.Get(ctx, u, x, "")
			e.refuses(name+" reads", err, pages.ErrNotFound)
			_, err = e.Update(ctx, u, x, Patch{Title: set("x")})
			e.refuses(name+" changes", err, pages.ErrNotFound)
			e.refuses(name+" stops", e.Stop(ctx, u, x), pages.ErrNotFound)
			e.refuses(name+" answers", e.Answer(ctx, u, x, "2026-12-28", 0, []string{"a", "b"}), pages.ErrNotFound)
			_, err = e.Document(ctx, u, x, "2026-12-28", false, "vi")
			e.refuses(name+" makes a document", err, pages.ErrNotFound)
		}
		if list, _, err := e.List(ctx, u); len(list) != 0 || err != nil && !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s lists %+v %v", name, list, err)
		}
	}
	if _, err := e.Create(ctx, guest, daily(e.binh)); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a guest creates = %v", err)
	}
	if e.told(e.admin)+e.told(e.chi) != "" || len(e.audited) != 0 {
		t.Errorf("told %q %q, audited %q", e.told(e.admin), e.told(e.chi), e.audited)
	}
	_, err := e.Update(ctx, e.binh, id, Patch{Title: set("x")})
	e.refuses("a person asked changes", err, pages.ErrForbidden)
	e.refuses("a person asked stops", e.Stop(ctx, e.binh, id), pages.ErrForbidden)
}

func TestATakenOutPersonSeesNothingAndDoesNotGetItBack(t *testing.T) {
	type leave func(e *env, id string, ws int64)
	for name, c := range map[string]struct{ out, back leave }{
		"by the author": {
			func(e *env, id string, _ int64) {
				_, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.chi.ID}})
				e.check(err)
			},
			func(e *env, id string, _ int64) {}},
		"the workspace": {
			func(e *env, _ string, ws int64) {
				e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
			},
			func(e *env, _ string, ws int64) {
				e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
			}},
		"the team": {
			func(e *env, _ string, _ int64) { e.check(e.users.RemoveAllowed(ctx, e.binh.Email)) },
			func(e *env, _ string, ws int64) {
				e.binh = e.user(e.binh.Email)
				e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
			}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ws := e.workspace("W", e.an, e.binh, e.chi)
			in := daily(e.binh, e.chi)
			in.Workspace = ws
			id := e.create(e.an, in)
			e.at("2026-12-28", "09:00")
			e.run()
			e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"của Bình", ""}))
			e.at("2026-12-29", "09:00")
			e.run()
			gone := func(when string) {
				t.Helper()
				_, err := e.Get(ctx, e.binh, id, "")
				e.refuses(when+": reads", err, pages.ErrNotFound)
				e.refuses(when+": answers", e.Answer(ctx, e.binh, id, "2026-12-29", 0, []string{"a", ""}), pages.ErrNotFound)
				if list, _, _ := e.List(ctx, e.binh); len(list) != 0 || e.told(e.binh) != "" {
					t.Errorf("%s: lists %d, told %q", when, len(list), e.told(e.binh))
				}
				if n := e.pushed[slices.IndexFunc(e.pushed, func(n notify.Note) bool { return n.UserID == e.binh.ID })]; true {
					if open, err := e.notes.EventOpen(ctx, n); open || err != nil {
						t.Errorf("%s: a push still goes out: %v", when, err)
					}
				}
			}
			c.out(e, id, ws)
			gone("after leaving")
			c.back(e, id, ws)
			gone("after coming back")
			e.at("2026-12-30", "09:00")
			e.run()
			e.wantAsked("later", "2026-12-28:binh 2026-12-28:chi 2026-12-29:binh 2026-12-29:chi 2026-12-30:chi")
			if got := entries(e.get(e.chi, id, "2026-12-28")); got != "binh:của Bình| chi:" {
				t.Errorf("chi reads %s", got)
			}
			_, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.binh.ID, e.chi.ID}})
			e.check(err)
			if r := e.get(e.binh, id, ""); r.Day != nil {
				t.Errorf("added again, binh reads %s", entries(r))
			}
			_, err = e.Get(ctx, e.binh, id, "2026-12-28")
			e.refuses("an old day after being added again", err, pages.ErrNotFound)
			e.at("2026-12-31", "09:00")
			e.run()
			if r := e.get(e.binh, id, ""); r.Day == nil || r.Day.Day != "2026-12-31" || r.Day.Prev != "" {
				t.Errorf("binh's first day = %+v", r.Day)
			}
		})
	}
}

func TestAReportStopsWhenItsAuthorLeaves(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.an, e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Answer(ctx, e.an, id, "2026-12-28", 0, []string{"của An", ""}))
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	e.an = e.user(e.an.Email)
	_, err := e.Get(ctx, e.an, id, "")
	e.refuses("the author after coming back", err, pages.ErrNotFound)
	e.at("2026-12-29", "09:00")
	e.run()
	e.wantAsked("without its author", "2026-12-28:an 2026-12-28:binh")
	if r := e.get(e.binh, id, ""); !r.Stopped || !r.AuthorLeft || !r.Next.IsZero() || entries(r) != "an:của An| binh:" {
		t.Errorf("binh reads %+v", r)
	}
}

func TestStoppingIsFinal(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Stop(ctx, e.an, id))
	e.check(e.Stop(ctx, e.an, id))
	if r := e.get(e.binh, id, ""); !r.Stopped || r.Waiting || e.told(e.binh) != "" {
		t.Errorf("stopped = %+v, told %q", r, e.told(e.binh))
	}
	_, err := e.Update(ctx, e.an, id, Patch{Time: set("10:00")})
	e.refuses("changing a stopped report", err, pages.ErrInvalid)
	r, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.chi.ID}})
	if err == nil {
		t.Errorf("someone is added to a stopped report: %+v", r)
	}
	e.at("2026-12-29", "09:00")
	e.run()
	e.wantAsked("after stopping", "2026-12-28:binh")
}

func TestAPersonCanStillBeTakenOutOfAStoppedReport(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh, e.chi))
	e.check(e.Stop(ctx, e.an, id))
	_, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.chi.ID}})
	e.check(err)
	_, err = e.Get(ctx, e.binh, id, "")
	e.refuses("binh", err, pages.ErrNotFound)
	_, err = e.UpdateFrom(ctx, e.an, id, Body{People: &[]string{}})
	e.check(err)
	_, err = e.Get(ctx, e.chi, id, "")
	e.refuses("the last person", err, pages.ErrNotFound)
	if r := e.get(e.an, id, ""); len(r.People) != 0 {
		t.Errorf("people = %+v", r.People)
	}
	running := e.create(e.an, daily(e.binh))
	_, err = e.Update(ctx, e.an, running, Patch{People: &[]int64{}})
	e.refuses("nobody in a running report", err, pages.ErrInvalid)
}

func TestWhatAReportTakes(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	many := make([]auth.User, MaxPeople+1)
	for i := range many {
		many[i].ID = int64(1000 + i)
	}
	for name, change := range map[string]func(*Input){
		"no title":         func(in *Input) { in.Title = " " },
		"a long title":     func(in *Input) { in.Title = strings.Repeat("a", MaxTitle+1) },
		"no zone":          func(in *Input) { in.Zone = "" },
		"an unknown zone":  func(in *Input) { in.Zone = "Asia/Nowhere" },
		"a wrong hour":     func(in *Input) { in.Time = "25:00" },
		"no day":           func(in *Input) { in.Weekdays = nil },
		"a wrong day":      func(in *Input) { in.Weekdays = []string{"xyz"} },
		"no question":      func(in *Input) { in.Questions = []string{" "} },
		"six questions":    func(in *Input) { in.Questions = strings.Split("a,b,c,d,e,f", ",") },
		"a long question":  func(in *Input) { in.Questions = []string{strings.Repeat("a", MaxQuestion+1)} },
		"nobody":           func(in *Input) { in.People = nil },
		"too many people":  func(in *Input) { in.People = daily(many...).People },
		"a stranger":       func(in *Input) { in.People = []int64{999} },
		"not in the space": func(in *Input) { in.Workspace, in.People = ws, []int64{e.chi.ID} },
	} {
		in := daily(e.binh)
		change(&in)
		_, err := e.Create(ctx, e.an, in)
		e.refuses(name, err, pages.ErrInvalid)
	}
	in := daily(e.chi)
	in.Workspace = ws
	_, err := e.Create(ctx, e.chi, in)
	_, none := e.Create(ctx, e.chi, func() Input { x := in; x.Workspace = 999; return x }())
	if !errors.Is(err, pages.ErrNotFound) || !errors.Is(none, pages.ErrNotFound) {
		t.Errorf("a workspace one is not in = %v, none = %v", err, none)
	}
	in = daily(e.binh)
	in.Questions, in.Once = []string{" Hôm nay? ", "", "Vướng gì?"}, "k"
	id := e.create(e.an, in)
	if again := e.create(e.an, in); again != id {
		t.Error("the same report sent twice makes two")
	}
	r := e.get(e.an, id, "")
	if !slices.Equal(r.Questions, []string{"Hôm nay?", "Vướng gì?"}) {
		t.Errorf("questions = %q", r.Questions)
	}
	_, err = e.Update(ctx, e.an, id, Patch{Title: set("x"), Version: set(r.Version + 1)})
	e.refuses("an old form", err, ErrStale)
	r2, err := e.Update(ctx, e.an, id, Patch{Title: set("x"), Version: &r.Version})
	if err != nil || r2.Version == r.Version || r2.Title != "x" {
		t.Errorf("changed = %+v %v", r2, err)
	}
}

func TestOneAuthorCannotCauseManyNotices(t *testing.T) {
	e := newEnvAt(t, time.Date(2026, 12, 28, 10, 0, 0, 0, ict))
	made := func() (n int) {
		for {
			id, err := e.Create(ctx, e.an, daily(e.binh))
			if errors.Is(err, pages.ErrInvalid) {
				return n
			}
			e.check(err)
			if n++; n > 100 {
				t.Fatal("no limit")
			}
			e.run()
			e.check(e.Stop(ctx, e.an, id.ID))
		}
	}
	if n := made(); n != MaxADay {
		t.Errorf("%d reports in a day, want %d", n, MaxADay)
	}
	e.now = e.now.Add(25 * time.Hour)
	for range MaxRunning {
		e.create(e.an, daily(e.binh))
	}
	e.now = e.now.Add(25 * time.Hour)
	_, err := e.Create(ctx, e.an, daily(e.binh))
	e.refuses("one running report too many", err, pages.ErrInvalid)
	e.create(e.binh, daily(e.an))
}

func TestTwoHundredPeople(t *testing.T) {
	e := newEnv(t)
	people := make([]auth.User, MaxPeople)
	for i := range people {
		people[i] = e.user(fmt.Sprintf("p%03d@example.com", i))
	}
	id := e.create(e.an, daily(people...))
	e.at("2026-12-28", "09:00")
	e.run()
	e.run()
	if r := e.get(e.an, id, ""); len(e.pushed) != MaxPeople || len(r.Day.Entries) != MaxPeople {
		t.Errorf("pushed %d, entries %d", len(e.pushed), len(r.Day.Entries))
	}
}

func TestOneBrokenReportDoesNotHoldTheOthers(t *testing.T) {
	e := newEnv(t)
	first, second := e.create(e.an, daily(e.binh)), e.create(e.an, daily(e.chi))
	_, err := e.d.Exec(`UPDATE daily_reports SET zone = 'Nowhere/Land', next_at = 1 WHERE id = ?`, first)
	e.check(err)
	e.at("2026-12-28", "09:00")
	if err := e.Run(ctx); err == nil || !strings.Contains(err.Error(), first) || strings.Contains(err.Error(), "Họp nhanh") {
		t.Errorf("run = %v", err)
	}
	e.wantAsked("beside a broken report", "2026-12-28:chi")
	if list, _, err := e.List(ctx, e.an); err != nil || len(list) != 1 || list[0].ID != second {
		t.Errorf("list = %+v %v", list, err)
	}
}

func TestOldAnswersAreDeletedAfterAYear(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	for _, day := range []string{"2026-12-28", "2026-12-29"} {
		e.at(day, "09:00")
		e.run()
	}
	stopped := e.create(e.an, daily(e.binh))
	e.check(e.Stop(ctx, e.an, stopped))
	e.at("2027-12-29", "08:00")
	e.check(e.Purge(ctx))
	e.wantAsked("a year and a day later", "2026-12-28:binh 2026-12-29:binh")
	e.at("2027-12-30", "08:00")
	e.check(e.Purge(ctx))
	e.check(e.Purge(ctx))
	e.wantAsked("one day more", "2026-12-29:binh")
	e.at("2028-01-02", "08:00")
	e.check(e.Purge(ctx))
	e.wantAsked("after all", "")
	if r := e.get(e.an, id, ""); r.Day != nil || r.Stopped {
		t.Errorf("the report itself = %+v", r)
	}
	_, err := e.Get(ctx, e.an, stopped, "")
	e.refuses("a stopped report without days", err, pages.ErrNotFound)
}

func (e *env) blocks(u auth.User, id string) []doc.Block {
	e.t.Helper()
	v, err := e.live.View(ctx, u.ID, id, doc.Kind.Name)
	e.check(err)
	return doc.Load(v.Records).Blocks()
}

func text(blocks []doc.Block) string {
	var out []string
	for _, b := range blocks {
		out = append(out, b.Type+": "+doc.PlainText(b.Runs))
	}
	return strings.Join(out, "\n")
}

func TestTheDocumentIsPrivateAndHoldsPlainText(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh, e.chi))
	e.at("2026-12-28", "09:00")
	e.run()
	tricky := "[x](/a/0b8f7a3e-1f0a-4c1c-9a53-0123456789ab) **đậm** @chi\n- [ ] việc @chi 2026-12-30\n> [!DECISION] chốt"
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{tricky, ""}))
	before := e.stored()
	page, err := e.Document(ctx, e.chi, id, "2026-12-28", false, "vi")
	e.check(err)
	blocks := e.blocks(e.chi, page)
	got := text(blocks)
	for _, want := range []string{"Họp nhanh", "28/12/2026", "binh", "Hôm qua?", tricky, "Chưa trả lời: chi"} {
		if !strings.Contains(got, want) {
			t.Errorf("the document lacks %q:\n%s", want, got)
		}
	}
	for _, b := range blocks {
		if b.Type != "paragraph" && b.Type != "heading" || b.Who != 0 || b.Tone != "" || slices.ContainsFunc(b.Runs, func(r doc.Run) bool { return r.A != "" || r.I != 0 }) {
			t.Errorf("an answer became %+v", b)
		}
	}
	p, err := e.ps.Get(ctx, e.chi, page)
	e.check(err)
	if p.OwnerID != e.chi.ID || p.Shared || p.Public || p.TeamAccess != pages.RoleNone || strings.Contains(p.Title, "Họp nhanh") {
		t.Errorf("page = %+v", p)
	}
	for _, u := range []auth.User{e.an, e.binh, e.admin} {
		if _, err := e.ps.Get(ctx, u, page); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s opens the document: %v", u.Name, err)
		}
	}
	if e.stored() != before {
		t.Error("making a document tells someone")
	}
	if all := strings.Join(e.audited, "\n"); strings.Contains(all, "Họp nhanh") || strings.Contains(all, "chốt") {
		t.Errorf("in the audit log: %s", all)
	}
}

func TestAWeekHoldsOnlyTheDaysThePersonMaySee(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	answer := func(day string, u auth.User, words string) {
		t.Helper()
		e.at(day, "09:00")
		e.run()
		e.check(e.Answer(ctx, u, id, day, 0, []string{words, ""}))
	}
	answer("2026-12-30", e.binh, "thứ tư")
	_, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.binh.ID, e.chi.ID}})
	e.check(err)
	answer("2026-12-31", e.binh, "thứ năm")
	answer("2027-01-03", e.binh, "chủ nhật")
	answer("2027-01-04", e.binh, "tuần sau")
	for u, want := range map[*auth.User]string{&e.an: "thứ tư|thứ năm|chủ nhật", &e.chi: "thứ năm|chủ nhật"} {
		page, err := e.Document(ctx, *u, id, "2027-01-03", true, "en")
		e.check(err)
		got := text(e.blocks(*u, page))
		var found []string
		for _, w := range []string{"thứ tư", "thứ năm", "chủ nhật", "tuần sau"} {
			if strings.Contains(got, w) {
				found = append(found, w)
			}
		}
		if strings.Join(found, "|") != want {
			t.Errorf("%s gets %q, want %s", u.Name, found, want)
		}
	}
	_, err = e.Document(ctx, e.chi, id, "2026-12-30", false, "vi")
	e.refuses("a day from before", err, pages.ErrNotFound)
	_, err = e.Document(ctx, e.chi, id, "2026-12-30", true, "vi")
	e.refuses("a week by a day from before", err, pages.ErrNotFound)
}

func TestTheFullestDayFitsAndAFullWeekIsRefusedWithoutAPage(t *testing.T) {
	e := newEnv(t)
	people := make([]auth.User, MaxPeople)
	for i := range people {
		people[i] = e.user(fmt.Sprintf("p%03d@example.com", i))
	}
	in := daily(people...)
	in.Questions = slices.Repeat([]string{strings.Repeat("ộ", MaxQuestion)}, MaxQuestions)
	id := e.create(e.an, in)
	full, err := json.Marshal(slices.Repeat([]string{strings.Repeat("😀", MaxAnswer)}, MaxQuestions))
	e.check(err)
	for _, day := range []string{"2026-12-28", "2026-12-29"} {
		e.at(day, "09:00")
		e.run()
		_, err = e.d.Exec(`UPDATE daily_report_answers SET version = 1, answers = ? WHERE day = ?`, string(full), day)
		e.check(err)
	}
	page, err := e.Document(ctx, e.an, id, "2026-12-28", false, "vi")
	e.check(err)
	if n := len(e.blocks(e.an, page)); n < MaxPeople {
		t.Errorf("%d blocks", n)
	}
	count := func() (n int) {
		e.check(e.d.QueryRow(`SELECT count(*) FROM pages`).Scan(&n))
		return n
	}
	before := count()
	_, err = e.Document(ctx, e.an, id, "2026-12-28", true, "vi")
	e.refuses("a week that is too large", err, pages.ErrInvalid)
	if count() != before {
		t.Error("a refused week leaves a page")
	}
}

func TestJSONCarriesOnlyWhatTheReaderSees(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a", "b"}))
	got := e.get(e.an, id, "").JSON("https://app.example.test")
	if got.URL != "https://app.example.test/daily-reports/"+id || got.Time != "09:00" || got.Next != "2026-12-29T09:00:00+07:00" || !got.CanEdit || got.Day == nil || got.Day.Asked || got.Day.Ends != "2026-12-29T00:00:00+07:00" ||
		!reflect.DeepEqual(got.Day.People, []EntryJSON{{Name: "binh", Email: "binh@example.com", Answers: []string{"a", "b"}}}) {
		t.Errorf("json = %+v %+v", got, got.Day)
	}
	if mine := e.get(e.binh, id, "").JSON(""); mine.Day.Version != 1 || !mine.Day.Asked || mine.CanEdit {
		t.Errorf("own json = %+v", mine.Day)
	}
}

func TestADayThatIsOverIsNotAskedOnAnUnchosenDay(t *testing.T) {
	e := newEnvAt(t, time.Date(2026, 12, 25, 8, 0, 0, 0, ict))
	in := daily(e.binh)
	in.Weekdays = []string{"fri", "mon"}
	id := e.create(e.an, in)
	e.at("2026-12-26", "10:00")
	e.run()
	e.wantAsked("on Saturday after a pause", "")
	if r := e.get(e.an, id, ""); !r.Next.Equal(time.Date(2026, 12, 28, 9, 0, 0, 0, ict)) {
		t.Errorf("next = %v", r.Next)
	}
}

func TestAddedAgainOnTheDayThatWasAsked(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh, e.chi))
	e.at("2026-12-28", "09:00")
	e.run()
	for _, people := range [][]int64{{e.chi.ID}, {e.binh.ID, e.chi.ID}} {
		_, err := e.Update(ctx, e.an, id, Patch{People: &people})
		e.check(err)
	}
	if r := e.get(e.binh, id, ""); r.Waiting || r.Day != nil || e.told(e.binh) != "" {
		t.Errorf("waiting %v, day %+v, told %q", r.Waiting, r.Day, e.told(e.binh))
	}
	e.refuses("an answer for that day", e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a", ""}), pages.ErrNotFound)
}

func TestALaterHourOnAnAskedDayIsForTheNextDay(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	r, err := e.Update(ctx, e.an, id, Patch{Time: set("15:00")})
	e.check(err)
	if !r.Next.Equal(time.Date(2026, 12, 29, 15, 0, 0, 0, ict)) {
		t.Errorf("next = %v", r.Next)
	}
}

type brokenLive struct{}

func (brokenLive) Update(context.Context, int64, string, string, int, live.EditFunc) (int64, error) {
	return 0, errors.New("broken")
}

func TestAnUnfinishedDocumentIsNotLeftBehind(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.Service.d.Live = brokenLive{}
	if _, err := e.Document(ctx, e.an, id, "2026-12-28", false, "vi"); err == nil {
		t.Error("a broken document was made")
	}
	if list, err := e.ps.List(ctx, e.an, pages.ListFilter{Tab: pages.TabAll}); err != nil || len(list) != 0 {
		t.Errorf("left behind %d pages, %v", len(list), err)
	}
}

func TestTheAuthorCanBeOneOfThePeople(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.an, e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	list, _, err := e.List(ctx, e.an)
	e.check(err)
	r := e.get(e.an, id, "")
	if len(list) != 1 || len(r.People) != 2 || !r.Mine || !r.Waiting || strings.Count(e.told(e.an), "Đến lúc") != 1 {
		t.Fatalf("%d reports, people %+v, mine %v, waiting %v, told %q", len(list), r.People, r.Mine, r.Waiting, e.told(e.an))
	}
	e.check(e.Answer(ctx, e.an, id, "2026-12-28", 0, []string{"của An", ""}))
	for _, people := range [][]int64{{e.binh.ID}, {e.an.ID, e.binh.ID}} {
		_, err := e.Update(ctx, e.an, id, Patch{People: &people})
		e.check(err)
		if r := e.get(e.an, id, "2026-12-28"); entries(r) != "an:của An| binh:" || r.Day.Mine == nil {
			t.Errorf("with %v the author reads %s", people, entries(r))
		}
	}
}

func TestAGuestLearnsOfNoReport(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	guest := e.binh
	guest.External = true
	_, _, err := e.List(ctx, guest)
	e.refuses("lists", err, pages.ErrNotFound)
	_, err = e.Get(ctx, guest, id, "")
	e.refuses("reads", err, pages.ErrNotFound)
	_, err = e.Create(ctx, guest, daily(e.chi))
	e.refuses("creates", err, pages.ErrNotFound)
}

func TestARefusedAnswerDoesNotHideANewerOne(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"một", ""}))
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 1, []string{"hai", ""}))
	long := []string{strings.Repeat("a", MaxAnswer+1), ""}
	e.refuses("a long answer from an old tab", e.Answer(ctx, e.binh, id, "2026-12-28", 1, long), ErrStale)
	e.refuses("a long answer from the newest tab", e.Answer(ctx, e.binh, id, "2026-12-28", 2, long), pages.ErrInvalid)
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 1, []string{"hai", ""}))
	if got := entries(e.get(e.binh, id, "")); got != "binh:hai|" {
		t.Errorf("stored %s", got)
	}
}

type spy struct {
	*sql.DB
	asked []string
	args  [][]any
}

func (s *spy) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	s.asked, s.args = append(s.asked, q), append(s.args, args)
	return s.DB.QueryContext(ctx, q, args...)
}

func TestReadingAReportDoesNotWalkAllReports(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	q := &spy{DB: e.d}
	_, err := e.one(ctx, q, e.binh, id, e.now)
	e.check(err)
	one := len(q.asked)
	_, err = e.load(ctx, q, e.binh.ID, e.now, `ORDER BY r.id`)
	e.check(err)
	for i, query := range q.asked {
		rows, err := e.d.Query("EXPLAIN QUERY PLAN "+query, q.args[i]...)
		e.check(err)
		for rows.Next() {
			var a, b, c int
			var step string
			e.check(rows.Scan(&a, &b, &c, &step))
			if strings.Contains(step, "MATERIALIZE") || i < one && step == "SCAN r" {
				t.Errorf("query %d: %s", i, step)
			}
		}
		e.check(errors.Join(rows.Err(), rows.Close()))
	}
}

func TestWhoeverIsTakenOutNoLongerCountsAsSilent(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh, e.chi, e.dung))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Answer(ctx, e.chi, id, "2026-12-28", 0, []string{"của Chi", ""}))
	e.at("2026-12-29", "09:00")
	e.run()
	_, err := e.Update(ctx, e.an, id, Patch{People: &[]int64{e.dung.ID}})
	e.check(err)
	for day, want := range map[string]string{"2026-12-28": "chi:của Chi| dung:", "2026-12-29": "dung:"} {
		if got := entries(e.get(e.an, id, day)); got != want {
			t.Errorf("%s = %q, want %q", day, got, want)
		}
	}
	_, err = e.Update(ctx, e.an, id, Patch{People: &[]int64{e.binh.ID, e.dung.ID}})
	e.check(err)
	if got := entries(e.get(e.an, id, "2026-12-29")); got != "dung:" {
		t.Errorf("added again, binh is on the day before: %q", got)
	}
}

func TestAReportStopsWhenItsAuthorIsNoAdministratorAnyMore(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.admin, daily(e.binh))
	_, err := e.d.Exec(`DELETE FROM allowed_emails WHERE email = ?`, e.admin.Email)
	e.check(err)
	_, err = e.d.Exec(`UPDATE daily_reports SET author_left = 0, stopped_at = NULL, next_at = ?`, e.now.Unix())
	e.check(err)
	const next = "next@example.com"
	events := teamevents.New(teamevents.Deps{DB: e.d, Pages: e.ps, Notify: e.notes, AdminEmail: next, Now: func() time.Time { return e.now }})
	e.Service.d.Events, e.Service.d.AdminEmail = events, next
	e.at("2026-12-28", "09:00")
	e.run()
	e.wantAsked("without its author", "")
	if r := e.get(e.binh, id, ""); !r.Stopped || !r.AuthorLeft {
		t.Errorf("stopped %v, author left %v", r.Stopped, r.AuthorLeft)
	}
}

func TestStoppingMakesNoRoomForMoreNoticesTheSameDay(t *testing.T) {
	e := newEnv(t)
	var ids []string
	for range MaxRunning {
		ids = append(ids, e.create(e.an, daily(e.binh)))
	}
	e.at("2026-12-29", "10:00")
	e.run()
	for _, id := range ids {
		e.check(e.Stop(ctx, e.an, id))
	}
	_, err := e.Create(ctx, e.an, daily(e.binh))
	e.refuses("an eleventh report on the day ten were asked", err, pages.ErrInvalid)
	e.at("2026-12-30", "08:00")
	e.create(e.an, daily(e.binh))
}

func TestTheSameReportSentAgainAfterComingBack(t *testing.T) {
	e := newEnv(t)
	in := daily(e.binh)
	in.Once = "k"
	e.create(e.an, in)
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	e.an = e.user(e.an.Email)
	_, err := e.Create(ctx, e.an, in)
	e.refuses("sent again", err, pages.ErrNotFound)
}

func TestTextNobodyCanSeeIsEmpty(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	for _, text := range []string{"\u200d", "\u3164", "\u115f \u1160", "\u2800", "\ufe0f", "\u034f\u00a0"} {
		e.refuses(fmt.Sprintf("the answer %+q", text), e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{text, ""}), pages.ErrInvalid)
		in := daily(e.binh)
		in.Title = text
		_, err := e.Create(ctx, e.an, in)
		e.refuses(fmt.Sprintf("the title %+q", text), err, pages.ErrInvalid)
		in = daily(e.binh)
		in.Questions = []string{text}
		_, err = e.Create(ctx, e.an, in)
		e.refuses(fmt.Sprintf("the question %+q", text), err, pages.ErrInvalid)
	}
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"👩\u200d💻", "\u200d"}))
	if got := entries(e.get(e.binh, id, "")); got != "binh:👩\u200d💻|" {
		t.Errorf("stored %+q", got)
	}
}

func TestAReportStoppedBeforeItsTurnIsNoError(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.check(e.Stop(ctx, e.an, id))
	e.check(e.ask(ctx, id))
}

func TestAStoppedReportTakesNoAnswers(t *testing.T) {
	e := newEnv(t)
	id := e.create(e.an, daily(e.binh))
	e.at("2026-12-28", "09:00")
	e.run()
	e.check(e.Answer(ctx, e.binh, id, "2026-12-28", 0, []string{"a", ""}))
	e.check(e.Stop(ctx, e.an, id))
	e.refuses("an answer after the stop", e.Answer(ctx, e.binh, id, "2026-12-28", 1, []string{"b", ""}), pages.ErrInvalid)
	if r := e.get(e.binh, id, ""); r.Day.Open || entries(r) != "binh:a|" {
		t.Errorf("open %v, %s", r.Day.Open, entries(r))
	}
}

func TestDamagedQuestionsAreLeftOut(t *testing.T) {
	for _, column := range []string{"questions", "later"} {
		e := newEnv(t)
		broken, good := e.create(e.an, daily(e.binh)), e.create(e.an, daily(e.binh))
		_, err := e.d.Exec(`UPDATE daily_reports SET later_from = '2027-01-01', `+column+` = '{' WHERE id = ?`, broken)
		e.check(err)
		if list, _, err := e.List(ctx, e.binh); err != nil || len(list) != 1 || list[0].ID != good {
			t.Errorf("%s: list = %+v %v", column, list, err)
		}
		e.at("2026-12-28", "09:00")
		if err := e.Run(ctx); err == nil || !strings.Contains(err.Error(), broken) {
			t.Errorf("%s: run = %v", column, err)
		}
		e.check(e.Run(ctx))
	}
}

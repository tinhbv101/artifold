package teamevents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

const saigon = "Asia/Ho_Chi_Minh"

type env struct {
	*Service
	t                   *testing.T
	d                   *sql.DB
	users               *auth.Store
	ps                  *pages.Service
	notes               *notify.Store
	now                 time.Time
	audited             []string
	pushed              int
	admin, an, binh, em auth.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, now: time.Date(2026, 12, 28, 0, 5, 0, 0, ict)}
	clock := func() time.Time { return e.now }
	e.users = auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 5}, nil, clock)
	e.notes = notify.NewStore(d, clock)
	e.Service = New(Deps{DB: d, Pages: e.ps, Notify: e.notes, AdminEmail: "admin@example.com", Now: clock,
		Audit: func(_ context.Context, _ int64, action, _ string, details map[string]any) {
			b, _ := json.Marshal(details)
			e.audited = append(e.audited, action+" "+string(b))
		},
		Push: func(n []notify.Note) { e.pushed += len(n) }})
	e.admin = e.user("admin@example.com")
	e.admin.IsAdmin = true
	e.an, e.binh, e.em = e.user("an@example.com"), e.user("binh@example.com"), e.user("em@example.com")
	return e
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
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

func (e *env) page(u auth.User, title string) string {
	e.t.Helper()
	p, err := e.ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
	e.check(err)
	return p.ID
}

func (e *env) make(u auth.User, in Input) Event {
	e.t.Helper()
	if in.Zone == "" {
		in.Zone = saigon
	}
	ev, err := e.Create(ctx, u, in)
	e.check(err)
	return ev
}

func meeting(title string, people ...int64) Input {
	return Input{Title: title, Start: "2026-12-28T09:00", End: "2026-12-28T10:00", People: people}
}

func weekly(title string, people ...int64) Input {
	in := meeting(title, people...)
	in.Repeat = Repeat{Every: Weekly, Times: 6}
	return in
}

func (e *env) list(u auth.User, from, to string) string {
	e.t.Helper()
	l, _, err := e.List(ctx, u, Query{From: from, To: to, Zone: ict})
	e.check(err)
	var out []string
	for _, ev := range l {
		out = append(out, ev.Title+"@"+ev.Start.In(ict).Format("01-02T15:04"))
	}
	return strings.Join(out, " ")
}

func (e *env) told(u auth.User) string {
	e.t.Helper()
	items, _, err := e.notes.Feed(ctx, e.ps, e.users, u.ID, 0, 50)
	e.check(err)
	var out []string
	for _, it := range items {
		out = append(out, notify.EventText("vi", it.Note, it.ActorName))
	}
	slices.Reverse(out)
	return strings.Join(out, "\n")
}

func (e *env) stored() int {
	e.t.Helper()
	var n int
	e.check(e.d.QueryRow(`SELECT count(*) FROM notifications`).Scan(&n))
	return n
}

func ptr[T any](v T) *T { return &v }

func want(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func refused(t *testing.T, what string, err, as error) {
	t.Helper()
	if !errors.Is(err, as) {
		t.Errorf("%s = %v, want %v", what, err, as)
	}
}

func TestWhoSeesAnEvent(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.binh)
	guest, err := e.users.UpsertUser(ctx, "guest@example.com", "Khách", "")
	e.check(err)
	page := e.page(e.an, "Trang")
	e.check(e.ps.InviteGuest(ctx, e.an, page, "guest@example.com", "view", time.Now().Add(time.Hour)))
	guest.External = true
	left := e.user("left@example.com")
	e.make(e.an, meeting("cả-đội", left.ID))
	in := meeting("kho")
	in.Workspace = ws
	e.make(e.an, in)
	in = meeting("riêng", e.em.ID, left.ID)
	in.Private = true
	hidden := e.make(e.an, in)
	e.check(e.users.RemoveAllowed(ctx, left.Email))
	for _, c := range []struct {
		who  auth.User
		want string
	}{
		{e.an, "cả-đội kho riêng"}, {e.binh, "cả-đội kho"}, {e.em, "cả-đội riêng"}, {e.admin, "cả-đội"}, {guest, ""}, {left, ""}, {auth.User{ID: 999}, ""},
	} {
		l, more, err := e.List(ctx, c.who, Query{From: "2026-12-01", To: "2027-01-31", Zone: ict})
		var got []string
		for _, ev := range l {
			got = append(got, ev.Title)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != c.want || more || err != nil {
			t.Errorf("%s sees %v %v %v, want %s", c.who.Email, got, more, err, c.want)
		}
	}
	for _, u := range []auth.User{e.binh, e.admin, guest, left} {
		for _, id := range []string{hidden.ID, "nope"} {
			_, get := e.Get(ctx, u, id, "")
			_, set := e.Update(ctx, u, id, Change{Title: ptr("x")})
			for what, err := range map[string]error{"get": get, "update": set, "cancel": e.Cancel(ctx, u, id, "", "", nil), "answer": e.Answer(ctx, u, id, Yes)} {
				if err == nil || err.Error() != pages.ErrNotFound.Error() {
					t.Errorf("%s: %s %s = %v", u.Email, what, id, err)
				}
			}
		}
	}
	got, err := e.Get(ctx, e.em, hidden.ID, "")
	e.check(err)
	var names []string
	for _, p := range got.People {
		names = append(names, p.Name+":"+p.Answer)
	}
	want(t, "people", strings.Join(names, " "), "an:yes em:")
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	want(t, "the author after leaving the workspace", e.list(e.an, "2026-12-28", "2026-12-28"), "cả-đội@12-28T09:00 riêng@12-28T09:00")
}

func TestAPrivateEventLeavesNoTrace(t *testing.T) {
	e := newEnv(t)
	in := meeting("Bí mật", e.binh.ID)
	in.Private, in.Note, in.Place = true, "ghi chú kín", "phòng kín"
	ev := e.make(e.an, in)
	_, err := e.Update(ctx, e.an, ev.ID, Change{Start: ptr("2026-12-29T09:00"), End: ptr("2026-12-29T10:00")})
	e.check(err)
	e.check(e.Cancel(ctx, e.an, ev.ID, "", "", nil))
	if len(e.audited) != 0 {
		t.Errorf("audit of a private event: %q", e.audited)
	}
	if len(ev.ID) < 20 {
		t.Errorf("id %q can be guessed", ev.ID)
	}
	open := meeting("Công khai")
	open.Note, open.Place = "ghi chú", "phòng"
	ev = e.make(e.an, open)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Private: ptr(true)})
	e.check(err)
	e.check(e.Cancel(ctx, e.an, ev.ID, "", "", nil))
	ws := e.workspace("Kho", e.an)
	open.Workspace, open.Title = ws, "Của kho"
	e.make(e.an, open)
	want(t, "audit", strings.ReplaceAll(strings.Join(e.audited, "\n"), ev.ID, "ID")[:len(`event_add {"id":"ID","name":"Công khai"}`)], `event_add {"id":"ID","name":"Công khai"}`)
	if all := strings.Join(e.audited, "\n"); len(e.audited) != 3 || !strings.HasPrefix(e.audited[1], "event_delete") || strings.Contains(all, "ghi chú") || strings.Contains(all, "phòng") || strings.Contains(all, "Của kho") {
		t.Errorf("audit = %s", all)
	}
}

func TestLimitsSpeakOnlyOfWhatTheReaderSees(t *testing.T) {
	e := newEnv(t)
	in := meeting("riêng")
	in.Private, in.Repeat = true, Repeat{Every: Daily, Until: "2028-12-01"}
	for range 3 {
		e.make(e.an, in)
	}
	q := Query{From: "2026-12-28", To: "2027-12-20", Zone: ict}
	l, more, err := e.List(ctx, e.binh, q)
	if len(l) != 0 || more || err != nil {
		t.Errorf("another member learns %d %v %v", len(l), more, err)
	}
	if l, more, err = e.List(ctx, e.an, q); len(l) != MaxListed || !more || err != nil {
		t.Errorf("the author gets %d %v %v", len(l), more, err)
	}
	if _, _, err = e.List(ctx, e.an, Query{From: "2026-01-01", To: "2028-01-01", Zone: ict}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("two years at once = %v", err)
	}
	e.check(e.fill(e.an, MaxOwn))
	_, err = e.Create(ctx, e.an, Input{Title: "Một nữa", Start: "2026-12-28T09:00", End: "2026-12-28T10:00", Zone: saigon})
	refused(t, "over the limit of one author", err, pages.ErrInvalid)
	_, err = e.Create(ctx, e.binh, Input{Title: "Của Bình", Start: "2026-12-28T09:00", End: "2026-12-28T10:00", Zone: saigon})
	e.check(err)
}

func (e *env) fill(u auth.User, n int) error {
	_, err := e.d.Exec(`WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < ?1)
		INSERT INTO team_events(id, private, title, author_id, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at)
		SELECT 'f' || n, 1, 'đầy', ?2, 'UTC', ?3, ?3 + 60, '2030-01-01', ?3, ?3 + 60, 1 FROM c`, n, u.ID, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	return err
}

func TestInvalidEventsAreRefused(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an)
	for name, change := range map[string]func(*Input){
		"no title": func(in *Input) { in.Title = " \n" }, "long title": func(in *Input) { in.Title = strings.Repeat("ă", MaxTitle+1) },
		"long note": func(in *Input) { in.Note = strings.Repeat("ă", MaxNote+1) }, "long place": func(in *Input) { in.Place = strings.Repeat("ă", MaxPlace+1) },
		"hidden sign": func(in *Input) { in.Place = "a\x00b" }, "no zone": func(in *Input) { in.Zone = "" }, "bad zone": func(in *Input) { in.Zone = "../etc/passwd" },
		"local zone": func(in *Input) { in.Zone = "Local" }, "end first": func(in *Input) { in.End = "2026-12-28T08:00" }, "no length": func(in *Input) { in.End = in.Start },
		"too long": func(in *Input) { in.End = "2027-03-01T00:00" }, "bad start": func(in *Input) { in.Start = "mai" }, "year one": func(in *Input) { in.Start, in.End = "0001-01-01T00:00", "0001-01-01T01:00" },
		"far":            func(in *Input) { in.Start, in.End = "2300-01-01T00:00", "2300-01-01T01:00" },
		"skipped hour":   func(in *Input) { in.Zone, in.Start, in.End = "Europe/Berlin", "2027-03-28T02:30", "2027-03-28T04:00" },
		"mixed":          func(in *Input) { in.AllDay = true },
		"repeat":         func(in *Input) { in.Repeat = Repeat{Every: "yearly", Times: 2} },
		"no end":         func(in *Input) { in.Repeat = Repeat{Every: Daily} },
		"two ends":       func(in *Input) { in.Repeat = Repeat{Every: Daily, Times: 2, Until: "2027-01-01"} },
		"too many":       func(in *Input) { in.Repeat = Repeat{Every: Daily, Times: MaxTimes + 1} },
		"too late":       func(in *Input) { in.Repeat = Repeat{Every: Daily, Until: "2040-01-01"} },
		"months":         func(in *Input) { in.Repeat = Repeat{Every: Monthly, Times: 500} },
		"until before":   func(in *Input) { in.Repeat = Repeat{Every: Daily, Until: "2026-12-27"} },
		"bad weekday":    func(in *Input) { in.Repeat = Repeat{Every: Weekly, Times: 2, On: []string{"x"}} },
		"other weekday":  func(in *Input) { in.Repeat = Repeat{Every: Weekly, Times: 2, On: []string{"tue"}} },
		"overlapping":    func(in *Input) { in.End, in.Repeat = "2026-12-30T09:00", Repeat{Every: Daily, Times: 3} },
		"reminder":       func(in *Input) { in.Remind = 7 },
		"unknown person": func(in *Input) { in.People = []int64{999} },
		"outside":        func(in *Input) { in.Workspace, in.People = ws, []int64{e.binh.ID} },
		"closed page":    func(in *Input) { in.Page = e.page(e.binh, "Của Bình") },
	} {
		in := meeting("Họp")
		in.Zone = saigon
		change(&in)
		if _, err := e.Create(ctx, e.an, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s = %v", name, err)
		}
	}
	in := meeting("Họp")
	in.Zone, in.Workspace = saigon, ws
	_, err := e.Create(ctx, e.binh, in)
	refused(t, "someone else's workspace", err, pages.ErrNotFound)
	in.Workspace = 999
	_, err = e.Create(ctx, e.binh, in)
	refused(t, "no workspace", err, pages.ErrNotFound)
	if e.stored() != 0 {
		t.Error("a refused event told someone")
	}
}

func TestAnUninvitablePersonIsAlwaysRefusedTheSameWay(t *testing.T) {
	e := newEnv(t)
	_, err := e.users.UpsertUser(ctx, "guest@example.com", "Khách", "")
	e.check(err)
	e.check(e.ps.InviteGuest(ctx, e.an, e.page(e.an, "Trang"), "guest@example.com", "view", time.Now().Add(time.Hour)))
	left := e.user("left@example.com")
	e.check(e.users.RemoveAllowed(ctx, left.Email))
	var said []string
	for _, email := range []string{"guest@example.com", "left@example.com", "nobody@example.com"} {
		_, err := e.IDs(ctx, []string{email})
		refused(t, email, err, pages.ErrInvalid)
		said = append(said, strings.ReplaceAll(err.Error(), email, "X"))
	}
	if said[0] != said[1] || said[1] != said[2] {
		t.Errorf("different words: %q", said)
	}
	ids, err := e.IDs(ctx, []string{" Binh@Example.com "})
	if err != nil || !slices.Equal(ids, []int64{e.binh.ID}) {
		t.Errorf("ids = %v %v", ids, err)
	}
}

func TestOneOccurrenceMovesOrIsCancelled(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp", e.binh.ID))
	e.check(e.Answer(ctx, e.binh, ev.ID, Maybe))
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-04", Start: ptr("2027-01-05T14:00")})
	refused(t, "without saying which", err, pages.ErrInvalid)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-04", Scope: One, Title: ptr("Khác")})
	refused(t, "a title of one", err, pages.ErrInvalid)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-05", Scope: One, Start: ptr("2027-01-05T14:00")})
	refused(t, "a day without it", err, pages.ErrNotFound)
	moved, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-04", Scope: One, Start: ptr("2027-01-05T14:00")})
	e.check(err)
	if !moved.Moved || moved.Day != "2027-01-04" || moved.End.Sub(moved.Start) != time.Hour {
		t.Errorf("moved = %+v", moved)
	}
	refused(t, "cancel without saying which", e.Cancel(ctx, e.an, ev.ID, "2027-01-11", "", nil), pages.ErrInvalid)
	e.check(e.Cancel(ctx, e.an, ev.ID, "2027-01-11", One, nil))
	want(t, "list", e.list(e.binh, "2026-12-28", "2027-02-28"), "Họp@12-28T09:00 Họp@01-05T14:00 Họp@01-18T09:00 Họp@01-25T09:00 Họp@02-01T09:00")
	_, err = e.Get(ctx, e.binh, ev.ID, "2027-01-11")
	refused(t, "a cancelled day", err, pages.ErrNotFound)
	want(t, "told", e.told(e.binh), "an mời bạn dự “Họp”, lặp lại từ 09:00 28/12/2026 (Asia/Ho_Chi_Minh)\n"+
		"an đã dời một lần của “Họp” sang 14:00 05/01/2027 (Asia/Ho_Chi_Minh)\nan đã huỷ “Họp”, 09:00 11/01/2027 (Asia/Ho_Chi_Minh)")
	want(t, "told the one who did it", e.told(e.an), "")
	got, err := e.Get(ctx, e.binh, ev.ID, "2027-01-18")
	if err != nil || got.Answer != Maybe {
		t.Errorf("the answer is gone: %+v %v", got, err)
	}
}

func TestAllFromHere(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp", e.binh.ID, e.em.ID))
	e.check(e.Answer(ctx, e.binh, ev.ID, Yes))
	for _, day := range []string{"2027-01-04", "2027-01-25"} {
		_, err := e.Update(ctx, e.an, ev.ID, Change{Day: day, Scope: One, Start: ptr(day + "T15:00")})
		e.check(err)
	}
	e.check(e.Cancel(ctx, e.an, ev.ID, "2027-02-01", One, nil))
	before := e.stored()
	next, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-11", Scope: Following, Title: ptr("Họp mới")})
	e.check(err)
	if next.ID == ev.ID || next.Day != "2027-01-11" || next.Repeat.Times != 4 {
		t.Errorf("next = %+v", next)
	}
	want(t, "list", e.list(e.binh, "2026-12-28", "2027-03-31"),
		"Họp@12-28T09:00 Họp@01-04T15:00 Họp mới@01-11T09:00 Họp mới@01-18T09:00 Họp mới@01-25T15:00")
	if e.stored() != before {
		t.Error("a new title told people")
	}
	got, err := e.Get(ctx, e.binh, next.ID, "")
	if err != nil || got.Answer != Yes {
		t.Errorf("answer after a new title = %q %v", got.Answer, err)
	}
	last, err := e.Update(ctx, e.an, next.ID, Change{Day: "2027-01-18", Scope: Following, Start: ptr("2027-01-19T10:00"), End: ptr("2027-01-19T11:30"), People: ptr([]int64{e.binh.ID, e.admin.ID})})
	e.check(err)
	want(t, "list", e.list(e.binh, "2027-01-11", "2027-03-31"), "Họp mới@01-11T09:00 Họp mới@01-19T10:00 Họp mới@01-26T10:00 Họp mới@02-02T10:00")
	got, err = e.Get(ctx, e.binh, last.ID, "")
	if err != nil || got.Answer != "" || got.Invited != true || len(got.People) != 3 {
		t.Errorf("after a new time = %+v %v", got, err)
	}
	if told := e.told(e.binh); !strings.HasSuffix(told, "an đã đổi giờ hoặc nơi của “Họp mới”, nay lặp lại từ 10:00 19/01/2027 (Asia/Ho_Chi_Minh)") {
		t.Errorf("told = %s", told)
	}
	want(t, "a new person", e.told(e.admin), "an mời bạn dự “Họp mới”, lặp lại từ 10:00 19/01/2027 (Asia/Ho_Chi_Minh)")
	same, err := e.Update(ctx, e.an, last.ID, Change{Day: "2027-01-19", Scope: Following, Place: ptr("Phòng 2")})
	if err != nil || same.ID != last.ID {
		t.Errorf("a change from the first day makes another series: %v", err)
	}
	e.check(e.Cancel(ctx, e.an, last.ID, "2027-01-26", Following, nil))
	want(t, "list", e.list(e.binh, "2027-01-11", "2027-03-31"), "Họp mới@01-11T09:00 Họp mới@01-19T10:00")
	e.check(e.Cancel(ctx, e.an, last.ID, "2027-01-19", Following, nil))
	_, err = e.Get(ctx, e.binh, last.ID, "")
	refused(t, "a series without days", err, pages.ErrNotFound)
}

func TestAMonthlyMeetingOnTheLastDayStaysThere(t *testing.T) {
	e := newEnv(t)
	in := Input{Title: "Chốt", Start: "2026-12-31", End: "2026-12-31", AllDay: true, Repeat: Repeat{Every: Monthly, Times: 5}}
	ev := e.make(e.an, in)
	next, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-02-28", Scope: Following, Title: ptr("Chốt sổ")})
	e.check(err)
	l, _, err := e.List(ctx, e.binh, Query{From: "2026-12-01", To: "2027-06-30", Zone: ict})
	e.check(err)
	var got []string
	for _, x := range l {
		got = append(got, x.FromDay)
	}
	want(t, "days", strings.Join(got, " "), "2026-12-31 2027-01-31 2027-02-28 2027-03-31 2027-04-30")
	if next.Remaining() != 3 {
		t.Errorf("remaining = %d", next.Remaining())
	}
}

func TestWeekdayFollowsAMoveOfTheWholeSeries(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, weekly("Họp"))
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2026-12-28", Scope: Following, Start: ptr("2026-12-29T09:00")})
	e.check(err)
	want(t, "list", e.list(e.an, "2026-12-28", "2027-01-08"), "Họp@12-29T09:00 Họp@01-05T09:00")
}

func TestOnlyTheAuthorOrAnAdministratorWhoSeesItChanges(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, meeting("Họp", e.binh.ID))
	_, err := e.Update(ctx, e.binh, ev.ID, Change{Title: ptr("x")})
	refused(t, "an invited person changes", err, pages.ErrForbidden)
	refused(t, "an invited person cancels", e.Cancel(ctx, e.binh, ev.ID, "", "", nil), pages.ErrForbidden)
	refused(t, "someone not invited answers", e.Answer(ctx, e.em, ev.ID, Yes), pages.ErrForbidden)
	refused(t, "a strange answer", e.Answer(ctx, e.binh, ev.ID, "perhaps"), pages.ErrInvalid)
	_, err = e.Update(ctx, e.admin, ev.ID, Change{Title: ptr("Họp đội"), Version: ptr(int64(1))})
	e.check(err)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Title: ptr("cũ"), Version: ptr(int64(1))})
	refused(t, "from an old copy", err, ErrStale)
	refused(t, "cancel from an old copy", e.Cancel(ctx, e.an, ev.ID, "", "", ptr(int64(1))), ErrStale)
}

func TestTheLinkedPageShowsOnlyToThoseWhoCanOpenIt(t *testing.T) {
	e := newEnv(t)
	id := e.page(e.an, "Tài liệu")
	in := meeting("Họp", e.binh.ID)
	in.Page = id
	ev := e.make(e.an, in)
	if ev.PageTitle != "Tài liệu" || ev.PageID != id {
		t.Errorf("author sees %+v", ev)
	}
	got, err := e.Get(ctx, e.binh, ev.ID, "")
	if err != nil || got.PageID != "" || got.PageTitle != "" {
		t.Errorf("someone without access sees %+v %v", got, err)
	}
	_, err = e.Update(ctx, e.admin, ev.ID, Change{Page: ptr("")})
	refused(t, "removing a link one cannot see", err, pages.ErrInvalid)
	_, err = e.Update(ctx, e.admin, ev.ID, Change{Title: ptr("Họp 2")})
	e.check(err)
	if got, err = e.Get(ctx, e.an, ev.ID, ""); err != nil || got.PageID != id {
		t.Errorf("the link is gone: %+v %v", got, err)
	}
	e.check(e.ps.Delete(ctx, e.an, id))
	if got, err = e.Get(ctx, e.an, ev.ID, ""); err != nil || got.PageID != "" {
		t.Errorf("a page in the trash shows: %+v %v", got, err)
	}
}

func TestOldNoticesFollowAccess(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.binh, e.em)
	in := meeting("Riêng", e.binh.ID, e.em.ID)
	in.Private, in.Workspace = true, ws
	ev := e.make(e.an, in)
	if e.told(e.em) == "" {
		t.Fatal("no invitation")
	}
	_, err := e.Update(ctx, e.an, ev.ID, Change{People: ptr([]int64{e.binh.ID})})
	e.check(err)
	want(t, "someone no longer invited", e.told(e.em), "")
	e.check(e.Cancel(ctx, e.an, ev.ID, "", "", nil))
	want(t, "after it is cancelled", e.told(e.binh), "an đã huỷ “Riêng”, 09:00 28/12/2026 (Asia/Ho_Chi_Minh)")
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	want(t, "after leaving the workspace", e.told(e.binh), "")
	if e.pushed != 3 {
		t.Errorf("pushed %d notes, want 3", e.pushed)
	}
}

func TestAnEventMadeInsideTheCallersTransaction(t *testing.T) {
	e := newEnv(t)
	in := meeting("Chung", e.binh.ID)
	in.Zone, in.Page = saigon, e.page(e.an, "Trang")
	for _, keep := range []bool{false, true} {
		tx, err := e.d.BeginTx(ctx, nil)
		e.check(err)
		limited, stop := context.WithTimeout(ctx, 5*time.Second)
		id, committed, err := e.CreateTx(limited, tx, e.an, in)
		stop()
		e.check(err)
		if !keep {
			e.check(tx.Rollback())
			if e.stored() != 0 || e.list(e.an, "2026-12-28", "2026-12-28") != "" || e.pushed != 0 {
				t.Error("a rollback left something")
			}
			continue
		}
		e.check(tx.Commit())
		committed()
		if _, err := e.Get(ctx, e.binh, id, ""); err != nil || e.stored() != 1 || e.pushed != 1 || len(e.audited) != 1 {
			t.Errorf("after the commit: %v, %d stored, %d pushed, %q", err, e.stored(), e.pushed, e.audited)
		}
	}
}

func TestBusyTimesAreThePersonsOwn(t *testing.T) {
	e := newEnv(t)
	e.make(e.an, weekly("Họp", e.binh.ID))
	no := e.make(e.an, Input{Title: "Không đi", Start: "2027-01-05T09:00", End: "2027-01-05T10:00", People: []int64{e.binh.ID}})
	e.check(e.Answer(ctx, e.binh, no.ID, No))
	e.make(e.an, Input{Title: "Người khác", Start: "2027-01-06T09:00", End: "2027-01-06T10:00"})
	e.make(e.em, Input{Title: "Cả ngày", Start: "2027-01-07", End: "2027-01-08", AllDay: true, People: []int64{e.binh.ID}})
	from := time.Date(2027, 1, 4, 9, 30, 0, 0, ict)
	to := from.AddDate(0, 0, 7).Add(-time.Hour)
	spans, until, err := e.Busy(ctx, e.d, e.binh.ID, from, to)
	e.check(err)
	var got []string
	for _, s := range spans {
		got = append(got, fmt.Sprint(s.Start.In(ict).Format("01-02T15:04"), "–", s.End.In(ict).Format("01-02T15:04"), " ", s.AllDay))
	}
	want(t, "busy", strings.Join(got, "\n"), "01-04T09:00–01-04T10:00 false\n01-07T00:00–01-09T00:00 true")
	if !until.Equal(to) {
		t.Errorf("busy stops at %s", until)
	}
}

func (e *env) remind() {
	e.t.Helper()
	e.check(e.SendReminders(ctx))
}

func TestRemindersGoOnceAndNeverForWhatIsOver(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp", e.binh.ID, e.em.ID)
	in.Remind, in.Repeat = 60, Repeat{Every: Daily, Times: 10}
	ev := e.make(e.an, in)
	e.check(e.Answer(ctx, e.em, ev.ID, No))
	base := e.stored()
	at := func(day, hour, minute int) { e.now = time.Date(2026, 12, day, hour, minute, 0, 0, ict) }
	at(28, 7, 59)
	e.remind()
	if e.stored() != base {
		t.Fatal("too early")
	}
	at(28, 8, 0)
	e.remind()
	e.remind()
	if got := e.stored() - base; got != 2 {
		t.Fatalf("reminders = %d, want the author and one person", got)
	}
	want(t, "text", e.told(e.binh)[strings.Index(e.told(e.binh), "\n")+1:], "Nhắc sự kiện “Họp”, 09:00 28/12/2026 (Asia/Ho_Chi_Minh)")
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2026-12-28", Scope: Following, Title: ptr("Họp đội")})
	e.check(err)
	e.remind()
	if got := e.stored() - base; got != 2 {
		t.Errorf("a new title reminds again: %d", got)
	}
	at(31, 9, 30)
	e.remind()
	e.remind()
	if got := e.stored() - base; got != 4 {
		t.Errorf("after three days down = %d, want only the one still running", got)
	}
	at(31, 23, 0)
	e.remind()
	e.now = time.Date(2027, 3, 1, 0, 0, 0, 0, ict)
	e.remind()
	if got := e.stored() - base; got != 4 {
		t.Errorf("reminded of what is over: %d", got)
	}
	var left int
	e.check(e.d.QueryRow(`SELECT count(*) FROM team_events WHERE remind_at IS NOT NULL`).Scan(&left))
	if left != 0 {
		t.Error("the job still looks at a finished series")
	}
}

func TestADayBeforeAWholeDayOverTheYearEnd(t *testing.T) {
	e := newEnv(t)
	e.make(e.an, Input{Title: "Tết dương", Start: "2027-01-01", End: "2027-01-01", AllDay: true, Remind: 1440, People: []int64{e.binh.ID}})
	base := e.stored()
	e.now = time.Date(2026, 12, 30, 23, 59, 0, 0, ict)
	e.remind()
	if e.stored() != base {
		t.Error("too early")
	}
	e.now = time.Date(2026, 12, 31, 0, 1, 0, 0, ict).UTC()
	e.remind()
	if e.stored() != base+2 {
		t.Error("no reminder just after midnight in +07")
	}
}

func TestNobodyWhoLeftIsRemindedOrTold(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp", e.binh.ID)
	in.Remind = 10
	ev := e.make(e.an, in)
	e.check(e.users.RemoveAllowed(ctx, e.binh.Email))
	base := e.stored()
	_, err := e.Update(ctx, e.an, ev.ID, Change{Place: ptr("Phòng 3")})
	e.check(err)
	e.now = time.Date(2026, 12, 28, 8, 55, 0, 0, ict)
	e.remind()
	if got := e.stored() - base; got != 1 {
		t.Errorf("notes = %d, want only the author's reminder", got)
	}
}

func TestTwoHundredPeople(t *testing.T) {
	e := newEnv(t)
	var ids []int64
	for i := range 200 {
		ids = append(ids, e.user(fmt.Sprintf("p%d@example.com", i)).ID)
	}
	in := meeting("Toàn đội", ids...)
	in.Remind = 10
	began := time.Now()
	ev := e.make(e.an, in)
	e.now = time.Date(2026, 12, 28, 8, 50, 0, 0, ict)
	e.remind()
	if got := e.stored(); got != 200+201 {
		t.Errorf("notes = %d", got)
	}
	if len(ev.People) != 201 || time.Since(began) > 5*time.Second {
		t.Errorf("%d people, %s", len(ev.People), time.Since(began))
	}
}

func TestOnlyWebAddressesBecomeLinks(t *testing.T) {
	for place, want := range map[string]string{
		"https://meet.example.test/a?b=1": "https://meet.example.test/a?b=1", "http://example.test": "http://example.test", "HTTPS://example.test/x": "https://example.test/x",
		"javascript:alert(1)": "", "Phòng 2": "", "https://": "", "data:text/html,x": "", "https://example.test/a b": "", "//example.test": "", "ftp://example.test": "",
	} {
		if got := (Event{Place: place}).Link(); got != want {
			t.Errorf("%q = %q, want %q", place, got, want)
		}
	}
}

func TestTheOtherWeekdaysMoveAlong(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp")
	in.Repeat = Repeat{Every: Weekly, Times: 5, On: []string{"mon", "sat"}}
	ev := e.make(e.an, in)
	_, err := e.Update(ctx, e.an, ev.ID, Change{Day: "2027-01-02", Scope: Following, Start: ptr("2027-01-03T09:00")})
	e.check(err)
	want(t, "list", e.list(e.an, "2026-12-28", "2027-02-28"), "Họp@12-28T09:00 Họp@01-03T09:00 Họp@01-05T09:00 Họp@01-10T09:00 Họp@01-12T09:00")
}

func TestAMeetingInAnotherZoneKeepsItsOwnClock(t *testing.T) {
	e := newEnv(t)
	in := Input{Title: "Gọi", Start: "2027-03-22T09:00", End: "2027-03-22T10:00", Zone: "Europe/Berlin", Repeat: Repeat{Every: Weekly, Times: 2}}
	e.make(e.an, in)
	want(t, "list", e.list(e.an, "2027-03-01", "2027-04-30"), "Gọi@03-22T15:00 Gọi@03-29T14:00")
}

func TestTheSecondOfTwoEqualHoursIsKept(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, Input{Title: "Đêm", Start: "2027-10-31T02:30:00+01:00", End: "2027-10-31T03:30:00+01:00", Zone: "Europe/Berlin"})
	got, err := e.Update(ctx, e.an, ev.ID, Change{Title: ptr("Đêm đổi giờ")})
	if err != nil || got.Start.Format(time.RFC3339) != "2027-10-31T01:30:00Z" || got.End.Sub(got.Start) != time.Hour {
		t.Errorf("%v %v %v", got.Start, got.End, err)
	}
}

func TestAnAdministratorMayMakePrivateWhatTheyWillNoLongerSee(t *testing.T) {
	e := newEnv(t)
	ev := e.make(e.an, meeting("Họp"))
	_, err := e.Update(ctx, e.admin, ev.ID, Change{Private: ptr(true)})
	e.check(err)
	_, err = e.Get(ctx, e.admin, ev.ID, "")
	refused(t, "afterwards", err, pages.ErrNotFound)
}

func TestMovingToAWorkspaceChecksEveryone(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.em)
	ev := e.make(e.an, meeting("Họp", e.binh.ID, e.em.ID))
	_, err := e.Update(ctx, e.an, ev.ID, Change{Workspace: &ws})
	refused(t, "someone outside is invited", err, pages.ErrInvalid)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Workspace: &ws, People: ptr([]int64{e.em.ID})})
	e.check(err)
	_, err = e.Get(ctx, e.binh, ev.ID, "")
	refused(t, "outside the workspace", err, pages.ErrNotFound)
	other := e.workspace("Khác", e.em)
	_, err = e.Update(ctx, e.an, ev.ID, Change{Workspace: &other})
	refused(t, "a workspace the author is not in", err, pages.ErrNotFound)
}

func TestCancellingEveryDayLeavesNoEvent(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp")
	in.Repeat = Repeat{Every: Daily, Times: 2}
	ev := e.make(e.an, in)
	e.check(e.Cancel(ctx, e.an, ev.ID, "2026-12-28", One, nil))
	e.check(e.Cancel(ctx, e.an, ev.ID, "2026-12-29", One, nil))
	var n int
	e.check(e.d.QueryRow(`SELECT count(*) FROM team_events`).Scan(&n))
	if n != 0 {
		t.Error("an event without days is still stored")
	}
}

func TestAChangeJustBeforeTheJobKeepsTheReminder(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp", e.binh.ID)
	in.Remind = 60
	ev := e.make(e.an, in)
	base := e.stored()
	e.now = time.Date(2026, 12, 28, 8, 0, 5, 0, ict)
	_, err := e.Update(ctx, e.an, ev.ID, Change{Note: ptr("mang laptop")})
	e.check(err)
	e.remind()
	e.remind()
	if got := e.stored() - base; got != 2 {
		t.Errorf("a change just before the job ran: %d reminders", got)
	}
}

func TestWholeDaysKeepTheirLengthWhenTheClocksGoBack(t *testing.T) {
	e := newEnv(t)
	for zone, day := range map[string]string{"Europe/Berlin": "2027-10-31", "America/New_York": "2027-11-07"} {
		ev := e.make(e.an, Input{Title: "Nghỉ", Start: day, End: day, AllDay: true, Zone: zone, Repeat: Repeat{Every: Daily, Times: 3}})
		got, err := e.Update(ctx, e.an, ev.ID, Change{Day: day, Scope: Following, Title: ptr("Nghỉ lễ")})
		if err != nil || got.FromDay != day || got.ToDay != day {
			t.Errorf("%s: a new title gives %s–%s %v", zone, got.FromDay, got.ToDay, err)
		}
		got, err = e.Update(ctx, e.an, ev.ID, Change{Day: day, Scope: One, Start: ptr("2027-12-01")})
		if err != nil || got.FromDay != "2027-12-01" || got.ToDay != "2027-12-01" {
			t.Errorf("%s: a move gives %s–%s %v", zone, got.FromDay, got.ToDay, err)
		}
	}
}

func TestAPageFilterTellsNothingAboutAClosedPage(t *testing.T) {
	e := newEnv(t)
	in := meeting("Họp")
	in.Page = e.page(e.an, "Kín")
	e.make(e.an, in)
	for u, n := range map[int64]int{e.an.ID: 1, e.binh.ID: 0} {
		l, _, err := e.List(ctx, auth.User{ID: u}, Query{From: "2026-12-01", To: "2026-12-31", Zone: ict, Page: in.Page})
		if err != nil || len(l) != n {
			t.Errorf("user %d finds %d events by the page, want %d (%v)", u, len(l), n, err)
		}
	}
}

func TestOneBrokenEventDoesNotStopTheOtherReminders(t *testing.T) {
	e := newEnv(t)
	in := meeting("Hỏng", e.binh.ID)
	in.Remind = 60
	bad := e.make(e.an, in)
	in.Title = "Lành"
	in.Start, in.End = "2026-12-28T09:01", "2026-12-28T10:01"
	e.make(e.an, in)
	base := e.stored()
	_, err := e.d.Exec(`CREATE TRIGGER broken BEFORE UPDATE ON team_events WHEN old.id = '` + bad.ID + `' BEGIN SELECT RAISE(ABORT, 'broken'); END`)
	e.check(err)
	e.now = time.Date(2026, 12, 28, 8, 5, 0, 0, ict)
	if err := e.SendReminders(ctx); err == nil {
		t.Error("the failure is not reported")
	}
	if got := e.stored() - base; got != 2 {
		t.Errorf("notes = %d, want those of the healthy event", got)
	}
}

func TestTwoCancellationsOfOneEventAreJudgedApart(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kho", e.an, e.binh)
	for i, place := range []int64{0, ws} {
		n, err := notify.EventNotes(notify.EventRef{What: notify.EventCancelled, ID: "gone", Day: "2026-12-28", Workspace: place, Title: fmt.Sprint("Lần ", i), Gone: true, Start: e.now.Unix(), Zone: "UTC"}, e.an.ID, []int64{e.binh.ID})
		e.check(err)
		_, err = e.notes.Insert(ctx, n)
		e.check(err)
	}
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	if told := e.told(e.binh); !strings.Contains(told, "Lần 0") || strings.Contains(told, "Lần 1") {
		t.Errorf("told = %q", told)
	}
}

func TestWhoLeftOrBecameAGuestIsGoneFromAnEvent(t *testing.T) {
	e := newEnv(t)
	gone := e.user("gone@example.com")
	ev := e.make(e.an, meeting("Họp", e.binh.ID, e.em.ID, gone.ID))
	e.check(e.users.RemoveAllowed(ctx, e.binh.Email))
	e.check(e.users.RemoveAllowed(ctx, gone.Email))
	e.check(e.ps.InviteGuest(ctx, e.an, e.page(e.an, "Trang"), gone.Email, "view", time.Now().Add(time.Hour)))
	from := time.Date(2026, 12, 28, 0, 0, 0, 0, ict)
	for _, c := range []struct {
		who  auth.User
		want int
	}{{e.an, 1}, {e.em, 1}, {e.binh, 0}, {gone, 0}} {
		busy, _, err := e.Busy(ctx, e.d, c.who.ID, from, from.Add(24*time.Hour))
		if err != nil || len(busy) != c.want {
			t.Errorf("%s is busy %v %v, want %d", c.who.Email, busy, err, c.want)
		}
	}
	got, err := e.Update(ctx, e.an, ev.ID, Change{Title: ptr("Tên mới")})
	if err != nil || got.Title != "Tên mới" || len(got.People) != 2 {
		t.Errorf("after a new title = %q %+v %v", got.Title, got.People, err)
	}
}

func TestRemindersAcrossTheDateLineAndAfterAPause(t *testing.T) {
	for name, c := range map[string]struct{ start, end, zone, now string }{
		"early in the east":            {"2026-12-28T06:00", "2026-12-28T07:00", saigon, "2026-12-27T22:55:00Z"},
		"evening in the west":          {"2026-12-28T20:00", "2026-12-28T21:00", "America/Bogota", "2026-12-29T00:55:00Z"},
		"far east":                     {"2026-12-28T00:05", "2026-12-28T01:00", "Pacific/Kiritimati", "2026-12-27T09:58:00Z"},
		"started days ago, still runs": {"2026-12-28T09:00", "2026-12-31T09:00", saigon, "2026-12-30T12:00:00Z"},
	} {
		e := newEnv(t)
		e.now = time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
		in := Input{Title: "Họp", Start: c.start, End: c.end, Zone: c.zone, Remind: 10}
		e.make(e.an, in)
		now, err := time.Parse(time.RFC3339, c.now)
		e.check(err)
		e.now = now
		e.remind()
		e.remind()
		if n := e.stored(); n != 1 {
			t.Errorf("%s: %d reminders, want 1", name, n)
		}
	}
}

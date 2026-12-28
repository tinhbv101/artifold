package timechoice

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

const saigon = "Asia/Ho_Chi_Minh"

type env struct {
	*Service
	t                             *testing.T
	d                             *sql.DB
	users                         *auth.Store
	ps                            *pages.Service
	notes                         *notify.Store
	meets                         *teamevents.Service
	off                           *timeoff.Service
	now                           time.Time
	audited                       []string
	pushed                        int
	admin, an, binh, chi, outside auth.User
}

func newEnv(t *testing.T) *env { return newEnvAt(t, time.Date(2026, 12, 28, 0, 5, 0, 0, ict)) }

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
	e.users = auth.NewStore(d, admin, time.Hour, time.Now)
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 5}, nil, clock)
	e.notes = notify.NewStore(d, clock)
	audit := func(_ context.Context, _ int64, action, _ string, details map[string]any) {
		b, _ := json.Marshal(details)
		e.audited = append(e.audited, action+" "+string(b))
	}
	push := func(n []notify.Note) { e.pushed += len(n) }
	e.meets = teamevents.New(teamevents.Deps{DB: d, Pages: e.ps, Notify: e.notes, AdminEmail: admin, Now: clock, Audit: audit, Push: push})
	e.off = timeoff.New(timeoff.Deps{DB: d, AdminEmail: admin, Now: clock, Notify: e.notes, Audit: audit, Push: push})
	e.Service = New(Deps{DB: d, Events: e.meets, TimeOff: e.off, Notify: e.notes, AdminEmail: admin, Now: clock, Push: push})
	e.admin = e.user(admin)
	e.admin.IsAdmin = true
	e.an, e.binh, e.chi, e.outside = e.user("an@example.com"), e.user("binh@example.com"), e.user("chi@example.com"), e.user("ngoai@example.com")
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

func question(people ...int64) Input {
	return Input{Title: "Họp", Zone: saigon, Minutes: 60, People: people, Starts: []string{"2026-12-31T09:00", "2026-12-30T14:00", "2027-01-01T08:00"}}
}

func (e *env) ask(u auth.User, in Input) Choice {
	e.t.Helper()
	c, err := e.Ask(ctx, u, in)
	e.check(err)
	return c
}

func (e *env) get(u auth.User, id string) Choice {
	e.t.Helper()
	c, err := e.Get(ctx, u, id)
	e.check(err)
	return c
}

func (e *env) answer(u auth.User, id string, words ...string) {
	e.t.Helper()
	e.check(e.Answer(ctx, u, id, answers(words...)))
}

func answers(words ...string) []Answer {
	var out []Answer
	for i, w := range words {
		out = append(out, Answer{i + 1, w})
	}
	return out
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

func (e *env) events() (n int) {
	e.t.Helper()
	e.check(e.d.QueryRow(`SELECT count(*) FROM team_events`).Scan(&n))
	return n
}

func (e *env) json(u auth.User, id string) string {
	e.t.Helper()
	b, err := json.Marshal(e.get(u, id).JSON("https://app.example.test"))
	e.check(err)
	return string(b)
}

func names(c Choice) string {
	var out []string
	for _, p := range c.People {
		out = append(out, p.Name+":"+strings.Join(p.Answers, ","))
	}
	return strings.Join(out, " ")
}

func TestAskAnswerAndDecide(t *testing.T) {
	e := newEnv(t)
	in := question(e.binh.ID, e.chi.ID, e.binh.ID, e.an.ID)
	in.Title, in.Place, in.Note, in.Private = "  Họp   quý ", "Phòng 2", "Mang laptop", true
	c := e.ask(e.an, in)
	if c.Title != "Họp quý" || !c.CanDecide || c.Asked || c.State != Open || len(c.Slots) != 3 || c.Slots[0].Start.In(ict).Format("01-02T15:04") != "12-30T14:00" || !c.Closes.Equal(c.Slots[2].Start) {
		t.Fatalf("asked = %+v", c)
	}
	if got := names(c); got != "binh:,, chi:,," {
		t.Errorf("people = %q", got)
	}
	want := "an hỏi bạn rảnh lúc nào cho “Họp quý”, hãy trả lời trước 08:00 01/01/2027 (Asia/Ho_Chi_Minh)"
	if e.told(e.binh) != want || e.told(e.an) != "" || e.pushed != 2 {
		t.Errorf("told %q, the author %q, pushed %d", e.told(e.binh), e.told(e.an), e.pushed)
	}
	e.answer(e.binh, c.ID, Yes, Maybe, No)
	e.answer(e.binh, c.ID, Yes, Yes, No)
	c = e.get(e.chi, c.ID)
	if names(c) != "binh:yes,yes,no chi:,," || c.Slots[0].Yes != 1 || c.Slots[2].No != 1 || c.CanDecide || !c.Asked || c.Answered != 1 {
		t.Errorf("chi reads %+v", c)
	}
	c, err := e.Decide(ctx, e.an, c.ID, 2)
	e.check(err)
	if c.State != Decided || c.Chosen != 2 || c.EventID == "" {
		t.Fatalf("decided = %+v", c)
	}
	ev, err := e.meets.Get(ctx, e.binh, c.EventID, "")
	e.check(err)
	if ev.Title != "Họp quý" || ev.Place != "Phòng 2" || ev.Note != "Mang laptop" || !ev.Private || ev.Zone != saigon || !ev.Start.Equal(c.Slots[1].Start) || !ev.End.Equal(c.Slots[1].End) || len(ev.People) != 3 {
		t.Errorf("event = %+v", ev)
	}
	if got := strings.Split(e.told(e.binh), "\n"); len(got) != 2 || !strings.Contains(got[1], "mời bạn dự") || e.pushed != 4 {
		t.Errorf("told after deciding %q, pushed %d", got, e.pushed)
	}
	if len(e.audited) != 0 {
		t.Errorf("a private question is in the audit log: %q", e.audited)
	}
}

func TestDecidingMakesOneEvent(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids, refused := map[string]bool{}, 0
	for i := range 12 {
		wg.Go(func() {
			got, err := e.Decide(ctx, e.an, c.ID, 1+i%2)
			mu.Lock()
			defer mu.Unlock()
			if errors.Is(err, pages.ErrInvalid) {
				refused++
			} else if err != nil {
				t.Error(err)
			} else {
				ids[got.EventID] = true
			}
		})
	}
	wg.Wait()
	if len(ids) != 1 || refused != 6 || e.events() != 1 {
		t.Errorf("events %v, refused %d, stored %d", ids, refused, e.events())
	}
	if n := strings.Count(e.told(e.binh), "mời bạn dự"); n != 1 {
		t.Errorf("binh is invited %d times", n)
	}
	c = e.get(e.an, c.ID)
	e.check(e.meets.Cancel(ctx, e.an, c.EventID, "", "", nil))
	again, err := e.Decide(ctx, e.an, c.ID, c.Chosen)
	if err != nil || again.EventID != "" || again.State != Decided || e.events() != 0 {
		t.Errorf("after cancelling the event = %+v %v, %d events", again, err, e.events())
	}
	if err := e.Close(ctx, e.an, c.ID); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("closing a decided question = %v", err)
	}
}

func TestDecidingWhileTheQuestionCloses(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	e.now = c.Slots[0].Start.Add(-time.Second)
	e.answer(e.binh, c.ID, Yes, No, No)
	e.now = c.Slots[0].Start
	if _, err := e.Decide(ctx, e.an, c.ID, 1); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a slot that has begun = %v", err)
	}
	if err := e.Answer(ctx, e.binh, c.ID, answers(No, No, Yes)); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("another answer for a slot that has begun = %v", err)
	}
	e.answer(e.binh, c.ID, Yes, Maybe, No)
	e.now = c.Closes.Add(-time.Second)
	e.check(e.Answer(ctx, e.binh, c.ID, []Answer{{3, Yes}}))
	if got := names(e.get(e.an, c.ID)); got != "binh:yes,maybe,yes" {
		t.Errorf("only the open slot = %q", got)
	}
	e.now = c.Closes
	if got := e.get(e.an, c.ID); got.State != Closed || got.Chosen != 0 {
		t.Errorf("after the last slot = %+v", got)
	}
	if _, err := e.Decide(ctx, e.an, c.ID, 3); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("deciding too late = %v", err)
	}
	if err := e.Answer(ctx, e.binh, c.ID, answers(Yes, Yes, No)); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("answering too late = %v", err)
	}
	e.check(e.Close(ctx, e.an, c.ID))
	e.now = c.Closes.Add(-time.Hour)
	c = e.ask(e.an, Input{Title: "Khác", Zone: saigon, Minutes: 30, People: []int64{e.binh.ID}, Starts: []string{"2027-01-02T09:00", "2027-01-02T10:00"}})
	e.check(e.Close(ctx, e.an, c.ID))
	e.check(e.Close(ctx, e.an, c.ID))
	if _, err := e.Decide(ctx, e.an, c.ID, 1); !errors.Is(err, pages.ErrInvalid) || e.events() != 0 || strings.Contains(e.told(e.binh), "huỷ") {
		t.Errorf("deciding a closed question = %v", err)
	}
}

func TestAFailedDecisionLeavesTheQuestionOpen(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO team_events(id, title, author_id, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at) SELECT 'x' || i, 'x', ?, 'UTC', 1, 2, '1970-01-01', 1, ?, 1 FROM n`,
		teamevents.MaxOwn, e.an.ID, e.now.AddDate(1, 0, 0).Unix())
	e.check(err)
	if _, err := e.Decide(ctx, e.an, c.ID, 1); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("at the limit = %v", err)
	}
	if got := e.get(e.an, c.ID); got.State != Open || got.Chosen != 0 || e.events() != teamevents.MaxOwn {
		t.Errorf("after a failure = %+v", got)
	}
}

func TestOnlyAskedPeopleKnowOfAQuestion(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	for name, u := range map[string]auth.User{"a member": e.outside, "an administrator": e.admin, "a guest": {ID: e.binh.ID, External: true}} {
		for id := range map[string]bool{c.ID: true, "NOPE": true} {
			_, errGet := e.Get(ctx, u, id)
			_, errDecide := e.Decide(ctx, u, id, 99)
			for what, err := range map[string]error{"get": errGet, "decide": errDecide, "close": e.Close(ctx, u, id), "answer": e.Answer(ctx, u, id, nil)} {
				if err != pages.ErrNotFound {
					t.Errorf("%s, %s of %s = %v", name, what, id, err)
				}
			}
		}
	}
	for u, n := range map[*auth.User]int{&e.an: 1, &e.binh: 1, &e.outside: 0, &e.admin: 0} {
		if l, more, err := e.List(ctx, *u); err != nil || more || len(l) != n {
			t.Errorf("%s lists %+v %v", u.Email, l, err)
		}
	}
	if _, err := e.Decide(ctx, e.binh, c.ID, 1); err != pages.ErrForbidden {
		t.Errorf("an asked person decides: %v", err)
	}
	if err := e.Close(ctx, e.binh, c.ID); err != pages.ErrForbidden {
		t.Errorf("an asked person closes: %v", err)
	}
	if err := e.Answer(ctx, e.an, c.ID, answers(Yes, Yes, Yes)); err != pages.ErrForbidden {
		t.Errorf("the author answers: %v", err)
	}
}

func TestOtherEventsStayWithTheAnsweringPerson(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID, e.chi.ID))
	before := map[string]string{"an": e.json(e.an, c.ID), "chi": e.json(e.chi, c.ID)}
	_, err := e.meets.Create(ctx, e.binh, teamevents.Input{Title: "Khám bệnh", Private: true, Zone: saigon, Start: "2026-12-30T14:30", End: "2026-12-30T15:30"})
	e.check(err)
	_, err = e.meets.Create(ctx, e.binh, teamevents.Input{Title: "Liền sau", Private: true, Zone: saigon, Start: "2026-12-31T10:00", End: "2026-12-31T11:00"})
	e.check(err)
	for name, u := range map[string]auth.User{"an": e.an, "chi": e.chi} {
		if got := e.json(u, c.ID); got != before[name] {
			t.Errorf("%s sees a difference:\n%s\n%s", name, before[name], got)
		}
	}
	_, err = e.meets.Create(ctx, e.an, teamevents.Input{Title: "Việc của an", Private: true, Zone: saigon, Start: "2026-12-30T14:30", End: "2026-12-30T15:30"})
	e.check(err)
	if got := e.json(e.an, c.ID); got != before["an"] {
		t.Errorf("the author is shown marks of their own events: %s", got)
	}
	got := e.get(e.binh, c.ID)
	if got.Slots[0].Taken != Busy || got.Slots[1].Taken != "" || got.Slots[2].Taken != "" || strings.Contains(e.json(e.binh, c.ID), "Khám") {
		t.Errorf("binh's marks = %+v", got.Slots)
	}
	_, err = e.off.Save(ctx, e.binh, timeoff.Input{From: "2026-12-31", To: "2026-12-31", Part: timeoff.Morning})
	e.check(err)
	mine, author, other := e.get(e.binh, c.ID), e.get(e.an, c.ID), e.json(e.chi, c.ID)
	if mine.Slots[1].Taken != Away || !slices.Equal(author.People[0].Away, []int{2}) || other != before["chi"] {
		t.Errorf("away: self %+v, author %+v, other same: %v", mine.Slots, author.People, other == before["chi"])
	}
	_, err = e.Decide(ctx, e.an, c.ID, 1)
	e.check(err)
	for _, s := range e.get(e.binh, c.ID).Slots {
		if s.Taken != "" {
			t.Errorf("a closed question still marks slot %d", s.N)
		}
	}
}

func TestTooManyEventsNeverLookFree(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	for i := range teamevents.MaxListed + 3 {
		start := time.Date(2026, 12, 30, 7, 0, 0, 0, time.UTC).Add(time.Duration(i%60) * time.Minute)
		_, err := e.meets.Create(ctx, e.binh, teamevents.Input{Title: fmt.Sprint(i), Private: true, Zone: "UTC", Start: start.Format(time.RFC3339), End: start.Add(time.Minute).Format(time.RFC3339)})
		e.check(err)
	}
	if got := e.get(e.binh, c.ID).Slots; got[0].Taken != Busy || got[1].Taken != "" || got[2].Taken != "" {
		t.Errorf("slots = %+v", got)
	}
}

func TestAnEventThatCannotBeReadIsNotKnown(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	broken, err := e.meets.Create(ctx, e.binh, teamevents.Input{Title: "Kín", Private: true, Zone: saigon, Start: "2026-12-30T08:00", End: "2026-12-31T20:00"})
	e.check(err)
	_, err = e.meets.Create(ctx, e.binh, teamevents.Input{Title: "Rõ", Private: true, Zone: saigon, Start: "2026-12-31T09:00", End: "2026-12-31T09:30"})
	e.check(err)
	_, err = e.d.Exec(`UPDATE team_events SET zone = 'Nơi/Không Có' WHERE id = ?`, broken.ID)
	e.check(err)
	if got := e.get(e.binh, c.ID).Slots; got[0].Taken != Unknown || got[1].Taken != Busy || got[2].Taken != "" {
		t.Errorf("slots = %+v", got)
	}
}

func TestLeavingTakesTheAnswersAwayForGood(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kín", e.an, e.binh, e.chi)
	in := question(e.binh.ID, e.chi.ID)
	in.Workspace = ws
	inWS, inTeam := e.ask(e.an, in), e.ask(e.an, question(e.binh.ID, e.chi.ID))
	for _, id := range []string{inWS.ID, inTeam.ID} {
		e.answer(e.binh, id, Yes, Yes, Yes)
	}
	var member int64
	e.check(e.d.QueryRow(`SELECT rowid FROM workspace_members WHERE workspace_id = ? AND user_id = ?`, ws, e.binh.ID).Scan(&member))
	if _, err := e.d.Exec(`DELETE FROM workspace_members WHERE rowid = ?`, member); err != nil {
		t.Fatal(err)
	}
	if got := e.get(e.an, inWS.ID); names(got) != "chi:,," || got.Slots[0].Yes != 0 || got.Answered != 0 || got.Total != 1 {
		t.Errorf("after leaving the workspace = %+v", got)
	}
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	if _, err := e.Get(ctx, e.binh, inWS.ID); err != pages.ErrNotFound {
		t.Errorf("back in the workspace = %v", err)
	}
	if n := strings.Count(e.told(e.binh), "hỏi bạn"); n != 1 {
		t.Errorf("notices left = %d, want the one of the team", n)
	}
	e.check(e.users.RemoveAllowed(ctx, e.binh.Email))
	if got := names(e.get(e.an, inTeam.ID)); got != "chi:,," {
		t.Errorf("after leaving the team = %q", got)
	}
	e.check(e.users.AddAllowed(ctx, e.binh.Email))
	if _, err := e.Get(ctx, e.binh, inTeam.ID); err != pages.ErrNotFound {
		t.Errorf("back in the team = %v", err)
	}
	if err := e.Answer(ctx, e.binh, inTeam.ID, answers(Yes, Yes, Yes)); err != pages.ErrNotFound {
		t.Errorf("answering after coming back = %v", err)
	}
	c, err := e.Decide(ctx, e.an, inTeam.ID, 1)
	e.check(err)
	ev, err := e.meets.Get(ctx, e.an, c.EventID, "")
	e.check(err)
	if len(ev.People) != 2 {
		t.Errorf("people of the event = %+v", ev.People)
	}
}

func TestAQuestionClosesForGoodWhenItsAuthorLeaves(t *testing.T) {
	direct := func(e *env, ws int64, add bool) {
		do := e.ps.RemoveWorkspaceMember
		if add {
			do = e.ps.AddWorkspaceMember
		}
		e.check(do(ctx, e.admin, ws, e.an.ID, 0))
	}
	group := func(e *env, ws int64) int64 {
		g, err := e.ps.CreateGroup(ctx, e.admin, "Nhóm")
		e.check(err)
		e.check(e.ps.AddGroupMember(ctx, e.admin, g.ID, e.an.ID))
		e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, 0, g.ID))
		direct(e, ws, false)
		return g.ID
	}
	for name, c := range map[string]struct {
		withAdmin bool
		leave     func(e *env, ws int64)
		back      func(e *env, ws int64)
	}{
		"team":          {leave: func(e *env, _ int64) { e.check(e.users.RemoveAllowed(ctx, e.an.Email)) }, back: func(e *env, _ int64) { e.check(e.users.AddAllowed(ctx, e.an.Email)) }},
		"workspace":     {leave: func(e *env, ws int64) { direct(e, ws, false) }, back: func(e *env, ws int64) { direct(e, ws, true) }},
		"group":         {leave: func(e *env, ws int64) { e.check(e.ps.RemoveGroupMember(ctx, e.admin, group(e, ws), e.an.ID)) }, back: func(e *env, ws int64) { direct(e, ws, true) }},
		"group deleted": {leave: func(e *env, ws int64) { e.check(e.ps.DeleteGroup(ctx, e.admin, group(e, ws))) }, back: func(e *env, ws int64) { direct(e, ws, true) }},
		"group out of the workspace": {leave: func(e *env, ws int64) { e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, 0, group(e, ws))) },
			back: func(e *env, ws int64) { direct(e, ws, true) }},
		"team, then the asked administrator leaves": {withAdmin: true, leave: func(e *env, ws int64) {
			e.check(e.users.RemoveAllowed(ctx, e.an.Email))
			e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.admin.ID, 0))
		}, back: func(e *env, ws int64) {
			e.check(e.users.AddAllowed(ctx, e.an.Email))
			e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.admin.ID, 0))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ws := e.workspace("Kín", e.an, e.binh, e.chi, e.admin)
			in := question(e.binh.ID, e.chi.ID)
			if in.Workspace = ws; c.withAdmin {
				in.People = append(in.People, e.admin.ID)
			}
			q, other := e.ask(e.an, in), e.ask(e.binh, Input{Title: "Khác", Zone: in.Zone, Minutes: in.Minutes, Starts: in.Starts, Workspace: ws, People: []int64{e.chi.ID}})
			g := group(e, ws)
			if got := e.get(e.an, q.ID); got.State != Open {
				t.Fatalf("still in through a group = %+v", got)
			}
			direct(e, ws, true)
			e.check(e.ps.DeleteGroup(ctx, e.admin, g))
			c.leave(e, ws)
			if got := e.get(e.binh, q.ID); got.State != Closed || got.Author != "an" {
				t.Errorf("after leaving = %+v", got)
			}
			if err := e.Answer(ctx, e.binh, q.ID, answers(Yes, Yes, Yes)); !errors.Is(err, pages.ErrInvalid) {
				t.Errorf("answering = %v", err)
			}
			if got := e.get(e.binh, other.ID); got.State != Open {
				t.Errorf("a question of someone else = %+v", got)
			}
			c.back(e, ws)
			if got := e.get(e.an, q.ID); got.State != Closed {
				t.Errorf("after coming back = %+v", got)
			}
			if _, err := e.Decide(ctx, e.an, q.ID, 1); err != pages.ErrForbidden {
				t.Errorf("deciding after coming back = %v", err)
			}
			e.check(e.Close(ctx, e.binh, other.ID))
			e.now = q.Closes.Add(-time.Hour)
			e.check(e.SendReminders(ctx))
			if got := e.told(e.chi); strings.Contains(got, "chưa cho biết") || !strings.Contains(got, "đã đóng") {
				t.Errorf("chi is told %q", got)
			}
		})
	}
}

func TestAReturningAuthorLeavesTheChoiceToTheAdministrator(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.admin.ID, e.binh.ID))
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	e.check(e.users.AddAllowed(ctx, e.an.Email))
	if got := e.get(e.an, c.ID); got.State != Open || got.CanDecide {
		t.Errorf("the author reads %+v", got)
	}
	if _, err := e.Decide(ctx, e.an, c.ID, 1); err != pages.ErrForbidden {
		t.Errorf("the author decides: %v", err)
	}
	if !e.get(e.admin, c.ID).CanDecide {
		t.Error("the administrator cannot decide")
	}
}

func TestAskingTwiceWithOneIDAsksOnce(t *testing.T) {
	e := newEnv(t)
	in := question(e.binh.ID)
	in.Once = "a"
	first := e.ask(e.an, in)
	e.now = first.Slots[0].Start.Add(time.Minute)
	if again := e.ask(e.an, in); again.ID != first.ID || e.pushed != 1 || strings.Count(e.told(e.binh), "hỏi bạn") != 1 {
		t.Errorf("again = %s, first %s, pushed %d", again.ID, first.ID, e.pushed)
	}
	e.now = first.Slots[0].Start.Add(-time.Minute)
	changed := in
	if changed.Title = "Khác"; e.ask(e.an, changed).ID == first.ID {
		t.Error("another question with the same id is taken for the first")
	}
	in.People = []int64{e.an.ID}
	if other := e.ask(e.binh, in); other.ID == first.ID {
		t.Error("the id of someone else gives their question")
	}
	in.People, in.Once = []int64{e.binh.ID}, ""
	if e.ask(e.an, in).ID == e.ask(e.an, in).ID {
		t.Error("two questions without an id are one")
	}
}

func TestNoticesOfAFinishedQuestionSayWhatHappened(t *testing.T) {
	e := newEnv(t)
	first := func(u auth.User) (string, string) {
		items, _, err := e.notes.Feed(ctx, e.ps, e.users, u.ID, 0, 50)
		e.check(err)
		n := items[len(items)-1]
		return notify.EventText("vi", n.Note, n.ActorName), notify.EventPath(n.Note)
	}
	waits := func(u auth.User) bool {
		list, err := e.notes.List(ctx, u.ID, 0, 50)
		e.check(err)
		open, err := e.notes.EventOpen(ctx, list[len(list)-1])
		e.check(err)
		return open
	}
	closed := e.ask(e.an, question(e.binh.ID))
	if !waits(e.binh) {
		t.Error("the push about an open question is dropped")
	}
	e.check(e.Close(ctx, e.an, closed.ID))
	if text, path := first(e.binh); text != "Câu hỏi giờ rảnh cho “Họp” đã đóng mà không chọn giờ" || path != closed.Path() {
		t.Errorf("closed: %q %s", text, path)
	}
	if waits(e.binh) {
		t.Error("a waiting push still asks about a closed question")
	}
	decided := e.ask(e.an, question(e.chi.ID))
	decided, err := e.Decide(ctx, e.an, decided.ID, 2)
	e.check(err)
	if text, path := first(e.chi); text != "Đã chọn giờ cho “Họp”: 09:00 31/12/2026 (Asia/Ho_Chi_Minh)" || path != "/calendar/events/"+decided.EventID {
		t.Errorf("decided: %q %s", text, path)
	}
	e.check(e.meets.Cancel(ctx, e.an, decided.EventID, "", "", nil))
	if _, path := first(e.chi); path != decided.Path() {
		t.Errorf("after cancelling the event it opens %s", path)
	}
	late := e.ask(e.an, question(e.outside.ID))
	e.now = late.Closes
	if text, _ := first(e.outside); !strings.Contains(text, "đã đóng") {
		t.Errorf("after the last slot began: %q", text)
	}
}

func TestADamagedQuestionLeavesTheOthers(t *testing.T) {
	e := newEnv(t)
	good, bad := e.ask(e.an, question(e.binh.ID)), e.ask(e.an, question(e.binh.ID))
	_, err := e.d.Exec(`UPDATE time_choices SET starts = 'x' WHERE id = ?`, bad.ID)
	e.check(err)
	if list, _, err := e.List(ctx, e.binh); err != nil || len(list) != 1 || list[0].ID != good.ID {
		t.Errorf("list = %+v %v", list, err)
	}
	if e.told(e.binh) == "" {
		t.Error("the notices are gone")
	}
}

func TestAnAskedAdministratorDecidesForAnAuthorWhoLeft(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.admin.ID, e.binh.ID))
	if !e.get(e.admin, c.ID).CanDecide {
		t.Error("an asked administrator cannot decide")
	}
	e.check(e.users.RemoveAllowed(ctx, e.an.Email))
	if _, err := e.Decide(ctx, e.an, c.ID, 1); err != pages.ErrNotFound {
		t.Errorf("the author who left decides: %v", err)
	}
	c, err := e.Decide(ctx, e.admin, c.ID, 1)
	e.check(err)
	ev, err := e.meets.Get(ctx, e.admin, c.EventID, "")
	if err != nil || len(ev.People) != 2 {
		t.Errorf("event = %+v %v", ev, err)
	}
}

func TestReminderOnceForThoseWithoutAnAnswer(t *testing.T) {
	for _, loc := range []*time.Location{time.UTC, ict} {
		e := newEnvAt(t, time.Date(2026, 12, 29, 0, 5, 0, 0, loc))
		c := e.ask(e.an, question(e.binh.ID, e.chi.ID))
		closed := e.ask(e.an, question(e.chi.ID))
		e.check(e.Close(ctx, e.an, closed.ID))
		done := e.ask(e.an, question(e.chi.ID))
		_, err := e.Decide(ctx, e.an, done.ID, 1)
		e.check(err)
		e.answer(e.binh, c.ID, Yes, No, No)
		count := func(u auth.User) int { return strings.Count(e.told(u), "Bạn chưa cho biết") }
		e.now = c.Closes.Add(-24*time.Hour - time.Second)
		e.check(e.SendReminders(ctx))
		if count(e.chi) != 0 {
			t.Error("reminded too early")
		}
		e.now = c.Closes.Add(-3 * time.Hour)
		pushed := e.pushed
		e.check(e.SendReminders(ctx))
		e.check(e.SendReminders(ctx))
		if count(e.chi) != 1 || count(e.binh) != 0 || count(e.an) != 0 || e.pushed != pushed+1 {
			t.Errorf("%s: reminders chi %d, binh %d, an %d, pushed %d", loc, count(e.chi), count(e.binh), count(e.an), e.pushed-pushed)
		}
	}
}

func TestNoReminderAfterClosingOrWhenAskedLate(t *testing.T) {
	e := newEnv(t)
	c := e.ask(e.an, question(e.binh.ID))
	e.now = c.Closes
	e.check(e.SendReminders(ctx))
	e.now = time.Date(2026, 12, 31, 23, 59, 0, 0, ict)
	late := e.ask(e.an, Input{Title: "Gấp", Zone: saigon, Minutes: 30, People: []int64{e.chi.ID}, Starts: []string{"2027-01-01T00:00", "2027-01-01T09:00"}})
	e.now = late.Closes.Add(-time.Minute)
	e.check(e.SendReminders(ctx))
	if strings.Contains(e.told(e.binh)+e.told(e.chi), "Bạn chưa cho biết") {
		t.Errorf("told %q %q", e.told(e.binh), e.told(e.chi))
	}
}

func TestQuestionsWithMistakesAreRefused(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("Kín", e.an, e.binh)
	other := e.workspace("Khác", e.binh)
	many := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("2026-12-31T%02d:%02d", 8+i/60, i%60))
		}
		return out
	}
	for name, change := range map[string]func(*Input){
		"no title":         func(in *Input) { in.Title = " " },
		"one slot":         func(in *Input) { in.Starts = in.Starts[:1] },
		"21 slots":         func(in *Input) { in.Starts = many(MaxSlots + 1) },
		"twice":            func(in *Input) { in.Starts = []string{"2026-12-31T09:00", "2026-12-31T02:00:00Z"} },
		"past":             func(in *Input) { in.Starts[0] = "2026-12-28T00:05" },
		"too far":          func(in *Input) { in.Starts[0] = "2028-02-01T09:00" },
		"no such time":     func(in *Input) { in.Zone, in.Starts[0] = "America/New_York", "2027-03-14T02:30" },
		"bad time":         func(in *Input) { in.Starts[0] = "mai" },
		"zone":             func(in *Input) { in.Zone = "posixrules" },
		"too short":        func(in *Input) { in.Minutes = 4 },
		"too long":         func(in *Input) { in.Minutes = MaxMinutes + 1 },
		"nobody":           func(in *Input) { in.People = []int64{e.an.ID} },
		"stranger":         func(in *Input) { in.People = []int64{999} },
		"not in the space": func(in *Input) { in.Workspace, in.People = ws, []int64{e.chi.ID} },
	} {
		in := question(e.binh.ID)
		change(&in)
		if _, err := e.Ask(ctx, e.an, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s = %v", name, err)
		}
	}
	in := question(e.binh.ID)
	in.Workspace = other
	if _, err := e.Ask(ctx, e.an, in); err != pages.ErrNotFound {
		t.Errorf("a workspace of others = %v", err)
	}
	if _, err := e.Ask(ctx, auth.User{ID: e.an.ID, External: true}, question(e.binh.ID)); err != pages.ErrNotFound {
		t.Errorf("a guest asks: %v", err)
	}
	in = question(e.binh.ID)
	in.Starts = many(MaxSlots)
	c := e.ask(e.an, in)
	for name, a := range map[string][]Answer{"a word": {{1, "x"}}, "a slot": append(answers(slices.Repeat([]string{Yes}, MaxSlots)...), Answer{21, Yes}), "zero": {{0, Yes}}, "missing": answers(Yes, No)} {
		if err := e.Answer(ctx, e.binh, c.ID, a); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("answer with %s wrong = %v", name, err)
		}
	}
	if _, err := e.Decide(ctx, e.an, c.ID, 21); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("no such slot = %v", err)
	}
}

func TestAnAuthorCannotFloodPeople(t *testing.T) {
	e := newEnv(t)
	var last Choice
	for range MaxSamePerson {
		last = e.ask(e.an, question(e.binh.ID, e.outside.ID))
	}
	if _, err := e.Ask(ctx, e.an, question(e.chi.ID, e.binh.ID)); !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "binh") {
		t.Errorf("one more = %v", err)
	}
	e.ask(e.an, question(e.chi.ID))
	e.ask(e.chi, question(e.binh.ID))
	e.check(e.Close(ctx, e.an, last.ID))
	e.ask(e.an, question(e.binh.ID))
}

func TestAnAuthorAsksAFewTimesADay(t *testing.T) {
	e := newEnv(t)
	short := func(who auth.User) Input {
		at := func(m int) string { return e.now.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
		return Input{Title: "Gấp", Zone: saigon, Minutes: MinMinutes, People: []int64{who.ID}, Starts: []string{at(1), at(2)}}
	}
	start := e.now
	for i, who := range []auth.User{e.binh, e.chi, e.outside, e.admin} {
		for range MaxSamePerson {
			e.ask(e.an, short(who))
			e.now = e.now.Add(10 * time.Minute)
		}
		if _, err := e.Ask(ctx, e.an, short(who)); i == 0 && (!errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "binh")) {
			t.Errorf("one more to binh, all slots over = %v", err)
		}
	}
	if _, err := e.Ask(ctx, e.an, short(e.user("moi@example.com"))); !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "20") {
		t.Errorf("one more within the day, all slots over = %v", err)
	}
	e.ask(e.chi, short(e.binh))
	e.now = start.Add(26 * time.Hour)
	e.ask(e.an, short(e.binh))
}

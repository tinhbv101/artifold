package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

type readEnv struct {
	*env
	t                          *testing.T
	ctx                        context.Context
	admin, owner, an, binh, ed auth.User
	page                       Page
	sent                       []string
	down                       error
}

func newReadEnv(t *testing.T) *readEnv {
	t.Helper()
	e := &readEnv{env: newEnv(t), t: t, ctx: context.Background()}
	e.admin, e.owner = e.user(t, "admin@example.com"), e.user(t, "owner@example.com")
	e.an, e.binh, e.ed = e.user(t, "an@example.com"), e.user(t, "binh@example.com"), e.user(t, "ed@example.com")
	e.page = e.create(t, e.owner, "Nội quy")
	for u, r := range map[string]Role{e.an.Email: RoleView, e.binh.Email: RoleView, e.ed.Email: RoleEdit} {
		must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, u, r))
	}
	e.svc.OnRead(func(ev ReadEvent) error {
		if e.down != nil {
			return e.down
		}
		slices.Sort(ev.Users)
		e.sent = append(e.sent, fmt.Sprintf("%v by %d to %v", ev.Reminder, ev.ActorID, ev.Users))
		return nil
	})
	return e
}

func (e *readEnv) ask(q ReadAsk) ReadRound {
	e.t.Helper()
	r, err := e.svc.AskRead(e.ctx, e.owner, e.page.ID, q)
	must(e.t, err)
	return r
}

func (e *readEnv) mine(u auth.User) *ReadRound {
	e.t.Helper()
	st, err := e.svc.ReadState(e.ctx, u, e.page.ID)
	must(e.t, err)
	return st.Mine
}

func (e *readEnv) round(u auth.User, n int) ReadReport {
	e.t.Helper()
	r, err := e.svc.ReadRound(e.ctx, u, e.page.ID, n)
	must(e.t, err)
	return r
}

func people(r ReadReport) string {
	var out []string
	for _, p := range r.People {
		name, _, _ := strings.Cut(p.Email, "@")
		out = append(out, name+":"+p.State())
	}
	return strings.Join(out, " ")
}

func (e *readEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.svc.db.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

var everyone = ReadAsk{Everyone: true}

func TestAskReadFixesTheListToMembersWhoCanOpenThePage(t *testing.T) {
	e := newReadEnv(t)
	e.clock.t = time.Now()
	must(t, e.svc.InviteGuest(e.ctx, e.owner, e.page.ID, "guest@out.test", "view", time.Now().Add(time.Hour)))
	e.user(t, "guest@out.test")
	e.exec(`DELETE FROM allowed_emails WHERE email = 'guest@out.test'`)
	r := e.ask(everyone)
	if r.Number != 1 || r.Total != 3 || r.LeftOut != 1 {
		t.Fatalf("round = %+v", r)
	}
	if got := people(e.round(e.owner, 0)); got != "an:waiting binh:waiting ed:waiting" {
		t.Errorf("people = %s", got)
	}
	if want := fmt.Sprintf("false by %d to %v", e.owner.ID, []int64{e.an.ID, e.binh.ID, e.ed.ID}); len(e.sent) != 1 || e.sent[0] != want {
		t.Errorf("sent = %v, want %s once", e.sent, want)
	}
	late := e.user(t, "late@example.com")
	must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, late.Email, RoleView))
	if e.mine(late) != nil || e.round(e.owner, 0).Total != 3 {
		t.Error("someone who came later joined the fixed list")
	}
}

func TestNewRoundsAreLimitedPerDay(t *testing.T) {
	e := newReadEnv(t)
	e.at(0, 9)
	refused := func(what string) {
		t.Helper()
		before := len(e.sent)
		if _, err := e.svc.AskRead(e.ctx, e.ed, e.page.ID, ReadAsk{Everyone: true, Due: e.day(1)}); !errors.Is(err, ErrInvalid) || len(e.sent) != before {
			t.Errorf("%s: %v, %d notices", what, err, len(e.sent)-before)
		}
	}
	change := func(version int) {
		t.Helper()
		e.clock.add(time.Minute)
		_, err := e.svc.NewVersion(e.ctx, e.owner, e.page.ID, version, site("mới"), nil)
		must(t, err)
	}
	e.ask(everyone)
	refused("the page did not change")
	change(1)
	e.ask(everyone)
	refused("no change since the second round")
	change(2)
	e.ask(everyone)
	change(3)
	refused("a fourth round")
	e.at(1, 0)
	if r := e.ask(everyone); r.Number != 4 {
		t.Errorf("the next day = %+v", r)
	}
	refused("unchanged on the next day")
	e.at(1, 0)
	e.ask(everyone)
}

func TestEveryOldRoundStaysReadable(t *testing.T) {
	e := newReadEnv(t)
	for range maxReadRounds + 10 {
		e.ask(everyone)
		e.clock.add(24 * time.Hour)
	}
	r := e.round(e.owner, 0)
	if r.Number != 60 || len(r.Rounds) != maxReadRounds || r.Older != 10 || r.Newer {
		t.Errorf("newest = %d, %d rounds, older %d, newer %v", r.Number, len(r.Rounds), r.Older, r.Newer)
	}
	r = e.round(e.owner, 10)
	if r.Number != 10 || len(r.Rounds) != 10 || r.Older != 0 || !r.Newer || len(r.People) != 3 {
		t.Errorf("round 10 = %d, %d rounds, older %d, newer %v", r.Number, len(r.Rounds), r.Older, r.Newer)
	}
	for _, n := range []int{61, -1} {
		if _, err := e.svc.ReadRound(e.ctx, e.owner, e.page.ID, n); !errors.Is(err, ErrNotFound) {
			t.Errorf("round %d = %v", n, err)
		}
	}
}

func TestEveryoneLeavesOutGuestsButNotFormerMembers(t *testing.T) {
	e := newReadEnv(t)
	must(t, e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleView))
	must(t, e.users.RemoveAllowed(e.ctx, e.an.Email))
	must(t, e.users.RemoveAllowed(e.ctx, e.binh.Email))
	if r := e.ask(everyone); r.Total != 2 || r.LeftOut != 0 {
		t.Errorf("total %d, left out %d", r.Total, r.LeftOut)
	}
}

func TestAskReadPeopleAndGroups(t *testing.T) {
	e := newReadEnv(t)
	out := e.user(t, "out@example.com")
	g, err := e.svc.CreateGroup(e.ctx, e.admin, "Kho")
	must(t, err)
	for _, u := range []auth.User{e.binh, out, e.owner} {
		must(t, e.svc.AddGroupMember(e.ctx, e.admin, g.ID, u.ID))
	}
	r := e.ask(ReadAsk{Emails: []string{" AN@example.com ", e.binh.Email, "nobody@example.com"}, Groups: []int64{g.ID}})
	if got := people(e.round(e.owner, 0)); got != "an:waiting binh:waiting" || r.LeftOut != 2 {
		t.Errorf("people = %s, left out %d", got, r.LeftOut)
	}
}

func TestAskReadRefusals(t *testing.T) {
	e := newReadEnv(t)
	guest := e.ed
	guest.External = true
	trashed := e.create(t, e.owner, "Bỏ")
	must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
	for name, c := range map[string]struct {
		u    auth.User
		page string
		q    ReadAsk
		want error
	}{
		"viewer":        {e.an, e.page.ID, everyone, ErrForbidden},
		"stranger":      {e.user(t, "x@example.com"), e.page.ID, everyone, ErrNotFound},
		"guest":         {guest, e.page.ID, everyone, ErrNotFound},
		"trashed":       {e.owner, trashed.ID, everyone, ErrNotFound},
		"nobody picked": {e.owner, e.page.ID, ReadAsk{}, ErrInvalid},
		"only myself":   {e.owner, e.page.ID, ReadAsk{Emails: []string{e.owner.Email}}, ErrInvalid},
		"no access":     {e.owner, e.page.ID, ReadAsk{Emails: []string{"x@example.com"}}, ErrInvalid},
		"bad day":       {e.owner, e.page.ID, ReadAsk{Everyone: true, Due: "31/12/2026"}, ErrInvalid},
		"past day":      {e.owner, e.page.ID, ReadAsk{Everyone: true, Due: e.day(-1)}, ErrInvalid},
	} {
		if _, err := e.svc.AskRead(e.ctx, c.u, c.page, c.q); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if len(e.sent) != 0 || e.mine(e.an) != nil {
		t.Errorf("a refused request left something: %v", e.sent)
	}
	if _, err := e.svc.AskRead(e.ctx, e.ed, e.page.ID, ReadAsk{Everyone: true, Due: e.day(0)}); err != nil {
		t.Errorf("an editor asks for today: %v", err)
	}
}

func (e *readEnv) day(n int) string {
	return e.clock.now().Local().AddDate(0, 0, n).Format(time.DateOnly)
}

func TestConfirmReadIsIdempotentAndBelongsToTheShownRound(t *testing.T) {
	e := newReadEnv(t)
	e.ask(everyone)
	must(t, e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1))
	first := e.mine(e.an).ConfirmedAt
	e.clock.add(time.Hour)
	must(t, e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1))
	if got := e.mine(e.an).ConfirmedAt; first.IsZero() || !got.Equal(first) {
		t.Errorf("confirmed at %v, then %v", first, got)
	}
	e.clock.add(24 * time.Hour)
	e.ask(ReadAsk{Emails: []string{e.an.Email}})
	for name, u := range map[string]auth.User{"confirmed before": e.an, "not yet": e.binh} {
		if err := e.svc.ConfirmRead(e.ctx, u, e.page.ID, 1); !errors.Is(err, ErrReadReplaced) {
			t.Errorf("%s: an old round gives %v", name, err)
		}
	}
	if m := e.mine(e.an); m == nil || m.Number != 2 || !m.ConfirmedAt.IsZero() {
		t.Errorf("the new round = %+v", m)
	}
	if e.mine(e.binh) != nil {
		t.Error("Bình sees a bar for a round without Bình")
	}
	for name, err := range map[string]error{
		"not on the list": e.svc.ConfirmRead(e.ctx, e.binh, e.page.ID, 2),
		"the asker":       e.svc.ConfirmRead(e.ctx, e.owner, e.page.ID, 2),
		"no such round":   e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 9),
		"no access":       e.svc.ConfirmRead(e.ctx, e.user(t, "x@example.com"), e.page.ID, 2),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := people(e.round(e.owner, 1)); got != "binh:waiting ed:waiting an:read" {
		t.Errorf("round 1 is no longer readable: %s", got)
	}
}

func TestReadNamesAreForTheAskerAndEditors(t *testing.T) {
	e := newReadEnv(t)
	if _, err := e.svc.AskRead(e.ctx, e.ed, e.page.ID, everyone); err != nil {
		t.Fatal(err)
	}
	e.clock.add(24 * time.Hour)
	e.ask(everyone)
	if _, err := e.svc.ReadRound(e.ctx, e.an, e.page.ID, 0); !errors.Is(err, ErrForbidden) {
		t.Errorf("a reader reads names: %v", err)
	}
	if st, err := e.svc.ReadState(e.ctx, e.an, e.page.ID); err != nil || st.CanAsk || st.CanSee || st.Mine.Total != 0 {
		t.Errorf("a reader's state = %+v %v", st, err)
	}
	must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.ed.Email, RoleView))
	st, err := e.svc.ReadState(e.ctx, e.ed, e.page.ID)
	if err != nil || st.CanAsk || !st.CanSee {
		t.Errorf("a former editor who asked = %+v %v", st, err)
	}
	if r := e.round(e.ed, 0); r.Number != 1 || len(r.Rounds) != 1 {
		t.Errorf("a former editor sees round %d of %d, want only their own", r.Number, len(r.Rounds))
	}
	if _, err := e.svc.ReadRound(e.ctx, e.ed, e.page.ID, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a former editor opens another's round: %v", err)
	}
	if got := e.round(e.owner, 0); got.Number != 2 || len(got.Rounds) != 2 {
		t.Errorf("the owner sees %+v", got)
	}
}

func TestReadersWithoutAccessLeaveTheCounts(t *testing.T) {
	e := newReadEnv(t)
	e.ask(everyone)
	must(t, e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1))
	must(t, e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.an.Email))
	must(t, e.users.RemoveAllowed(e.ctx, e.binh.Email))
	r := e.round(e.owner, 0)
	if r.Done != 0 || r.Total != 1 || r.Lost != 2 || people(r) != "ed:waiting binh:lost an:lost" {
		t.Errorf("round = %+v, %s", r.ReadRound, people(r))
	}
	for _, u := range []auth.User{e.an, e.binh} {
		if l, err := e.svc.ToRead(e.ctx, u); err != nil || len(l) != 0 {
			t.Errorf("%s still has %v to read, %v", u.Email, l, err)
		}
	}
	must(t, e.users.AddAllowed(e.ctx, e.binh.Email))
	if r := e.round(e.owner, 0); r.Total != 2 || r.Lost != 1 {
		t.Errorf("after coming back = %+v", r.ReadRound)
	}
}

func TestReadRoundSaysWhenThePageChanged(t *testing.T) {
	e := newReadEnv(t)
	e.ask(everyone)
	if m := e.mine(e.an); !m.ChangedAt.IsZero() {
		t.Fatalf("changed at once: %v", m.ChangedAt)
	}
	must(t, e.svc.Rename(e.ctx, e.owner, e.page.ID, "Nội quy mới"))
	if _, err := e.svc.AddComment(e.ctx, e.an, e.page.ID, "xem rồi"); err != nil {
		t.Fatal(err)
	}
	if m := e.mine(e.an); !m.ChangedAt.IsZero() {
		t.Error("a rename or a comment counts as a change")
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.NewVersion(e.ctx, e.owner, e.page.ID, 1, site("mới"), nil); err != nil {
		t.Fatal(err)
	}
	if m := e.mine(e.an); !m.ChangedAt.Equal(e.clock.now().Truncate(time.Second)) {
		t.Errorf("changed at %v", m.ChangedAt)
	}
	e.ask(everyone)
	if m := e.mine(e.an); !m.ChangedAt.IsZero() || e.round(e.owner, 1).ChangedAt.IsZero() {
		t.Error("the new round starts changed, or the old one forgot")
	}
}

func TestLiveReadRoundCountsOnlyContentThatPeopleChanged(t *testing.T) {
	e := newReadEnv(t)
	e.exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, e.page.ID)
	record := func(coll, id string, seq, by, at int64) {
		e.t.Helper()
		e.exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?1, ?2, 1, 1, 'doc') ON CONFLICT(page_id) DO UPDATE SET seq = ?2`, e.page.ID, seq)
		e.exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, ?, ?, '{}', ?, ?, ?)
			ON CONFLICT(page_id, coll, id) DO UPDATE SET seq = excluded.seq, updated_by = excluded.updated_by, updated_at = excluded.updated_at`, e.page.ID, coll, id, seq, by, at)
	}
	e.ask(everyone)
	changed := func(what string, want int64) {
		t.Helper()
		m := e.mine(e.an)
		if got := m.ChangedAt; want == 0 && !got.IsZero() || want != 0 && got.Unix() != want {
			t.Errorf("%s: changed at %v, want %d", what, got, want)
		}
	}
	record("blocks", "b1", 1, e.owner.ID, 100)
	changed("the first opening writes the seed", 0)
	record("comments", "c1", 2, e.an.ID, 200)
	changed("a comment", 0)
	record("blocks", "b1", 3, 0, 300)
	changed("the server tidies up", 0)
	record("blocks", "b1", 4, e.owner.ID, 400)
	changed("an edit", 400)
	record("blocks", "b1", 5, e.ed.ID, 500)
	changed("a second edit of the same block", 500)
	must(t, e.svc.SweepReads(e.ctx))
	e.exec(`DELETE FROM live_records WHERE id = 'b1'`)
	changed("the record is gone after the sweep", 500)
	e.ask(everyone)
	changed("a new round", 0)
	record("votes", "v1", 6, e.an.ID, 600)
	changed("a vote", 0)
	record("blocks", "b2", 7, e.an.ID, 700)
	changed("a new block", 700)
}

func TestRemindReadOnceADayAndOnlyThoseWhoWait(t *testing.T) {
	e := newReadEnv(t)
	e.ask(everyone)
	e.sent = nil
	if err := e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("a reminder on the day of the request: %v", err)
	}
	e.clock.add(24 * time.Hour)
	if e.round(e.owner, 0).RemindedToday {
		t.Error("a new day still counts as reminded")
	}
	must(t, e.svc.ConfirmRead(e.ctx, e.ed, e.page.ID, 1))
	must(t, e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.binh.Email))
	must(t, e.svc.RemindRead(e.ctx, e.ed, e.page.ID, 1))
	if want := fmt.Sprintf("true by %d to [%d]", e.ed.ID, e.an.ID); len(e.sent) != 1 || e.sent[0] != want {
		t.Errorf("sent = %v, want %s", e.sent, want)
	}
	if err := e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1); !errors.Is(err, ErrInvalid) || len(e.sent) != 1 {
		t.Errorf("a second reminder that day: %v %v", err, e.sent)
	}
	if err := e.svc.RemindRead(e.ctx, e.an, e.page.ID, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("a reader reminds: %v", err)
	}
	e.clock.add(24 * time.Hour)
	must(t, e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1))
	if err := e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1); !errors.Is(err, ErrInvalid) || len(e.sent) != 1 {
		t.Errorf("nobody waits: %v %v", err, e.sent)
	}
	e.ask(everyone)
	e.clock.add(24 * time.Hour)
	if err := e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1); !errors.Is(err, ErrReadReplaced) {
		t.Errorf("a replaced round: %v", err)
	}
}

func (e *readEnv) at(day, hour int) {
	n := e.clock.now().Local().AddDate(0, 0, day)
	e.clock.t = time.Date(n.Year(), n.Month(), n.Day(), hour, 0, 0, 0, time.Local)
}

func TestSweepReadsRemindsOnceOnTheDueDay(t *testing.T) {
	e := newReadEnv(t)
	e.at(0, 10)
	e.ask(ReadAsk{Everyone: true, Due: e.day(2)})
	other := e.create(t, e.owner, "Khác")
	must(t, e.svc.SetShare(e.ctx, e.owner, other.ID, e.an.Email, RoleView))
	if _, err := e.svc.AskRead(e.ctx, e.owner, other.ID, everyone); err != nil {
		t.Fatal(err)
	}
	must(t, e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1))
	e.sent = nil
	sweep := func(what string, want ...string) {
		t.Helper()
		e.sent = nil
		must(t, e.svc.SweepReads(e.ctx))
		must(t, e.svc.SweepReads(e.ctx))
		if !slices.Equal(e.sent, want) {
			t.Errorf("%s: sent %v, want %v", what, e.sent, want)
		}
	}
	due := fmt.Sprintf("true by 0 to [%d %d]", e.binh.ID, e.ed.ID)
	sweep("the first day")
	e.at(1, 10)
	sweep("the day before")
	e.at(1, 7)
	sweep("before the morning")
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	e.at(0, 9)
	sweep("in the trash")
	must(t, e.svc.Restore(e.ctx, e.owner, e.page.ID, ""))
	sweep("restored the same day", due)
	e.at(1, 9)
	sweep("the day after")
	e.ask(ReadAsk{Everyone: true, Due: e.day(0)})
	sweep("asked on the due day")
}

func TestToReadListsWhatWaitsForMe(t *testing.T) {
	e := newReadEnv(t)
	e.ask(ReadAsk{Everyone: true, Due: e.day(1)})
	second := e.create(t, e.owner, "Hai")
	must(t, e.svc.SetShare(e.ctx, e.owner, second.ID, e.an.Email, RoleView))
	if _, err := e.svc.AskRead(e.ctx, e.owner, second.ID, everyone); err != nil {
		t.Fatal(err)
	}
	titles := func() string {
		t.Helper()
		l, err := e.svc.ToRead(e.ctx, e.an)
		must(t, err)
		var out []string
		for _, r := range l {
			out = append(out, r.PageTitle+"/"+r.Asker)
		}
		return strings.Join(out, " ")
	}
	name := e.owner.Name
	if got, want := titles(), "Nội quy/"+name+" Hai/"+name; got != want {
		t.Errorf("to read = %q, want %q", got, want)
	}
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	must(t, e.svc.ConfirmRead(e.ctx, e.an, second.ID, 1))
	if got := titles(); got != "" {
		t.Errorf("to read = %q after one is trashed and one confirmed", got)
	}
	if err := e.svc.ConfirmRead(e.ctx, e.an, e.page.ID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("confirm in the trash: %v", err)
	}
	guest := e.an
	guest.External = true
	if l, err := e.svc.ToRead(e.ctx, guest); err != nil || l != nil {
		t.Errorf("a guest's list = %v %v", l, err)
	}
}

func TestAFailedNoticeLeavesTheDayFreeForAnotherTry(t *testing.T) {
	e := newReadEnv(t)
	e.down = errors.New("down")
	if r := e.ask(ReadAsk{Everyone: true, Due: e.day(1)}); r.RemindedToday {
		t.Error("nobody was told, yet today counts as told")
	}
	if err := e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1); !errors.Is(err, e.down) {
		t.Errorf("remind = %v", err)
	}
	e.down = nil
	must(t, e.svc.RemindRead(e.ctx, e.owner, e.page.ID, 1))
	e.at(1, 9)
	e.sent, e.down = nil, errors.New("down")
	if err := e.svc.SweepReads(e.ctx); !errors.Is(err, e.down) {
		t.Errorf("sweep = %v", err)
	}
	e.down = nil
	must(t, e.svc.SweepReads(e.ctx))
	if len(e.sent) != 1 {
		t.Errorf("sent = %v", e.sent)
	}
}

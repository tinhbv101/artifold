package paths

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e *env) later(d time.Duration) { e.now = e.now.Add(d) }

func (e *env) passes(u auth.User, page string) {
	e.t.Helper()
	e.result(u, page, form.ResultPassed)
	e.exec(`UPDATE form_quiz_results SET created_at = ? WHERE created_at = 1`, e.now.Unix())
}

func (e *env) confirms(u auth.User, page string) {
	e.t.Helper()
	_, err := e.ps.AskRead(ctx, e.an, page, pages.ReadAsk{Emails: []string{u.Email}})
	e.check(err)
	e.check(e.ps.ConfirmRead(ctx, u, page, 1))
}

func (e *env) sees(viewer auth.User, path string, of auth.User) string {
	e.t.Helper()
	for _, x := range e.get(viewer, path).People {
		if x.ID == of.ID {
			return fmt.Sprint(x.Done, "/", x.Total, " ", x.Left)
		}
	}
	return "nobody"
}

func (e *env) hidden(u auth.User, path string) (ids []string) {
	e.t.Helper()
	for _, x := range e.get(u, path).Hidden {
		ids = append(ids, x.ID)
	}
	return ids
}

func TestOthersSeeOnlyWhatHappenedSinceTheAssignment(t *testing.T) {
	e := newEnv(t)
	quiz, read, tick, next := e.quiz(e.an, "Bài", e.binh), e.page(e.an, "Đọc", e.binh), e.page(e.an, "Tự bấm", e.binh), e.quiz(e.an, "Thêm", e.binh)
	e.passes(e.binh, quiz)
	e.passes(e.binh, next)
	e.confirms(e.binh, read)
	e.later(time.Minute)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: quiz, Quiz: yes(true)}, {PageID: read}, {PageID: tick}}})
	e.check(err)
	e.assign(e.an, p.ID, "2026-12-30", e.binh)
	e.want(line(e.get(e.binh, p.ID)), "Bài+ Đọc+ Tự bấm 2/3 locked 0")
	e.want(e.sees(e.an, p.ID, e.binh), "0/3 [Bài Đọc Tự bấm]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID)), len(e.hidden(e.an, p.ID))), "2 0")
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[2].ID, true)
	e.check(err)
	e.want(e.sees(e.an, p.ID, e.binh), "1/3 [Bài Đọc]")

	e.refused(e.ShowEarlier(ctx, e.an, p.ID, 1, nil), pages.ErrForbidden)
	e.refused(e.ShowEarlier(ctx, e.binh, "NOPE", 1, nil), pages.ErrNotFound)
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, e.get(e.binh, p.ID).Version, e.hidden(e.binh, p.ID)))
	e.want(e.sees(e.an, p.ID, e.binh), "3/3 []")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "0")

	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: append(keep(p), StepInput{PageID: next, Quiz: yes(true)})})
	e.check(err)
	e.want(e.sees(e.an, p.ID, e.binh), "3/4 [Thêm]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "1")
	e.later(time.Minute)
	e.passes(e.binh, next)
	e.want(e.sees(e.an, p.ID, e.binh), "4/4 []")

	e.check(e.Remove(ctx, e.an, p.ID, e.binh.ID))
	e.later(time.Minute)
	e.assign(e.an, p.ID, "", e.binh)
	e.want(e.sees(e.an, p.ID, e.binh), "0/4 [Bài Đọc Tự bấm Thêm]")
	e.want(line(e.get(e.binh, p.ID)), "Bài+ Đọc+ Tự bấm Thêm+ 3/4 locked 0")
	e.assign(e.an, p.ID, "2026-12-31", e.binh)
	e.passes(e.binh, quiz)
	e.want(e.sees(e.an, p.ID, e.binh), "1/4 [Đọc Tự bấm Thêm]")
}

func TestSomeoneAnAdministratorNamedSeesNothingFromBefore(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh, e.chi, e.admin)
	a, b, c := e.page(e.an, "A", e.binh), e.page(e.an, "B", e.binh), e.page(e.an, "C", e.binh)
	p := e.path(e.an, ws, a, b, c)
	e.assign(e.an, p.ID, "", e.binh)
	e.check(e.SetLeads(ctx, e.an, p.ID, []int64{e.chi.ID}))
	tick := func(i int) {
		t.Helper()
		_, err := e.Tick(ctx, e.binh, p.ID, p.Steps[i].ID, true)
		e.check(err)
	}
	tick(0)
	for _, id := range []string{a, b, c} {
		e.check(e.ps.SetShare(ctx, e.an, id, e.admin.Email, pages.RoleView))
		e.check(e.ps.SetShare(ctx, e.an, id, e.chi.Email, pages.RoleView))
	}
	e.later(time.Minute)
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	e.check(e.SetLeads(ctx, e.admin, p.ID, []int64{e.admin.ID, e.chi.ID}))
	e.want(e.sees(e.admin, p.ID, e.binh), "0/3 [A B C]")
	e.want(e.sees(e.chi, p.ID, e.binh), "1/3 [B C]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "1")
	e.later(time.Minute)
	tick(1)
	e.want(e.sees(e.admin, p.ID, e.binh), "1/3 [A C]")
	e.later(time.Minute)
	e.check(e.SetLeads(ctx, e.admin, p.ID, []int64{e.admin.ID, e.chi.ID}))
	e.want(e.sees(e.admin, p.ID, e.binh), "1/3 [A C]")
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, e.get(e.binh, p.ID).Version, e.hidden(e.binh, p.ID)))
	e.want(e.sees(e.admin, p.ID, e.binh), "2/3 [C]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "0")
	e.later(time.Minute)
	e.check(e.SetLeads(ctx, e.admin, p.ID, nil))
	e.check(e.SetLeads(ctx, e.admin, p.ID, []int64{e.chi.ID}))
	e.want(e.sees(e.chi, p.ID, e.binh), "0/3 [A B C]")
}

func TestSomeoneTakenOffKeepsALineAboutIt(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	a := e.page(e.an, "A", e.binh)
	off, gone, left := e.path(e.an, 0, a), e.path(e.an, 0, a), e.path(e.an, ws, a)
	for _, p := range []Path{off, gone, left} {
		e.assign(e.an, p.ID, "2027-01-05", e.binh)
	}
	unread := func() int {
		t.Helper()
		_, seen, err := e.notes.Feed(ctx, e.ps, e.users, e.binh.ID, 0, 50)
		e.check(err)
		stored, err := e.notes.Unread(ctx, e.binh.ID)
		e.check(err)
		if seen != stored {
			t.Errorf("%d unread in the list, %d on the bell", seen, stored)
		}
		return seen
	}
	e.want(fmt.Sprint(unread()), "3")
	const past = "an đã giao cho bạn lộ trình đọc “Người mới”, nay bạn không còn trong lộ trình đó"
	waiting, err := notify.EventNotes(notify.PathRef(off.ID, 0, off.Title, "2027-01-05"), e.an.ID, []int64{e.binh.ID})
	e.check(err)
	pushes := func(want bool) {
		t.Helper()
		if got, err := e.notes.EventOpen(ctx, waiting[0]); err != nil || got != want {
			t.Errorf("a waiting push goes out: %v %v", got, err)
		}
	}
	pushes(true)
	e.assign(e.an, off.ID, "2027-01-06", e.binh)
	pushes(true)
	e.check(e.Remove(ctx, e.an, off.ID, e.binh.ID))
	pushes(false)
	e.check(e.Delete(ctx, e.an, gone.ID))
	if got := e.told(e.binh); !strings.HasPrefix(got, past+"\n"+past+"\nan giao") {
		t.Errorf("told %s", got)
	}
	e.want(fmt.Sprint(unread()), "1")
	items, _, err := e.notes.Feed(ctx, e.ps, e.users, e.binh.ID, 0, 50)
	e.check(err)
	for _, it := range items[min(1, len(items)):] {
		if notify.EventPath(it.Note) != "" {
			t.Errorf("a past path links to %q", notify.EventPath(it.Note))
		}
	}
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	e.want(e.told(e.binh), past+"\n"+past)
	e.want(fmt.Sprint(unread()), "0")

	e.assign(e.an, off.ID, "2027-01-05", e.binh)
	e.want(fmt.Sprint(unread()), "1")
	e.check(e.Remove(ctx, e.an, off.ID, e.binh.ID))
	e.want(fmt.Sprint(unread()), "0")
	e.assign(e.an, off.ID, "2027-01-09", e.binh)
	if got := e.told(e.binh); !strings.Contains(got, "nên xong trước hết ngày 09/01/2027") || strings.Contains(got, "05/01/2027") {
		t.Errorf("back on the path with another day: %s", got)
	}
}

func TestAConfirmationOfALivePageEndsWithItsNextChange(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	p := e.path(e.an, 0, a)
	e.assign(e.an, p.ID, "", e.binh)
	e.exec(`INSERT INTO live_stores(page_id, seq, bytes, records) VALUES (?, 1, 1, 1)`, a)
	e.exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'blocks', 'x', '{}', 1, ?, ?)`, a, e.an.ID, e.now.Unix())
	e.confirms(e.binh, a)
	e.want(line(e.get(e.binh, p.ID)), "A+ 1/1 locked 0")
	e.exec(`UPDATE live_records SET seq = 2, updated_at = ?`, e.now.Unix()+5)
	e.exec(`UPDATE live_stores SET seq = 2`)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
	_, err := e.ps.AskRead(ctx, e.an, a, pages.ReadAsk{Emails: []string{e.binh.Email}})
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
	e.want(e.sees(e.an, p.ID, e.binh), "0/1 [A]")
	e.check(e.ps.ConfirmRead(ctx, e.binh, a, 2))
	e.want(line(e.get(e.binh, p.ID)), "A+ 1/1 locked 0")
}

func TestOneReminderAPersonADayForAllPaths(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	var all []Path
	for i := range 3 {
		p, err := e.Create(ctx, e.an, Input{Title: fmt.Sprint("P", i), Steps: []StepInput{{PageID: a}}})
		e.check(err)
		e.assign(e.an, p.ID, "2026-12-30", e.binh)
		all = append(all, p)
	}
	e.now = time.Date(2026, 12, 29, 8, 0, 0, 0, ict)
	for day := range 3 {
		before := e.pushed
		e.check(e.SendReminders(ctx))
		e.later(time.Hour)
		for _, p := range all {
			e.assign(e.an, p.ID, e.now.AddDate(0, 0, 2).Format(time.DateOnly), e.binh)
		}
		e.check(e.SendReminders(ctx))
		if e.pushed != before+1 {
			t.Errorf("day %d: %d reminders", day, e.pushed-before)
		}
		e.now = e.now.AddDate(0, 0, 1)
	}
	got := e.told(e.binh)
	if strings.Count(got, "Lộ trình đọc “P0” và 2 lộ trình khác của bạn còn bước chưa xong") != 3 {
		t.Errorf("told %s", got)
	}
}

func TestADeletedGroupLeavesItsPeopleOnThePath(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	g := e.group("G", e.binh, e.chi)
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, 0, g))
	p := e.path(e.an, ws, e.page(e.an, "A", e.binh, e.chi))
	_, err := e.Assign(ctx, e.an, p.ID, AssignInput{Groups: []int64{g}})
	e.check(err)
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.check(e.ps.DeleteGroup(ctx, e.admin, g))
	e.want(e.sees(e.an, p.ID, e.binh), "1/1 []")
	e.want(e.sees(e.an, p.ID, e.chi), "nobody")
}

func TestManyFinishedPathsDoNotHideAnOpenOne(t *testing.T) {
	e := newEnv(t)
	a, b := e.page(e.an, "A", e.binh), e.page(e.an, "B", e.binh)
	fill := func(from int, page, due string) {
		e.exec(`WITH RECURSIVE n(i) AS (SELECT ?1 UNION ALL SELECT i + 1 FROM n WHERE i < ?1 + ?2 - 1) INSERT INTO paths(id, title, author_id, created_at) SELECT 'p' || i, 'x', ?3, 1 FROM n`, from, MaxListed, e.chi.ID)
		e.exec(`INSERT INTO path_steps(id, path_id, pos, page_id) SELECT 's' || id, id, 0, ? FROM paths WHERE id NOT IN (SELECT path_id FROM path_steps)`, page)
		e.exec(`INSERT INTO path_people(path_id, user_id, due) SELECT id, ?, ? FROM paths WHERE id NOT IN (SELECT path_id FROM path_people)`, e.binh.ID, due)
	}
	fill(1000, a, "2026-12-28")
	_, err := e.Tick(ctx, e.binh, "p1000", "sp1000", true)
	e.check(err)
	open := e.path(e.an, 0, b)
	e.assign(e.an, open.ID, "2026-12-30", e.binh)
	got, more, err := e.Unfinished(ctx, e.binh)
	if err != nil || more || len(got) != 1 || got[0].ID != open.ID {
		t.Errorf("%d unfinished, more %v, %v", len(got), more, err)
	}
	fill(5000, b, "2026-12-31")
	if got, more, err = e.Unfinished(ctx, e.binh); err != nil || !more || len(got) != MaxListed {
		t.Errorf("%d unfinished, more %v, %v", len(got), more, err)
	}
}

func TestADayCanBeTakenAway(t *testing.T) {
	e := newEnv(t)
	p := e.path(e.an, 0, e.page(e.an, "A", e.binh))
	e.assign(e.an, p.ID, "2026-12-30", e.binh)
	_, err := e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.binh.ID}, Due: "2026-12-31", NoDue: true})
	e.refused(err, pages.ErrInvalid)
	_, err = e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.binh.ID}, NoDue: true})
	e.check(err)
	e.want(e.get(e.binh, p.ID).Due, "")
	e.want(e.told(e.binh), "an giao cho bạn lộ trình đọc “Người mới”. Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt")
	e.now = time.Date(2026, 12, 29, 9, 0, 0, 0, ict)
	e.check(e.SendReminders(ctx))
	if e.pushed != 1 {
		t.Errorf("%d pushed for a day that is gone", e.pushed)
	}
}

func TestShowingATickDoesNotShowAnOldQuiz(t *testing.T) {
	e := newEnv(t)
	quiz := e.quiz(e.an, "Bài", e.binh)
	e.passes(e.binh, quiz)
	e.later(time.Minute)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: quiz, Quiz: yes(false)}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, e.get(e.binh, p.ID).Version, e.hidden(e.binh, p.ID)))
	e.want(e.sees(e.an, p.ID, e.binh), "1/1 []")
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: p.Steps[0].ID, Quiz: yes(true)}}})
	e.check(err)
	e.want(e.sees(e.an, p.ID, e.binh), "0/1 [Bài]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "1")
}

func TestAStepAddedLaterDoesNotShowWhatCameBefore(t *testing.T) {
	e := newEnv(t)
	first, quiz, read, late := e.page(e.an, "Vô hại", e.binh), e.quiz(e.an, "Bài", e.binh), e.page(e.an, "Đọc", e.binh), e.quiz(e.an, "Sau", e.binh)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: first}, {PageID: late, Quiz: yes(false)}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	e.later(time.Minute)
	e.passes(e.binh, quiz)
	e.passes(e.binh, late)
	e.confirms(e.binh, read)
	e.exec(`UPDATE read_recipients SET confirmed_at = ? WHERE confirmed_at IS NOT NULL`, e.now.Unix())
	e.later(time.Minute)

	set := func(in ...StepInput) []Step {
		t.Helper()
		e.later(time.Minute)
		p, err := e.Update(ctx, e.an, p.ID, Patch{Steps: in})
		e.check(err)
		return p.Steps
	}
	keep := func(s Step) StepInput { return StepInput{ID: s.ID} }
	steps := set(keep(p.Steps[0]), keep(p.Steps[1]), StepInput{PageID: quiz, Quiz: yes(true)}, StepInput{PageID: read})
	e.want(e.sees(e.an, p.ID, e.binh), "0/4 [Vô hại Sau Bài Đọc]")
	e.want(line(e.get(e.binh, p.ID)), "Vô hại Sau Bài+ Đọc+ 2/4 locked 0")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "2")

	steps = set(keep(steps[0]), StepInput{ID: steps[1].ID, Quiz: yes(true)}, keep(steps[2]), keep(steps[3]))
	e.want(e.sees(e.an, p.ID, e.binh), "0/4 [Vô hại Sau Bài Đọc]")
	e.want(fmt.Sprint(len(e.hidden(e.binh, p.ID))), "3")

	e.check(e.ShowEarlier(ctx, e.binh, p.ID, e.get(e.binh, p.ID).Version, e.hidden(e.binh, p.ID)))
	e.want(e.sees(e.an, p.ID, e.binh), "3/4 [Vô hại]")
	steps = set(keep(steps[2]), keep(steps[0]), StepInput{ID: steps[1].ID, Quiz: yes(true)}, keep(steps[3]))
	e.want(e.sees(e.an, p.ID, e.binh), "3/4 [Vô hại]")

	steps = set(keep(steps[1]), keep(steps[2]), keep(steps[3]))
	steps = set(append([]StepInput{{PageID: quiz, Quiz: yes(true)}}, keep(steps[0]), keep(steps[1]), keep(steps[2]))...)
	e.want(e.sees(e.an, p.ID, e.binh), "2/4 [Bài Vô hại]")
	e.exec(`UPDATE form_quiz_results SET created_at = ? WHERE form_id = ? AND user_id = ?`, e.now.Unix(), quiz, e.binh.ID)
	e.want(e.sees(e.an, p.ID, e.binh), "3/4 [Vô hại]")
	set(keep(steps[1]), StepInput{ID: steps[0].ID, Quiz: yes(true)}, keep(steps[2]), keep(steps[3]))
	e.want(e.sees(e.an, p.ID, e.binh), "3/4 [Vô hại]")
}

func TestTheClickShowsOnlyTheStepsThePersonWasTold(t *testing.T) {
	e := newEnv(t)
	one, two, open := e.quiz(e.an, "Một", e.binh), e.quiz(e.an, "Hai", e.binh), e.page(e.an, "Chưa xong", e.binh)
	e.passes(e.binh, one)
	e.passes(e.binh, two)
	e.later(time.Minute)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: one, Quiz: yes(true)}, {PageID: open}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	told := e.hidden(e.binh, p.ID)
	e.want(fmt.Sprint(told), "["+p.Steps[0].ID+"]")
	p, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: p.Steps[0].ID}, {ID: p.Steps[1].ID}, {PageID: two, Quiz: yes(true)}}})
	e.check(err)
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, p.Version, nil))
	e.want(e.sees(e.an, p.ID, e.binh), "0/3 [Một Chưa xong Hai]")
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, p.Version, append(told, p.Steps[1].ID, "NOPE")))
	e.want(e.sees(e.an, p.ID, e.binh), "1/3 [Chưa xong Hai]")
	e.want(fmt.Sprint(e.hidden(e.binh, p.ID)), "["+p.Steps[2].ID+"]")
	e.later(time.Minute)
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[1].ID, true)
	e.check(err)
	e.check(e.SetLeads(ctx, e.an, p.ID, nil))
	var shown int
	e.check(e.d.QueryRow(`SELECT count(*) FROM path_shown`).Scan(&shown))
	e.want(fmt.Sprint(shown), "1")
}

func TestAReminderForSeveralPathsStaysWhileOneIsDue(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	var all []Path
	for _, title := range []string{"P0", "P1", "P2"} {
		p, err := e.Create(ctx, e.an, Input{Title: title, Steps: []StepInput{{PageID: a}}})
		e.check(err)
		e.assign(e.an, p.ID, "2026-12-30", e.binh)
		all = append(all, p)
	}
	e.now = time.Date(2026, 12, 29, 8, 0, 0, 0, ict)
	e.exec(`UPDATE notifications SET read_at = 1`)
	e.check(e.SendReminders(ctx))
	reminder := func(text, path string, unread int) {
		t.Helper()
		items, seen, err := e.notes.Feed(ctx, e.ps, e.users, e.binh.ID, 0, 50)
		e.check(err)
		stored, err := e.notes.Unread(ctx, e.binh.ID)
		e.check(err)
		got, link := "", ""
		for _, it := range items {
			if x := notify.EventText("vi", it.Note, it.ActorName); strings.Contains(x, "còn bước chưa xong") {
				got, link = got+x, notify.EventPath(it.Note)
			}
		}
		if got != text || link != path || seen != unread || stored != unread {
			t.Errorf("got %q -> %q, unread %d, bell %d", got, link, seen, stored)
		}
	}
	reminder("Lộ trình đọc “P0” và 2 lộ trình khác của bạn còn bước chưa xong, hạn là 30/12/2026", "/paths", 1)
	e.check(e.Remove(ctx, e.an, all[0].ID, e.binh.ID))
	reminder("Lộ trình đọc “P1” và 1 lộ trình khác của bạn còn bước chưa xong, hạn là 30/12/2026", "/paths", 1)
	e.assign(e.an, all[1].ID, "2027-01-04", e.binh)
	reminder("Lộ trình đọc “P2” và 1 lộ trình khác của bạn còn bước chưa xong, hạn là 30/12/2026", "/paths", 1)
	noDue := func(p Path) {
		t.Helper()
		_, err := e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.binh.ID}, NoDue: true, Confirm: true})
		e.check(err)
	}
	noDue(all[1])
	reminder("Lộ trình đọc “P2” của bạn còn bước chưa xong, hạn là 30/12/2026", all[2].Path(), 1)
	noDue(all[2])
	reminder("", "", 0)
}

func TestTheClickIsRefusedOnceThePathChanged(t *testing.T) {
	e := newEnv(t)
	quiz := e.quiz(e.an, "Bài", e.binh)
	e.passes(e.binh, quiz)
	e.confirms(e.binh, quiz)
	e.later(time.Minute)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: quiz, Quiz: yes(false)}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	told, seen := e.hidden(e.binh, p.ID), e.get(e.binh, p.ID).Version
	e.want(fmt.Sprint(len(told)), "1")
	p, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: p.Steps[0].ID, Quiz: yes(true)}}})
	e.check(err)
	e.refused(e.ShowEarlier(ctx, e.binh, p.ID, seen, told), ErrStale)
	e.want(e.sees(e.an, p.ID, e.binh), "0/1 [Bài]")
	e.check(e.ShowEarlier(ctx, e.binh, p.ID, p.Version, told))
	e.want(e.sees(e.an, p.ID, e.binh), "1/1 []")
}

func TestTheClickIsRefusedOnceSomeoneNewIsInCharge(t *testing.T) {
	e := newEnv(t)
	a := e.quiz(e.an, "A", e.binh, e.chi)
	e.passes(e.binh, a)
	e.later(time.Minute)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: a, Quiz: yes(true)}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	told, seen := e.hidden(e.binh, p.ID), e.get(e.binh, p.ID).Version
	e.check(e.SetLeads(ctx, e.an, p.ID, []int64{e.chi.ID}))
	e.refused(e.ShowEarlier(ctx, e.binh, p.ID, seen, told), ErrStale)
	e.want(e.sees(e.chi, p.ID, e.binh), "0/1 [A]")
}

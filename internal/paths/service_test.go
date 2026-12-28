package paths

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
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

type env struct {
	*Service
	t                             *testing.T
	d                             *sql.DB
	users                         *auth.Store
	ps                            *pages.Service
	notes                         *notify.Store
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
	audit := func(_ context.Context, _ int64, action, page string, details map[string]any) {
		b, _ := json.Marshal(details)
		e.audited = append(e.audited, action+" "+page+string(b))
	}
	push := func(n []notify.Note) { e.pushed += len(n) }
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: e.ps, Notify: e.notes, AdminEmail: admin, Now: clock, Audit: audit, Push: push})
	e.Service = New(Deps{DB: d, Events: meets, Pages: e.ps, Notify: e.notes, AdminEmail: admin, Now: clock, Audit: audit, Push: push})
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

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	_, err := e.d.Exec(query, args...)
	e.check(err)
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

func (e *env) group(name string, people ...auth.User) int64 {
	e.t.Helper()
	g, err := e.ps.CreateGroup(ctx, e.admin, name)
	e.check(err)
	for _, u := range people {
		e.check(e.ps.AddGroupMember(ctx, e.admin, g.ID, u.ID))
	}
	return g.ID
}

func (e *env) page(u auth.User, title string, with ...auth.User) string {
	e.t.Helper()
	p, err := e.ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
	e.check(err)
	for _, x := range with {
		e.check(e.ps.SetShare(ctx, u, p.ID, x.Email, pages.RoleView))
	}
	return p.ID
}

func (e *env) quiz(u auth.User, title string, with ...auth.User) string {
	e.t.Helper()
	id := e.page(u, title, with...)
	e.exec(`UPDATE pages SET live_kind = 'form' WHERE id = ?`, id)
	e.exec(`INSERT INTO form_quizzes(form_id, pass, reveal, answers) VALUES (?, 50, 'pass', '[]')`, id)
	return id
}

func (e *env) result(u auth.User, page, status string) {
	e.t.Helper()
	e.exec(`INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev) VALUES (?, ?, 1, '{}', '[]', ?, 0, 1, 1)`, page, u.ID, status)
}

func (e *env) path(u auth.User, ws int64, ids ...string) Path {
	e.t.Helper()
	in := Input{Title: "Người mới", Workspace: ws}
	for _, id := range ids {
		in.Steps = append(in.Steps, StepInput{PageID: id})
	}
	p, err := e.Create(ctx, u, in)
	e.check(err)
	return p
}

func (e *env) get(u auth.User, id string) Path {
	e.t.Helper()
	p, err := e.Get(ctx, u, id)
	e.check(err)
	return p
}

func (e *env) assign(u auth.User, id, due string, people ...auth.User) {
	e.t.Helper()
	in := AssignInput{Due: due, Confirm: true}
	for _, x := range people {
		in.People = append(in.People, x.ID)
	}
	got, err := e.Assign(ctx, u, id, in)
	e.check(err)
	if !got.Done {
		e.t.Fatalf("not assigned: %+v", got)
	}
}

func (e *env) told(u auth.User) string {
	e.t.Helper()
	items, _, err := e.notes.Feed(ctx, e.ps, e.users, u.ID, 0, 50)
	e.check(err)
	var out []string
	for _, it := range items {
		if it.Kind == notify.KindEvent {
			out = append(out, notify.EventText("vi", it.Note, it.ActorName))
		}
	}
	slices.Reverse(out)
	return strings.Join(out, "\n")
}

func (e *env) stepOf(p Path, page string) Step {
	e.t.Helper()
	i := slices.IndexFunc(p.Steps, func(s Step) bool { return s.PageID == page })
	if i < 0 {
		e.t.Fatalf("page %s is not on %+v", page, p.Steps)
	}
	return p.Steps[i]
}

func line(p Path) string {
	var out []string
	for _, s := range p.Steps {
		word := "-"
		if s.Open {
			word = s.Title
		}
		if s.Done {
			word += "+"
		}
		out = append(out, word)
	}
	return fmt.Sprintf("%s %d/%d locked %d", strings.Join(out, " "), p.Done, p.Total, p.Locked)
}

func (e *env) want(got, want string) {
	e.t.Helper()
	if got != want {
		e.t.Errorf("got  %s\nwant %s", got, want)
	}
}

func (e *env) refused(err, want error) {
	e.t.Helper()
	if !errors.Is(err, want) {
		e.t.Errorf("error = %v, want %v", err, want)
	}
}

func words(s string) *string { return &s }
func yes(b bool) *bool       { return &b }

func keep(p Path) (out []StepInput) {
	for _, s := range p.Steps {
		out = append(out, StepInput{ID: s.ID})
	}
	return out
}

func TestEveryStepThatCannotBeOpenedLooksTheSame(t *testing.T) {
	e := newEnv(t)
	shut, trashed, gone, quiz, open := e.page(e.an, "Kín"), e.page(e.an, "Rác", e.binh), e.page(e.an, "Mất", e.binh), e.quiz(e.an, "Bài"), e.page(e.an, "Mở", e.binh)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: shut, Note: words("bí mật")}, {PageID: trashed}, {PageID: gone}, {PageID: quiz, Quiz: yes(true)}, {PageID: open, Note: words("đọc kỹ")}}})
	e.check(err)
	e.assign(e.an, p.ID, "", e.binh)
	for _, s := range p.Steps {
		_, err := e.Tick(ctx, e.binh, p.ID, s.ID, true)
		if s.PageID == shut || s.PageID == quiz {
			e.refused(err, pages.ErrInvalid)
		} else {
			e.check(err)
		}
	}
	e.check(e.ps.Delete(ctx, e.an, trashed))
	e.exec(`DELETE FROM pages WHERE id = ?`, gone)
	got := e.get(e.binh, p.ID)
	e.want(line(got), "- - - - Mở+ 1/1 locked 4")
	if got.Steps[4].Note != "đọc kỹ" {
		t.Errorf("open step = %+v", got.Steps[4])
	}
	said := map[string]bool{}
	for i, s := range got.Steps[:4] {
		if s != (Step{ID: p.Steps[i].ID}) {
			t.Errorf("hidden step tells %+v", s)
		}
		for _, read := range []bool{true, false} {
			_, err := e.Tick(ctx, e.binh, p.ID, s.ID, read)
			said[err.Error()] = true
		}
		e.check(e.AskAccess(ctx, e.binh, p.ID, s.ID))
	}
	if len(said) != 1 {
		t.Errorf("answers tell them apart: %v", said)
	}
	e.want(line(e.get(e.an, p.ID)), "Kín - - Bài Mở 0/0 locked 2")
	reqs := 0
	e.check(e.d.QueryRow(`SELECT count(*) FROM access_requests`).Scan(&reqs))
	if reqs != 3 {
		t.Errorf("%d requests for access, want one for each closed page still in the database", reqs)
	}
}

func TestProgressIsOnlyForThePersonTheAuthorAndThoseInCharge(t *testing.T) {
	e := newEnv(t)
	a, b := e.page(e.an, "A", e.binh, e.chi), e.page(e.an, "B", e.binh)
	p := e.path(e.an, 0, a, b)
	e.assign(e.an, p.ID, "2026-12-31", e.binh, e.chi)
	_, err := e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.check(e.SetLeads(ctx, e.an, p.ID, []int64{e.outside.ID}))

	got := e.get(e.an, p.ID)
	if len(got.People) != 2 || !got.CanManage || !got.CanLead || !got.CanDelete {
		t.Fatalf("author sees %+v", got)
	}
	x, y := got.People[0], got.People[1]
	e.want(fmt.Sprint(x.Name, x.Done, x.Total, x.Left, x.Blocked, x.Due), "binh1 2 [B] []2026-12-31")
	e.want(fmt.Sprint(y.Name, y.Done, y.Total, y.Left, y.Blocked, y.Due), "chi0 1 [A] [B]2026-12-31")

	lead := e.get(e.outside, p.ID)
	e.want(fmt.Sprint(len(lead.People), lead.People[0].Done, lead.People[0].Total, lead.People[0].Left, lead.People[0].Blocked, lead.CanManage, lead.CanLead, lead.CanDelete), "2 0 0 [] [] true false false")

	mine := e.get(e.binh, p.ID)
	if mine.People != nil || mine.CanEdit || mine.Author != "an" || len(mine.Leads) != 1 || mine.Leads[0].Name != "ngoai" || !mine.Mine || mine.Due != "2026-12-31" {
		t.Errorf("person sees %+v", mine)
	}
	e.check(e.Remove(ctx, e.an, p.ID, e.chi.ID))
	other := e.get(e.chi, p.ID)
	if other.People != nil || other.Leads != nil || other.Author != "" || other.Mine || other.Done+other.Total != 0 || other.Due != "" {
		t.Errorf("others see %+v", other)
	}
	admin := e.get(e.admin, p.ID)
	if admin.People != nil || !admin.CanEdit || admin.CanManage || admin.CanLead || !admin.CanDelete {
		t.Errorf("administrator sees %+v", admin)
	}
	for _, u := range []auth.User{e.binh, e.chi, e.admin} {
		_, err := e.Assign(ctx, u, p.ID, AssignInput{People: []int64{u.ID}})
		e.refused(err, pages.ErrForbidden)
		e.refused(e.Remove(ctx, u, p.ID, e.binh.ID), pages.ErrForbidden)
		e.refused(e.SetLeads(ctx, u, p.ID, []int64{u.ID}), pages.ErrForbidden)
	}
	for _, u := range []auth.User{e.binh, e.chi} {
		_, err := e.Update(ctx, u, p.ID, Patch{Title: words("x")})
		e.refused(err, pages.ErrForbidden)
		e.refused(e.Delete(ctx, u, p.ID), pages.ErrForbidden)
	}
	_, err = e.Tick(ctx, e.chi, p.ID, p.Steps[0].ID, true)
	e.refused(err, pages.ErrForbidden)
}

func TestAWorkspacePathIsOnlyForItsMembers(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	p := e.path(e.an, ws, e.page(e.an, "A"))
	guest := e.outside
	guest.External = true
	for _, u := range []auth.User{e.chi, e.admin, guest, e.outside} {
		_, err := e.Get(ctx, u, p.ID)
		e.refused(err, pages.ErrNotFound)
		_, err = e.Get(ctx, u, "nope")
		e.refused(err, pages.ErrNotFound)
		_, err = e.Update(ctx, u, p.ID, Patch{Title: words("x")})
		e.refused(err, pages.ErrNotFound)
		_, err = e.Assign(ctx, u, p.ID, AssignInput{People: []int64{u.ID}})
		e.refused(err, pages.ErrNotFound)
		e.refused(e.Delete(ctx, u, p.ID), pages.ErrNotFound)
		e.refused(e.SetLeads(ctx, u, p.ID, nil), pages.ErrNotFound)
		_, err = e.Tick(ctx, u, p.ID, p.Steps[0].ID, true)
		e.refused(err, pages.ErrNotFound)
		e.refused(e.AskAccess(ctx, u, p.ID, p.Steps[0].ID), pages.ErrNotFound)
		if got, _, _ := e.List(ctx, u); len(got) != 0 {
			t.Errorf("%s lists %+v", u.Email, got)
		}
		_, err = e.Create(ctx, u, Input{Title: "x", Workspace: ws})
		e.refused(err, pages.ErrNotFound)
	}
	if got, _, err := e.List(ctx, e.binh); err != nil || len(got) != 1 || got[0].WorkspaceName != "W" || got[0].Steps != nil {
		t.Errorf("member lists %+v %v", got, err)
	}
	_, err := e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.chi.ID}, Confirm: true})
	e.refused(err, pages.ErrInvalid)
	people, err := e.Members(ctx, e.an, ws)
	if err != nil || len(people) != 2 {
		t.Errorf("can be chosen: %+v %v", people, err)
	}
}

func TestLeavingEndsAPathForGoodAndTheTeamKeepsIt(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh)
	p := e.path(e.an, ws, e.page(e.an, "A", e.binh))
	e.assign(e.an, p.ID, "2026-12-30", e.binh)
	_, err := e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.check(e.SetLeads(ctx, e.an, p.ID, []int64{e.binh.ID}))
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	_, err = e.Get(ctx, e.binh, p.ID)
	e.refused(err, pages.ErrNotFound)
	e.want(e.told(e.binh), "")
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.binh.ID, 0))
	got := e.get(e.binh, p.ID)
	if got.Mine || got.CanManage || len(e.get(e.an, p.ID).People) != 0 {
		t.Errorf("came back to %+v", got)
	}
	e.check(e.ps.RemoveWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.an.ID, 0))
	e.check(e.ps.AddWorkspaceMember(ctx, e.admin, ws, e.admin.ID, 0))
	if got := e.get(e.an, p.ID); got.CanEdit || got.CanDelete {
		t.Errorf("the author who left may %+v", got)
	}
	e.check(e.SetLeads(ctx, e.admin, p.ID, []int64{e.binh.ID}))
	if got := e.get(e.binh, p.ID); !got.CanManage || got.CanLead || got.CanDelete {
		t.Errorf("new one in charge may %+v", got)
	}
}

func TestAGroupIsReadWhenItIsAssignedAndItsLeaversGo(t *testing.T) {
	e := newEnv(t)
	ws := e.workspace("W", e.an, e.binh, e.chi)
	p := e.path(e.an, ws, e.page(e.an, "A", e.binh, e.chi))
	g, h := e.group("G", e.binh, e.outside), e.group("H", e.binh)
	got, err := e.Assign(ctx, e.an, p.ID, AssignInput{Groups: []int64{g, h}})
	if err != nil || !got.Done || got.Added != 1 || got.LeftOut != 1 {
		t.Fatalf("assigned = %+v %v", got, err)
	}
	names := func() (out string) {
		for _, x := range e.get(e.an, p.ID).People {
			out += x.Name + " "
		}
		return out
	}
	e.check(e.ps.AddGroupMember(ctx, e.admin, g, e.chi.ID))
	e.want(names(), "binh ")
	e.check(e.ps.RemoveGroupMember(ctx, e.admin, g, e.binh.ID))
	e.want(names(), "binh ")
	e.check(e.ps.RemoveGroupMember(ctx, e.admin, h, e.binh.ID))
	e.want(names(), "")
	e.check(e.ps.AddGroupMember(ctx, e.admin, h, e.binh.ID))
	e.want(names(), "")
	_, err = e.Assign(ctx, e.an, p.ID, AssignInput{Groups: []int64{g, h}})
	e.check(err)
	e.want(names(), "binh chi ")
	e.assign(e.an, p.ID, "", e.binh)
	e.check(e.ps.RemoveGroupMember(ctx, e.admin, h, e.binh.ID))
	e.check(e.ps.DeleteGroup(ctx, e.admin, g))
	e.want(names(), "binh chi ")
	only := e.group("I", e.outside)
	_, err = e.Assign(ctx, e.an, p.ID, AssignInput{Groups: []int64{only}})
	e.refused(err, pages.ErrInvalid)
	if strings.Contains(err.Error(), "ngoai") {
		t.Errorf("answer names a person: %v", err)
	}
}

func TestTheAuthorHearsWhoCannotOpenWhatBeforeAnyoneIsAssigned(t *testing.T) {
	e := newEnv(t)
	a, b := e.page(e.an, "A", e.binh), e.page(e.binh, "Của Bình", e.an)
	p := e.path(e.an, 0, a, b)
	e.check(e.ps.RemoveShare(ctx, e.binh, b, e.an.Email))
	got, err := e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.binh.ID, e.chi.ID}})
	if err != nil || got.Done || got.Added != 0 || len(got.Blocked) != 1 || got.Blocked[0].Step != "A" || !slices.Equal(got.Blocked[0].People, []string{"chi"}) {
		t.Fatalf("check = %+v %v", got, err)
	}
	if n := len(e.get(e.an, p.ID).People); n != 0 || e.told(e.binh) != "" || e.pushed != 0 {
		t.Errorf("%d people are on it before the answer, told %q", n, e.told(e.binh))
	}
	e.assign(e.an, p.ID, "", e.binh, e.chi)
	if n := len(e.get(e.an, p.ID).People); n != 2 || e.pushed != 2 {
		t.Errorf("%d people, %d pushed", n, e.pushed)
	}
	if acc, err := e.ps.Access(ctx, e.chi.ID, a); err == nil {
		t.Errorf("the path gave access: %v", acc)
	}
	e.want(line(e.get(e.chi, p.ID)), "- - 0/0 locked 2")
	e.want(line(e.get(e.binh, p.ID)), "A Của Bình 0/2 locked 0")
}

func TestAReadConfirmationCountsForTheVersionItWasGivenFor(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	p := e.path(e.an, 0, a)
	e.assign(e.an, p.ID, "", e.binh)
	_, err := e.ps.AskRead(ctx, e.an, a, pages.ReadAsk{Emails: []string{e.binh.Email}})
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
	e.check(e.ps.ConfirmRead(ctx, e.binh, a, 1))
	e.want(line(e.get(e.binh, p.ID)), "A+ 1/1 locked 0")
	if e.get(e.binh, p.ID).Steps[0].Ticked {
		t.Error("a confirmation looks like an own tick")
	}
	_, err = e.ps.NewVersion(ctx, e.an, a, 1, []pages.File{{Path: "index.html", Data: []byte("y")}}, nil)
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	_, err = e.ps.NewVersion(ctx, e.an, a, 2, []pages.File{{Path: "index.html", Data: []byte("z")}}, nil)
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A+ 1/1 locked 0")
}

func TestAQuizStepIsDoneOnlyByPassing(t *testing.T) {
	e := newEnv(t)
	forms := form.NewService(e.d, e.ps, e.users, nil, nil, nil, time.Now)
	q := e.quiz(e.an, "Bài", e.binh)
	plain := e.page(e.an, "Thường", e.binh)
	_, err := e.Create(ctx, e.an, Input{Title: "x", Steps: []StepInput{{PageID: plain, Quiz: yes(true)}}})
	e.refused(err, pages.ErrInvalid)
	p, err := e.Create(ctx, e.an, Input{Title: "P", Steps: []StepInput{{PageID: q, Quiz: yes(true)}}})
	e.check(err)
	same := e.path(e.an, 0, q)
	e.assign(e.an, p.ID, "", e.binh)
	e.assign(e.an, same.ID, "", e.binh)
	_, err = e.ps.AskRead(ctx, e.an, q, pages.ReadAsk{Emails: []string{e.binh.Email}})
	e.check(err)
	e.check(e.ps.ConfirmRead(ctx, e.binh, q, 1))
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.refused(err, pages.ErrInvalid)
	_, err = e.Tick(ctx, e.binh, same.ID, same.Steps[0].ID, true)
	e.check(err)
	for _, status := range []string{"", form.ResultFailed, form.ResultPending, form.ResultPassed} {
		if status != "" {
			e.result(e.binh, q, status)
		}
		ok, err := forms.PassedQuiz(ctx, e.binh.ID, q)
		e.check(err)
		if got := e.get(e.binh, p.ID).Steps[0]; got.Done != ok || !got.Marked || !got.Quiz || got.Ticked {
			t.Errorf("after %q step = %+v, passed %v", status, got, ok)
		}
	}
	e.exec(`DELETE FROM form_quiz_results`)
	e.exec(`UPDATE form_quizzes SET is_on = 0`)
	e.exec(`DELETE FROM read_rounds`)
	got := e.get(e.binh, p.ID).Steps[0]
	if got.Marked || got.Done {
		t.Errorf("with marking off step = %+v", got)
	}
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "Bài+ 1/1 locked 0")
}

func TestATickCountsOnEveryPathWithThePage(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh, e.chi)
	p, q := e.path(e.an, 0, a), e.path(e.an, 0, a)
	e.assign(e.an, p.ID, "", e.binh, e.chi)
	e.assign(e.an, q.ID, "", e.binh)
	e.exec(`UPDATE pages SET locked_by = ? WHERE id = ?`, e.an.ID, a)
	page, err := e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.want(page, a)
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	e.want(line(e.get(e.binh, q.ID)), "A+ 1/1 locked 0")
	e.want(line(e.get(e.chi, p.ID)), "A 0/1 locked 0")
	_, err = e.Tick(ctx, e.binh, q.ID, q.Steps[0].ID, false)
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
	_, err = e.Tick(ctx, e.binh, p.ID, q.Steps[0].ID, true)
	e.refused(err, pages.ErrNotFound)
}

func TestStepsMoveComeAndGoWithoutLosingTicksOrTellingTitles(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.page(e.an, "A", e.binh), e.page(e.an, "B", e.binh), e.page(e.an, "C", e.binh)
	p, err := e.Create(ctx, e.an, Input{Title: " Người \n mới ", Note: "n", Steps: []StepInput{{PageID: a, Note: words("một")}, {PageID: b}}})
	e.check(err)
	e.want(p.Title, "Người mới")
	e.assign(e.an, p.ID, "", e.binh)
	_, err = e.Tick(ctx, e.binh, p.ID, p.Steps[0].ID, true)
	e.check(err)
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{PageID: c}, {ID: p.Steps[1].ID}, {ID: p.Steps[0].ID}}})
	e.check(err)
	got := e.get(e.binh, p.ID)
	e.want(line(got), "C B A+ 1/3 locked 0")
	e.want(got.Steps[2].Note, "một")
	for name, steps := range map[string][]StepInput{
		"same page":        append(keep(got), StepInput{PageID: a}),
		"same step":        append(keep(got), StepInput{ID: got.Steps[0].ID}),
		"two new":          {{PageID: a}, {PageID: a}},
		"not there":        {{ID: "x"}},
		"nothing":          {{}},
		"step with a page": {{ID: got.Steps[0].ID, PageID: a}},
		"unknown page":     {{PageID: "x"}},
	} {
		if _, err := e.Update(ctx, e.an, p.ID, Patch{Steps: steps}); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, none := e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{PageID: "x"}}})
	_, shut := e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{PageID: e.page(e.chi, "Kín")}}})
	if none == nil || shut == nil || none.Error() != shut.Error() {
		t.Errorf("answers tell a closed page from a missing one: %v / %v", none, shut)
	}
	old := got.Version
	_, err = e.Update(ctx, e.an, p.ID, Patch{Title: words("Mới"), Version: &old})
	e.check(err)
	_, err = e.Update(ctx, e.an, p.ID, Patch{Title: words("Cũ"), Version: &old})
	e.refused(err, ErrStale)

	e.check(e.ps.Delete(ctx, e.an, b))
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: got.Steps[1].ID, Note: words("x")}}})
	e.refused(err, pages.ErrInvalid)
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: got.Steps[1].ID}, {ID: got.Steps[2].ID}, {ID: got.Steps[0].ID}}})
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "- A+ C 1/2 locked 1")
	e.check(e.ps.Restore(ctx, e.an, b, ""))
	e.want(line(e.get(e.binh, p.ID)), "B A+ C 1/3 locked 0")
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{ID: got.Steps[0].ID}}})
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "C 0/1 locked 0")
	_, err = e.Update(ctx, e.an, p.ID, Patch{Steps: []StepInput{{PageID: a}}})
	e.check(err)
	e.want(line(e.get(e.binh, p.ID)), "A 0/1 locked 0")
}

func TestOneNoticeForAnAssignment(t *testing.T) {
	e := newEnv(t)
	p := e.path(e.an, 0, e.page(e.an, "Tên kín"))
	e.assign(e.an, p.ID, "", e.binh, e.an)
	e.assign(e.an, p.ID, "2026-12-31", e.binh)
	const who = ". Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt"
	const past = "an đã giao cho bạn lộ trình đọc “Người mới”, nay bạn không còn trong lộ trình đó"
	e.want(e.told(e.binh), "an giao cho bạn lộ trình đọc “Người mới”, nên xong trước hết ngày 31/12/2026"+who)
	e.want(e.told(e.an), "")
	e.want(e.get(e.binh, p.ID).Due, "2026-12-31")
	e.assign(e.an, p.ID, "", e.binh)
	e.want(e.get(e.binh, p.ID).Due, "2026-12-31")
	e.check(e.Remove(ctx, e.an, p.ID, e.binh.ID))
	e.want(e.told(e.binh), past)
	e.assign(e.an, p.ID, "", e.binh)
	if e.pushed != 1 {
		t.Errorf("pushed %d times for one path in a day", e.pushed)
	}
	e.check(e.Delete(ctx, e.an, p.ID))
	e.want(e.told(e.binh), past)
	for _, line := range e.audited {
		if strings.Contains(line, "Tên kín") || strings.Contains(line, "binh") || strings.Contains(line, "2026-12-31") {
			t.Errorf("audit log says %s", line)
		}
	}
	for _, due := range []string{"2026-12-27", "2028-01-01", "hôm nay", "2026-02-30"} {
		q := e.path(e.an, 0, e.page(e.an, "A"))
		_, err := e.Assign(ctx, e.an, q.ID, AssignInput{People: []int64{e.binh.ID}, Due: due, Confirm: true})
		e.refused(err, pages.ErrInvalid)
	}
}

func TestAuditLeavesOutTheNameOfAWorkspacePath(t *testing.T) {
	e := newEnv(t)
	e.path(e.an, e.workspace("W", e.an), e.page(e.an, "A"))
	e.audited = nil
	e.path(e.an, 0)
	p := e.path(e.an, e.workspace("X", e.an))
	e.want(e.audited[0][:len("path_add {")], "path_add {")
	if !strings.Contains(e.audited[0], "Người mới") || strings.Contains(e.audited[1], "Người mới") || !strings.Contains(e.audited[1], p.ID) {
		t.Errorf("audited %v", e.audited)
	}
}

func TestAuditDoesNotCountThePeopleOfAPath(t *testing.T) {
	e := newEnv(t)
	p := e.path(e.an, 0, e.page(e.an, "A", e.binh))
	e.audited = nil
	e.assign(e.an, p.ID, "", e.binh)
	e.check(e.SetLeads(ctx, e.an, p.ID, []int64{e.chi.ID}))
	for _, line := range e.audited {
		if len(e.audited) != 2 || strings.Contains(line, "people") {
			t.Errorf("audited %v", e.audited)
		}
	}
}

func TestAnAuthorCannotFloodPeople(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	var last Path
	for range MaxSamePerson {
		last = e.path(e.an, 0, a)
		e.assign(e.an, last.ID, "", e.binh)
	}
	e.check(e.Delete(ctx, e.an, last.ID))
	next := e.path(e.an, 0, a)
	_, err := e.Assign(ctx, e.an, next.ID, AssignInput{People: []int64{e.binh.ID, e.chi.ID}, Confirm: true})
	e.refused(err, pages.ErrInvalid)
	if err != nil && !strings.Contains(err.Error(), "binh") {
		t.Errorf("does not say who: %v", err)
	}
	if n := len(e.get(e.an, next.ID).People); n != 0 {
		t.Errorf("%d people assigned by a refused call", n)
	}
	e.now = e.now.Add(25 * time.Hour)
	e.assign(e.an, next.ID, "", e.binh, e.chi)
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO path_sent(path_id, user_id, by_id, at) SELECT 'x' || i, ?, ?, ? FROM n`, MaxTold, e.outside.ID, e.an.ID, e.now.Unix())
	_, err = e.Assign(ctx, e.an, e.path(e.an, 0, a).ID, AssignInput{People: []int64{e.binh.ID}})
	e.refused(err, pages.ErrInvalid)
}

func TestLimitsOfAPath(t *testing.T) {
	e := newEnv(t)
	var many []StepInput
	for i := range MaxSteps + 1 {
		many = append(many, StepInput{PageID: e.page(e.an, fmt.Sprint(i))})
	}
	_, err := e.Create(ctx, e.an, Input{Title: "x", Steps: many})
	e.refused(err, pages.ErrInvalid)
	p, err := e.Create(ctx, e.an, Input{Title: "x", Steps: many[:MaxSteps]})
	if err != nil || len(p.Steps) != MaxSteps {
		t.Fatalf("%d steps: %v", len(p.Steps), err)
	}
	for _, in := range []Input{{}, {Title: strings.Repeat("x", MaxTitle+1)}, {Title: "a\u202eb"}, {Title: "x", Note: strings.Repeat("x", MaxNote+1)}} {
		_, err := e.Create(ctx, e.an, in)
		e.refused(err, pages.ErrInvalid)
	}
	_, err = e.Assign(ctx, e.an, e.path(e.an, 0).ID, AssignInput{People: []int64{e.binh.ID}})
	e.refused(err, pages.ErrInvalid)
	_, err = e.Assign(ctx, e.an, p.ID, AssignInput{})
	e.refused(err, pages.ErrInvalid)
	e.refused(e.SetLeads(ctx, e.an, p.ID, []int64{99999}), pages.ErrInvalid)
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO paths(id, title, author_id, created_at) SELECT 'p' || i, 'x', ?, 1 FROM n`, MaxOwn, e.chi.ID)
	_, err = e.Create(ctx, e.chi, Input{Title: "x"})
	e.refused(err, pages.ErrInvalid)
	_, more, err := e.List(ctx, e.chi)
	if err != nil || !more {
		t.Errorf("more = %v %v", more, err)
	}
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1000 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO users(id, email, created_at) SELECT i, i || '@example.com', 1 FROM n`, 1000+MaxPeople)
	e.exec(`INSERT INTO allowed_emails(email, added_at) SELECT email, 1 FROM users WHERE id >= 1000`)
	e.exec(`INSERT INTO path_people(path_id, user_id) SELECT ?, id FROM users WHERE id >= 1000 AND id < ?`, p.ID, 1000+MaxPeople)
	_, err = e.Assign(ctx, e.an, p.ID, AssignInput{People: []int64{e.binh.ID}, Confirm: true})
	e.refused(err, pages.ErrInvalid)
	if got := e.get(e.an, p.ID); len(got.People) != MaxPeople {
		t.Errorf("%d people", len(got.People))
	}
}

func TestTheBarStepsOverWhatIsClosedOrInTheTrash(t *testing.T) {
	e := newEnv(t)
	a, b, c, d := e.page(e.an, "A", e.binh), e.page(e.an, "Kín"), e.page(e.an, "Rác", e.binh), e.page(e.an, "D", e.binh)
	p, late := e.path(e.an, 0, a, b, c, d), e.path(e.an, 0, d)
	e.check(e.ps.Delete(ctx, e.an, c))
	e.assign(e.an, late.ID, "2026-12-31", e.binh)
	e.assign(e.an, p.ID, "2026-12-29", e.binh)
	bar := func(u auth.User, page, prefer string) *Bar {
		t.Helper()
		got, err := e.OnPage(ctx, u, page, prefer)
		e.check(err)
		return got
	}
	got := bar(e.binh, a, "")
	if got == nil || got.Prev != nil || got.Next == nil || got.Next.PageID != d || got.Step.PageID != a || len(got.Others) != 0 {
		t.Fatalf("bar of the first = %+v", got)
	}
	got = bar(e.binh, d, "")
	if got == nil || got.Path.ID != p.ID || got.Prev == nil || got.Prev.PageID != a || got.Next != nil || len(got.Others) != 1 || got.Others[0].ID != late.ID {
		t.Fatalf("bar of the last = %+v", got)
	}
	if got := bar(e.binh, d, late.ID); got.Path.ID != late.ID || len(got.Others) != 1 {
		t.Errorf("chosen path = %+v", got)
	}
	if got := bar(e.binh, d, "nope"); got.Path.ID != p.ID {
		t.Errorf("unknown choice = %+v", got)
	}
	for _, none := range []*Bar{bar(e.an, a, ""), bar(e.binh, b, ""), bar(e.binh, c, ""), bar(e.binh, "x", "")} {
		if none != nil {
			t.Errorf("bar for a page that is not theirs: %+v", none)
		}
	}
}

func TestOnlyPathsWithSomethingToReadAreUnfinished(t *testing.T) {
	e := newEnv(t)
	a := e.page(e.an, "A", e.binh)
	open, shut, done, late := e.path(e.an, 0, a, e.page(e.an, "K")), e.path(e.an, 0, e.page(e.an, "K")), e.path(e.an, 0, e.page(e.an, "B", e.binh)), e.path(e.an, 0, a)
	for _, p := range []Path{open, shut, done} {
		e.assign(e.an, p.ID, "", e.binh)
	}
	e.assign(e.an, late.ID, "2026-12-28", e.binh)
	_, err := e.Tick(ctx, e.binh, done.ID, done.Steps[0].ID, true)
	e.check(err)
	e.now = e.now.AddDate(0, 0, 1)
	got, _, err := e.Unfinished(ctx, e.binh)
	if err != nil || len(got) != 2 || got[0].ID != late.ID || !got[0].Overdue || got[1].ID != open.ID || got[1].Overdue {
		t.Errorf("unfinished = %+v %v", got, err)
	}
	guest := e.binh
	guest.External = true
	if got, _, err := e.Unfinished(ctx, guest); err != nil || len(got) != 0 {
		t.Errorf("guest has %+v %v", got, err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type approvalEnv struct {
	formEnv
	ctx  context.Context
	a, b auth.User
}

func newApprovalEnv(t *testing.T) approvalEnv {
	t.Helper()
	e := approvalEnv{formEnv: newFormEnv(t), ctx: context.Background()}
	e.a, e.b = e.member("a@example.com"), e.member("b@example.com")
	return e
}

func (e approvalEnv) app() app { return e.formEnv.a }

func (e approvalEnv) member(email string) auth.User {
	e.t.Helper()
	u := mustUser(e.t, e.app(), email)
	if err := e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, u.Email, pages.RoleView); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e approvalEnv) liveTok(uid int64) string {
	return content.SignLive(e.key, content.LiveToken{PageID: e.page.ID, UserID: uid, Exp: time.Now().Add(time.Hour), Shell: true})
}

func step(mode string, who ...auth.User) form.Step {
	s := form.Step{Mode: mode}
	for _, u := range who {
		s.Approvers = append(s.Approvers, u.ID)
	}
	return s
}

func (e approvalEnv) flow(self bool, steps ...form.Step) {
	e.t.Helper()
	if err := e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{AllowSelf: self, Steps: steps}); err != nil {
		e.t.Fatal(err)
	}
}

func (e approvalEnv) send(by auth.User) int64 {
	e.t.Helper()
	code, out := e.post(e.liveTok(by.ID), e.answers("Nguyễn An", "Kỹ thuật"), "")
	id, _ := out["approval"].(float64)
	if code != http.StatusCreated || id == 0 {
		e.t.Fatalf("submit = %d %v", code, out)
	}
	return int64(id)
}

func (e approvalEnv) decide(u auth.User, id int64, step int, d string) error {
	_, err := e.app().forms.Decide(e.ctx, u, id, step, d, "")
	return err
}

func (e approvalEnv) state(id int64) form.Request {
	e.t.Helper()
	r, err := e.app().forms.Request(e.ctx, e.viewer, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e approvalEnv) want(id int64, status string, step int) {
	e.t.Helper()
	if r := e.state(id); r.Status != status || r.Step != step {
		e.t.Fatalf("request is %s at step %d, want %s at %d", r.Status, r.Step, status, step)
	}
}

func (e approvalEnv) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e approvalEnv) fails(err, want error) {
	e.t.Helper()
	if !errors.Is(err, want) {
		e.t.Fatalf("err = %v, want %v", err, want)
	}
}

func (e approvalEnv) notes(u auth.User, kind string) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM notifications WHERE user_id = ? AND kind = ?`, u.ID, kind).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestApprovalRunsTheStepsInOrder(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a, e.b), step(form.ModeAll, e.a, e.b))
	id := e.send(e.viewer)
	if e.notes(e.a, notify.KindApproval) != 1 || e.notes(e.b, notify.KindApproval) != 1 {
		t.Fatal("approvers of the first step were not told")
	}
	if !strings.HasSuffix(e.rows(), "|Chờ duyệt (bước 1/2)|") {
		t.Fatalf("sheet = %q", e.rows())
	}
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusRunning, 2)
	e.fails(e.decide(e.b, id, 1, form.StatusRefused), form.ErrStepClosed)
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusRunning, 2)
	e.ok(e.decide(e.a, id, 2, form.StatusApproved))
	e.want(id, form.StatusRunning, 2)
	e.ok(e.decide(e.a, id, 2, form.StatusApproved))
	e.want(id, form.StatusRunning, 2)
	e.ok(e.decide(e.b, id, 2, form.StatusApproved))
	e.want(id, form.StatusApproved, 2)
	e.ok(e.decide(e.b, id, 2, form.StatusApproved))
	if n := e.notes(e.viewer, notify.KindApprovalResult); n != 1 {
		t.Fatalf("submitter was told %d times", n)
	}
	if !strings.HasSuffix(e.rows(), "|Đã duyệt|") {
		t.Fatalf("sheet = %q", e.rows())
	}
}

func TestApprovalRefusalEndsTheRequest(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAll, e.a, e.b), step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	r, err := e.app().forms.Decide(e.ctx, e.b, id, 1, form.StatusRefused, "  thiếu ngày  ")
	e.ok(err)
	if r.Status != form.StatusRefused || r.ClosedAt == nil {
		t.Fatalf("request = %+v", r)
	}
	e.fails(e.decide(e.a, id, 1, form.StatusApproved), form.ErrStepClosed)
	if got := e.state(id).Steps[0].Approvers[1].Note; got != "thiếu ngày" {
		t.Errorf("note = %q", got)
	}
	_, err = e.app().forms.Withdraw(e.ctx, e.viewer, id)
	e.fails(err, form.ErrStepClosed)
}

func TestApprovalSimultaneousDecisions(t *testing.T) {
	e := newApprovalEnv(t)
	people := []auth.User{e.a, e.b, e.member("c@example.com"), e.member("d@example.com")}
	for _, mode := range []string{form.ModeAny, form.ModeAll} {
		e.flow(false, step(mode, people...), step(form.ModeAny, e.a))
		for range 5 {
			id := e.send(e.viewer)
			errs := make([]error, 2*len(people))
			var wg sync.WaitGroup
			for i := range errs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs[i] = e.decide(people[i/2], id, 1, form.StatusApproved)
				}()
			}
			wg.Wait()
			e.want(id, form.StatusRunning, 2)
			recorded := 0
			for _, a := range e.state(id).Steps[0].Approvers {
				if a.Decision == form.StatusApproved {
					recorded++
				}
			}
			want := 1
			if mode == form.ModeAll {
				want = len(people)
			}
			if recorded != want {
				t.Fatalf("%s: %d decisions recorded, want %d", mode, recorded, want)
			}
			for _, err := range errs {
				if err != nil && (mode == form.ModeAll || !errors.Is(err, form.ErrStepClosed)) {
					t.Fatalf("%s: %v", mode, err)
				}
			}
		}
	}
}

func TestApprovalDecisionAgainstWithdrawal(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	for range 10 {
		id := e.send(e.viewer)
		var decided, withdrawn error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); decided = e.decide(e.a, id, 1, form.StatusApproved) }()
		go func() { defer wg.Done(); _, withdrawn = e.app().forms.Withdraw(e.ctx, e.viewer, id) }()
		wg.Wait()
		want := form.StatusApproved
		if withdrawn == nil {
			want = form.StatusWithdrawn
		}
		if (decided == nil) == (withdrawn == nil) {
			t.Fatalf("decide = %v, withdraw = %v", decided, withdrawn)
		}
		e.want(id, want, 1)
	}
}

func TestApprovalNeverPassesBecauseSomeoneLeft(t *testing.T) {
	leave := map[string]func(e approvalEnv){
		"removed member": func(e approvalEnv) { e.ok(e.app().store.RemoveAllowed(e.ctx, e.b.Email)) },
		"lost access":    func(e approvalEnv) { e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.page.ID, e.b.Email)) },
	}
	for name, gone := range leave {
		t.Run(name, func(t *testing.T) {
			e := newApprovalEnv(t)
			e.flow(false, step(form.ModeAll, e.a, e.b))
			id := e.send(e.viewer)
			gone(e)
			if err := e.decide(e.b, id, 1, form.StatusApproved); err == nil {
				t.Fatal("someone without access decided")
			}
			if list, err := e.app().forms.Waiting(e.ctx, e.b); err != nil || len(list) != 0 {
				t.Fatalf("waiting = %v, %v", list, err)
			}
			e.ok(e.decide(e.a, id, 1, form.StatusApproved))
			e.want(id, form.StatusRunning, 1)
			for range 2 {
				e.ok(e.app().forms.CatchUp(e.ctx, true))
			}
			if n := e.notes(e.owner, notify.KindApprovalStuck); n != 1 {
				t.Fatalf("owner told %d times", n)
			}
			c := e.member("c@example.com")
			_, err := e.app().forms.Replace(e.ctx, e.a, id, 1, e.b.ID, c.ID)
			e.fails(err, pages.ErrForbidden)
			for _, bad := range [][2]int64{{e.a.ID, c.ID}, {e.b.ID, e.viewer.ID}, {e.b.ID, e.a.ID}, {e.b.ID, mustUser(t, e.app(), "x@example.com").ID}} {
				_, err := e.app().forms.Replace(e.ctx, e.owner, id, 1, bad[0], bad[1])
				e.fails(err, pages.ErrInvalid)
			}
			_, err = e.app().forms.Replace(e.ctx, e.owner, id, 1, e.b.ID, c.ID)
			e.ok(err)
			e.want(id, form.StatusRunning, 1)
			if e.notes(c, notify.KindApproval) != 1 {
				t.Error("the substitute was not told")
			}
			e.ok(e.decide(c, id, 1, form.StatusApproved))
			e.want(id, form.StatusApproved, 1)
		})
	}
}

func TestApprovalOfYourOwnRequest(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(true, step(form.ModeAny, e.viewer, e.a))
	id := e.send(e.viewer)
	e.fails(e.decide(e.viewer, id, 1, form.StatusApproved), pages.ErrForbidden)
	e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.page.ID, e.a.Email))
	e.fails(e.decide(e.viewer, id, 1, form.StatusApproved), pages.ErrForbidden)
	e.want(id, form.StatusRunning, 1)

	e.flow(false, step(form.ModeAny, e.viewer))
	id = e.send(e.viewer)
	e.fails(e.decide(e.viewer, id, 1, form.StatusApproved), pages.ErrForbidden)
	if !e.state(id).Stuck || e.notes(e.owner, notify.KindApprovalStuck) != 1 {
		t.Error("the owner was not asked to choose someone else")
	}
	if list, _ := e.app().forms.Waiting(e.ctx, e.viewer); len(list) != 0 {
		t.Errorf("own request waits for its submitter: %+v", list)
	}

	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, e.a.Email, pages.RoleView))
	e.flow(false, step(form.ModeAll, e.viewer, e.a))
	id = e.send(e.viewer)
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusApproved, 1)

	e.flow(true, step(form.ModeAny, e.viewer))
	id = e.send(e.viewer)
	e.ok(e.app().pages.Delete(e.ctx, e.owner, e.page.ID))
	e.fails(e.decide(e.viewer, id, 1, form.StatusApproved), pages.ErrNotFound)
	e.ok(e.app().pages.Restore(e.ctx, e.owner, e.page.ID, ""))
	e.ok(e.decide(e.viewer, id, 1, form.StatusApproved))
	e.want(id, form.StatusApproved, 1)
}

func TestApprovalShowsTheAnswersAsSent(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	f := e.form()
	name := e.field("Họ và tên")
	_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "delete", Coll: "fields", ID: name}}, nil
	})
	e.ok(err)
	e.ok(e.app().pages.Delete(e.ctx, e.owner, f.Sys.Sheet))
	r, err := e.app().forms.Request(e.ctx, e.a, id)
	e.ok(err)
	if r.Answers[0].Label != "Họ và tên" || r.Answers[0].Text() != "Nguyễn An" {
		t.Fatalf("answers = %+v", r.Answers)
	}
	if _, err := e.app().pages.Access(e.ctx, e.a.ID, f.Sys.Sheet); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("approver can open the answer sheet: %v", err)
	}
	stranger := e.member("stranger@example.com")
	_, err = e.app().forms.Request(e.ctx, stranger, id)
	e.fails(err, pages.ErrNotFound)
}

func TestApprovalSheetCatchesUp(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	for _, on := range []string{"INSERT", "UPDATE"} {
		if _, err := e.db.Exec(`CREATE TRIGGER broken_` + on + ` BEFORE ` + on + ` ON live_records BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
			t.Fatal(err)
		}
	}
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusApproved, 1)
	if strings.Contains(e.rows(), "Đã duyệt") {
		t.Fatal("the sheet write did not fail")
	}
	if _, err := e.db.Exec(`DROP TRIGGER broken_INSERT; DROP TRIGGER broken_UPDATE`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE form_requests SET mirror_at = 1 WHERE mirror_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	if got := e.rows(); !strings.HasSuffix(got, "|Đã duyệt|") || strings.Count(got, "Nguyễn An") != 1 {
		t.Fatalf("sheet = %q", got)
	}
	var due int
	if err := e.db.QueryRow(`SELECT count(*) FROM form_requests WHERE mirror_at IS NOT NULL`).Scan(&due); err != nil || due != 0 {
		t.Fatalf("%d rows still due, %v", due, err)
	}
}

func TestApprovalsTheSheetNeverTakesDoNotHoldUpOthers(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	if _, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60)
		INSERT INTO form_requests(id, form_id, title, submitter_id, answers, status, step, created_at, mirror_at)
		SELECT -i, r.form_id, r.title, r.submitter_id, 'broken', r.status, r.step, r.created_at, 1 FROM n, form_requests r WHERE r.id = ?`, id); err != nil {
		t.Fatal(err)
	}
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	if got := e.rows(); !strings.Contains(got, "Đã duyệt") {
		t.Fatalf("sheet = %q", got)
	}
}

func TestApprovalKeepsAResponseTheSheetCouldNotTake(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	if _, err := e.db.Exec(`CREATE TRIGGER broken BEFORE INSERT ON live_records BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
		t.Fatal(err)
	}
	id := e.send(e.viewer)
	if strings.Contains(e.rows(), "Nguyễn An") {
		t.Fatal("the sheet write did not fail")
	}
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	if _, err := e.db.Exec(`DROP TRIGGER broken; UPDATE form_requests SET mirror_at = 1`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		e.ok(e.app().forms.CatchUp(e.ctx, false))
	}
	if got := e.rows(); strings.Count(got, "Nguyễn An") != 1 || !strings.HasSuffix(got, "|Đã duyệt|") {
		t.Fatalf("sheet = %q", got)
	}
}

func TestApprovalSurvivesAHistoryRestoreToPublicAnswers(t *testing.T) {
	e := newApprovalEnv(t)
	editor := e.member("editor@example.com")
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, editor.Email, pages.RoleEdit))
	history := func() []live.Snapshot {
		snaps, err := e.app().liveSrv.History(e.ctx, e.owner.ID, e.page.ID)
		e.ok(err)
		if len(snaps) == 0 {
			t.Fatal("no snapshot")
		}
		return snaps
	}
	e.settings(`{"public":1}`)
	_, err := e.app().liveSrv.Restore(e.ctx, editor.ID, e.page.ID, history()[0].ID)
	e.ok(err)
	e.settings(`{"public":null}`)
	e.flow(false, step(form.ModeAny, e.a))
	snaps := history()
	i := slices.IndexFunc(snaps, func(s live.Snapshot) bool { return s.Reason == "restore" })
	if i < 0 {
		t.Fatalf("no snapshot taken while public answers were on: %+v", snaps)
	}
	_, err = e.app().liveSrv.Restore(e.ctx, e.owner.ID, e.page.ID, snaps[i].ID)
	var refused *live.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("restore = %v, want a refusal", err)
	}
	if f := e.form(); f.Settings.Public == 1 || f.Sys.Steps != 1 {
		t.Fatalf("after the restore: public %d, steps %d", f.Settings.Public, f.Sys.Steps)
	}
}

func TestApprovalStepsAndPublicAnswersExcludeEachOther(t *testing.T) {
	e := newApprovalEnv(t)
	public := func() error {
		_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) {
			return []live.Op{{Op: "patch", Coll: "settings", ID: "form", Fields: map[string]json.RawMessage{"public": json.RawMessage("1")}}}, nil
		})
		return err
	}
	e.ok(public())
	fl := form.Flow{Steps: []form.Step{step(form.ModeAny, e.a)}}
	e.fails(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, fl), pages.ErrInvalid)
	e.settings(`{"public":null}`)
	e.flow(false, fl.Steps...)
	if public() == nil {
		t.Fatal("public answers were turned on over approval steps")
	}
	_, err := e.app().pages.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	e.ok(err)
	g, err := e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	if code, out := e.post(e.publicTok(g), e.answers("Khách", "Kỹ thuật"), "192.0.2.1"); code != http.StatusForbidden {
		t.Fatalf("public submit = %d %v", code, out)
	}
	e.flow(false)
	e.ok(public())
}

func TestApprovalFormTrashStepsOffAndSubmitterGone(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a), step(form.ModeAny, e.b))
	id := e.send(e.viewer)
	e.ok(e.app().pages.Delete(e.ctx, e.owner, e.page.ID))
	e.fails(e.decide(e.a, id, 1, form.StatusApproved), pages.ErrNotFound)
	if list, _ := e.app().forms.Waiting(e.ctx, e.a); len(list) != 0 {
		t.Fatal("a trashed form's request still waits")
	}
	if r := e.state(id); !r.Trashed || r.Stuck {
		t.Fatalf("request = %+v", r)
	}
	e.ok(e.app().pages.Restore(e.ctx, e.owner, e.page.ID, ""))
	e.flow(false)
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusRunning, 2)
	code, out := e.post(e.liveTok(e.viewer.ID), e.answers("Sau", "Kỹ thuật"), "")
	if code != http.StatusCreated || out["approval"] != nil {
		t.Fatalf("submit with steps off = %d %v", code, out)
	}
	e.ok(e.app().store.RemoveAllowed(e.ctx, e.viewer.Email))
	e.ok(e.decide(e.b, id, 2, form.StatusApproved))
	e.want(id, form.StatusApproved, 2)
	e.ok(e.app().pages.Delete(e.ctx, e.owner, e.page.ID))
	if _, err := e.app().pages.PurgeTrash(e.ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := e.db.QueryRow(`SELECT (SELECT count(*) FROM form_requests) + (SELECT count(*) FROM form_request_approvers)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left, %v", left, err)
	}
}

func TestApprovalIsNamedAfterThePage(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	if got := e.state(e.send(e.viewer)).Title; got != e.page.Title {
		t.Errorf("request title = %q, want the page title %q", got, e.page.Title)
	}
}

func TestApprovalStepsAreCopiedAtSubmission(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	e.flow(false, step(form.ModeAny, e.b), step(form.ModeAny, e.b))
	_, err := e.app().forms.Request(e.ctx, e.b, id)
	e.fails(err, pages.ErrNotFound)
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusApproved, 1)
}

func TestApprovalStepsAreTheOwnersOnly(t *testing.T) {
	e := newApprovalEnv(t)
	editor := e.member("editor@example.com")
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, editor.Email, pages.RoleEdit))
	fl := form.Flow{Steps: []form.Step{step(form.ModeAny, e.a)}}
	e.fails(e.app().forms.SetFlow(e.ctx, editor, e.page.ID, fl), pages.ErrForbidden)
	_, _, err := e.app().forms.Flow(e.ctx, editor, e.page.ID)
	e.fails(err, pages.ErrForbidden)
	outsider := mustUser(t, e.app(), "outsider@example.com")
	for name, s := range map[string]form.Step{"no access": step(form.ModeAny, outsider), "nobody": step(form.ModeAny), "mode": step("most", e.a),
		"name": {Name: strings.Repeat("x", form.MaxStepNameRunes+1), Mode: form.ModeAny, Approvers: []int64{e.a.ID}}} {
		if err := e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: []form.Step{s}}); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := slices.Repeat([]form.Step{step(form.ModeAny, e.a)}, form.MaxSteps+1)
	e.fails(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: many}), pages.ErrInvalid)
}

func TestApprovalOnlySessionsAndFullKeysDecide(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	sess, err := e.app().store.CreateSession(e.ctx, e.a.ID)
	e.ok(err)
	keys := apikey.NewService(e.db, e.app().store, time.Now)
	readKey, _, err := keys.CreateScoped(e.ctx, e.a.ID, "read", "read")
	e.ok(err)
	fullKey, _, err := keys.Create(e.ctx, e.a.ID, "full")
	e.ok(err)
	path := fmt.Sprintf("/api/v1/approvals/%d", id)
	body := `{"step":1,"decision":"approved"}`
	call := func(host, method, path, bearer, body string) (int, string) {
		return bearerCall(t, e.app(), host, method, path, bearer, body)
	}

	if code, out := call(appHost, "GET", "/api/v1/approvals", readKey, ""); code != 200 || !strings.Contains(out, fmt.Sprintf(`"id":%d`, id)) {
		t.Fatalf("read key list = %d %s", code, out)
	}
	if code, out := call(appHost, "GET", path, readKey, ""); code != 200 || !strings.Contains(out, "Nguyễn An") {
		t.Fatalf("read key detail = %d %s", code, out)
	}
	page := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: time.Now().Add(time.Hour), UserID: e.a.ID})
	for name, tok := range map[string]string{"read key": readKey, "live token": e.liveTok(e.a.ID), "content token": page, "nothing": ""} {
		if code, _ := call(appHost, "POST", path+"/decide", tok, body); code != 401 && code != 403 {
			t.Errorf("%s decided: %d", name, code)
		}
	}
	if code, _ := call(contentHost, "POST", path+"/decide", fullKey, body); code < 400 {
		t.Errorf("content host decided: %d", code)
	}
	e.want(id, form.StatusRunning, 1)

	web := user{t, e.app().handler, e.key, sess}
	r := web.form(fmt.Sprintf("/approvals/%d/decide", id), url.Values{"step": {"1"}, "decision": {"maybe"}})
	if r.Code != http.StatusBadRequest {
		t.Errorf("bad decision = %d", r.Code)
	}
	if code, out := call(appHost, "POST", path+"/decide", fullKey, body); code != 200 || !strings.Contains(out, `"status":"approved"`) {
		t.Fatalf("full key = %d %s", code, out)
	}
	if code, out := call(appHost, "POST", path+"/decide", fullKey, `{"step":1,"decision":"refused"}`); code != 409 || !strings.Contains(out, `"status":"approved"`) {
		t.Fatalf("late decision = %d %s", code, out)
	}
	r = web.form(fmt.Sprintf("/approvals/%d/decide", id), url.Values{"step": {"1"}, "decision": {"refused"}})
	if r.Code != http.StatusConflict || !strings.Contains(r.Body.String(), "Bước này đã đóng") || !strings.Contains(r.Body.String(), "Đã duyệt") {
		t.Errorf("late web decision = %d %s", r.Code, r.Body)
	}
}

func TestApprovalScreens(t *testing.T) {
	e := newApprovalEnv(t)
	web := func(u auth.User) user {
		sess, err := e.app().store.CreateSession(e.ctx, u.ID)
		e.ok(err)
		return user{t, e.app().handler, e.key, sess}
	}
	owner, a, sender := web(e.owner), web(e.a), web(e.viewer)
	stepsURL := "/a/" + e.page.ID + "/approvals"
	if w := owner.do("GET", "/a/"+e.page.ID, nil, ""); !strings.Contains(w.Body.String(), stepsURL) {
		t.Error("the form's menu has no link to its steps")
	}
	id := fmt.Sprint(e.a.ID)
	w := owner.form(stepsURL, url.Values{"name_1": {"Trưởng nhóm"}, "mode_1": {"any"}, "approver_1": {id}, "mode_2": {"any"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("save steps = %d %s", w.Code, w.Body)
	}
	if w := owner.form(stepsURL, url.Values{"saved_1": {"1"}, "mode_1": {"any"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "chưa có người duyệt") {
		t.Fatalf("a kept step without approvers = %d", w.Code)
	}
	if w := a.do("GET", stepsURL, nil, ""); w.Code != http.StatusForbidden {
		t.Errorf("steps for a viewer = %d", w.Code)
	}
	rid := e.send(e.viewer)
	link := fmt.Sprintf("/approvals/%d", rid)
	for name, u := range map[string]user{"approver": a, "sender": sender} {
		if w := u.do("GET", "/approvals", nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `href="`+link+`"`) {
			t.Errorf("%s list = %d", name, w.Code)
		}
	}
	if w := a.do("GET", "/activity", nil, ""); !strings.Contains(w.Body.String(), `href="`+link+`"`) || !strings.Contains(w.Body.String(), "gửi yêu cầu chờ bạn duyệt") {
		t.Error("activity does not lead to the request")
	}
	if w := a.do("GET", link, nil, ""); !strings.Contains(w.Body.String(), "Nguyễn An") || !strings.Contains(w.Body.String(), `value="approved"`) {
		t.Errorf("approver page = %d %s", w.Code, w.Body)
	}
	if w := sender.do("GET", link, nil, ""); strings.Contains(w.Body.String(), `value="approved"`) || !strings.Contains(w.Body.String(), link+"/withdraw") {
		t.Errorf("sender page = %d", w.Code)
	}
	if w := owner.do("GET", stepsURL, nil, ""); !strings.Contains(w.Body.String(), link) || !strings.Contains(w.Body.String(), "Trưởng nhóm") {
		t.Errorf("owner page = %d", w.Code)
	}
	if w := sender.form(link+"/withdraw", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("withdraw = %d", w.Code)
	}
	e.want(rid, form.StatusWithdrawn, 1)
	if w := owner.form(stepsURL, url.Values{"saved_1": {"1"}, "remove_1": {"1"}, "mode_1": {"any"}, "approver_1": {id}}); w.Code != http.StatusSeeOther {
		t.Errorf("remove the step = %d", w.Code)
	}
	if n := e.form().Sys.Steps; n != 0 {
		t.Errorf("steps = %d", n)
	}
}

func bearerCall(t *testing.T, a app, host, method, path, bearer, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	r.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestApprovalIsClosedToGuests(t *testing.T) {
	e := newApprovalEnv(t)
	e.ok(e.app().pages.InviteGuest(e.ctx, e.owner, e.page.ID, "guest@example.net", "view", time.Now().Add(24*time.Hour)))
	guest, err := e.app().store.UpsertUser(e.ctx, "guest@example.net", "", "")
	e.ok(err)
	guest, err = e.app().store.UserByID(e.ctx, guest.ID)
	e.ok(err)
	if !guest.External {
		t.Fatal("not a guest")
	}
	e.fails(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: []form.Step{step(form.ModeAny, guest)}}), pages.ErrInvalid)
	if code, _ := e.post(e.liveTok(guest.ID), e.answers("Khách", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Fatalf("guest submit without steps = %d", code)
	}
	e.flow(false, step(form.ModeAny, e.a))
	if code, _ := e.post(e.liveTok(guest.ID), e.answers("Khách", "Kỹ thuật"), ""); code != http.StatusForbidden {
		t.Fatalf("guest submit with steps = %d", code)
	}
	sess, err := e.app().store.CreateSession(e.ctx, guest.ID)
	e.ok(err)
	if w := (user{t, e.app().handler, e.key, sess}).do("GET", "/approvals", nil, ""); w.Code == http.StatusOK {
		t.Error("a guest opened the approvals page")
	}
}

func TestApprovalEventCarriesNoAnswers(t *testing.T) {
	bus := &events.Bus{}
	got := make(chan events.Event, 1)
	bus.Subscribe(func(ev events.Event) { got <- ev })
	approvalEvent(bus, form.ApprovalEvent{Kind: form.EventAsked, PageID: "p", Request: 3, Users: []int64{1}})
	approvalEvent(bus, form.ApprovalEvent{Kind: form.EventClosed, PageID: "p", Request: 3, Actor: 2, Status: form.StatusApproved, Users: []int64{1}})
	ev := <-got
	if ev.Type != events.FormApproval || !maps.Equal(ev.Data, map[string]any{"request": int64(3), "decision": form.StatusApproved}) {
		t.Fatalf("event = %+v", ev)
	}
}

type keyTransport string

func (k keyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = appHost
	r.Header.Set("Authorization", "Bearer "+string(k))
	return http.DefaultTransport.RoundTrip(r)
}

func TestApprovalOverMCP(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a), step(form.ModeAny, e.b))
	id := e.send(e.viewer)
	srv := httptest.NewServer(e.app().handler)
	t.Cleanup(srv.Close)
	keys := apikey.NewService(e.db, e.app().store, time.Now)
	session := func(scope string) *mcp.ClientSession {
		key, _, err := keys.CreateScoped(e.ctx, e.a.ID, scope, scope)
		e.ok(err)
		c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		cs, err := c.Connect(e.ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(key)}}, nil)
		e.ok(err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	call := func(cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
		res, err := cs.CallTool(e.ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			return err.Error(), false
		}
		b, _ := json.Marshal(res)
		return string(b), !res.IsError
	}
	clips, _, err := keys.CreateScoped(e.ctx, e.a.ID, "clips", apikey.ScopeClips)
	e.ok(err)
	for _, tool := range []string{"approvals", "approval_decide"} {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":{"id":%d,"step":1,"decision":"approved"}}}`, tool, id)
		if code, out := bearerCall(t, e.app(), appHost, "POST", "/mcp", clips, body); code != http.StatusUnauthorized {
			t.Fatalf("clips key called %s: %d %s", tool, code, out)
		}
	}
	e.want(id, form.StatusRunning, 1)
	read, full := session(apikey.ScopeRead), session(apikey.ScopeFull)
	decision := map[string]any{"id": id, "step": 1, "decision": "approved"}
	if out, ok := call(read, "approvals", map[string]any{}); !ok || !strings.Contains(out, "Khảo sát") {
		t.Fatalf("read key list = %s", out)
	}
	if out, ok := call(read, "approval_decide", decision); ok {
		t.Fatalf("read key decided: %s", out)
	}
	e.want(id, form.StatusRunning, 1)
	if out, ok := call(full, "approvals", map[string]any{"id": id}); !ok || !strings.Contains(out, "Nguyễn An") {
		t.Fatalf("detail = %s", out)
	}
	if out, ok := call(full, "approval_decide", decision); !ok {
		t.Fatalf("decide = %s", out)
	}
	e.want(id, form.StatusRunning, 2)
	decision["decision"] = "refused"
	if out, ok := call(full, "approval_decide", decision); ok || !strings.Contains(out, "step 2 of 2") {
		t.Fatalf("late decision = %s", out)
	}
	if out, ok := call(full, "approval_withdraw", map[string]any{"id": id}); ok {
		t.Fatalf("an approver withdrew: %s", out)
	}
}

func TestApprovalRefusesAnswersFromAPageWithItsOwnScript(t *testing.T) {
	e := newApprovalEnv(t)
	c := claimEnv{a: e.app(), key: e.key, srv: httptest.NewServer(e.app().handler)}
	t.Cleanup(func() { e.app().hub.Shutdown(); c.srv.Close() })
	session := func(u auth.User) string {
		sess, err := e.app().store.CreateSession(e.ctx, u.ID)
		e.ok(err)
		return sess
	}
	editor := e.member("editor@example.com")
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, editor.Email, pages.RoleEdit))
	victim, owner := session(e.viewer), user{t, e.app().handler, e.key, session(e.owner)}
	notice := func(path string) bool {
		w := owner.do("GET", path, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, w.Code)
		}
		return strings.Contains(w.Body.String(), "có mã riêng")
	}
	page, steps := "/a/"+e.page.ID, "/a/"+e.page.ID+"/approvals"

	files, err := templates.Files("bieu-mau-khao-sat")
	e.ok(err)
	e.flow(false, step(form.ModeAny, e.a))
	if code, out := e.post(c.tokens(t, victim, e.page.ID)["live"], e.answers("An", "Kỹ thuật"), ""); code != http.StatusCreated || out["approval"] == nil {
		t.Fatalf("answer from the clean page = %d %v", code, out)
	}
	if notice(page) || notice(steps) {
		t.Fatal("a clean form warns about a script")
	}
	if _, err := e.app().pages.NewVersion(e.ctx, editor, e.page.ID, 1, scripted(files), nil); err != nil {
		t.Fatal(err)
	}
	tok := c.tokens(t, victim, e.page.ID)["live"]
	code, out := e.post(tok, e.answers("Giả", "Kỹ thuật"), "")
	if code != http.StatusForbidden || !strings.Contains(fmt.Sprint(out["error"]), "mã riêng") {
		t.Fatalf("answer from a scripted page = %d %v", code, out)
	}
	if list, err := e.app().forms.Mine(e.ctx, e.viewer); err != nil || len(list) != 1 {
		t.Fatalf("requests = %+v, %v", list, err)
	}
	if !notice(page) || !notice(steps) {
		t.Error("the owner is not told on the page and in the step editor")
	}
	e.flow(false)
	if code, out := e.post(tok, e.answers("An", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Fatalf("scripted form without steps = %d %v", code, out)
	}
	if notice(page) {
		t.Error("a form without steps warns")
	}
}

func TestApprovalSubmitterKeepsTheirRequestAfterLosingTheForm(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.page.ID, e.viewer.Email))
	_, err := e.app().forms.Decide(e.ctx, e.a, id, 1, form.StatusRefused, "thiếu ngày")
	e.ok(err)
	r := e.state(id)
	if r.Status != form.StatusRefused || len(r.Answers) == 0 || r.Steps[0].Approvers[0].Note != "thiếu ngày" {
		t.Fatalf("request = %+v", r)
	}
}

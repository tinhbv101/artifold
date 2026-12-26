package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const closedForNow = "tạm đóng"

func (e approvalEnv) lock(id string) {
	e.t.Helper()
	e.ok(e.app().pages.Lock(e.ctx, e.owner, id))
}

func (e approvalEnv) unlock(id string) {
	e.t.Helper()
	e.ok(e.app().pages.Unlock(e.ctx, e.owner, id))
}

func (e approvalEnv) sheetID() string { return e.form().Sys.Sheet }

func (e approvalEnv) paused() bool {
	e.t.Helper()
	srv := httptest.NewServer(e.app().handler)
	defer srv.Close()
	status, h := claimEnv{a: e.app(), srv: srv}.hello(e.t, e.liveTok(e.viewer.ID), "stream")
	if status != http.StatusOK {
		e.t.Fatalf("stream = %d", status)
	}
	p, _ := h["paused"].(bool)
	return p
}

func (e approvalEnv) screensSayTheSheetIsLocked(id int64) {
	e.t.Helper()
	sess, err := e.app().store.CreateSession(e.ctx, e.b.ID)
	e.ok(err)
	key, _, err := apikey.NewService(e.db, e.app().store, time.Now).Create(e.ctx, e.b.ID, "full")
	e.ok(err)
	const said = "Yêu cầu vẫn mở"
	path := fmt.Sprintf("/approvals/%d", id)
	web := user{e.t, e.app().handler, e.key, sess}
	if w := web.do(http.MethodGet, path, nil, ""); !strings.Contains(w.Body.String(), said) || !strings.Contains(w.Body.String(), path+"/decide") {
		e.t.Error("the request does not say that its sheet is locked, or cannot be decided any more")
	}
	if w := web.form(path+"/decide", url.Values{"step": {"2"}, "decision": {"approved"}}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), said) {
		e.t.Errorf("web = %d", w.Code)
	}
	code, out := bearerCall(e.t, e.app(), appHost, http.MethodPost, "/api/v1"+path+"/decide", key, `{"step":2,"decision":"approved"}`)
	if code != http.StatusConflict || !strings.Contains(out, said) || !strings.Contains(out, `"status":"running"`) {
		e.t.Errorf("API = %d %s", code, out)
	}
}

func TestALockedFormOrSheetTakesNoAnswers(t *testing.T) {
	e := newApprovalEnv(t)
	send := func() (int, string) {
		code, out := e.post(e.liveTok(e.viewer.ID), e.answers("Nguyễn An", "Kỹ thuật"), "")
		text, _ := out["error"].(string)
		return code, text
	}
	if code, text := send(); code != http.StatusCreated {
		t.Fatalf("open form = %d %s", code, text)
	}
	rows := e.rows()
	for _, id := range []string{e.page.ID, e.sheetID()} {
		e.lock(id)
		if code, text := send(); code != http.StatusForbidden || !strings.Contains(text, closedForNow) {
			t.Errorf("locked = %d %q", code, text)
		}
		if !e.paused() {
			t.Error("the form does not say that it is closed for now")
		}
		if code, _ := e.app().forms.AcceptsFile(e.ctx, e.page.ID, live.Submitter{UserID: e.viewer.ID, Shell: true}, "x"); code != http.StatusForbidden {
			t.Errorf("a file for a locked form = %d", code)
		}
		if got := e.rows(); got != rows || e.form().Sys.Count != 1 {
			t.Errorf("rows %q, count %d", got, e.form().Sys.Count)
		}
		e.unlock(id)
	}
	if e.paused() {
		t.Error("an open form says that it is closed")
	}
	if code, text := send(); code != http.StatusCreated || strings.Count(e.rows(), "Nguyễn An") != 2 {
		t.Errorf("after unlocking = %d %s %q", code, text, e.rows())
	}
}

func TestAnApprovalWaitsForItsLockedSheet(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a), step(form.ModeAny, e.b))
	granted, refused, withdrawn := e.send(e.viewer), e.send(e.viewer), e.send(e.viewer)
	rows := e.rows()
	e.lock(e.sheetID())

	e.ok(e.decide(e.a, granted, 1, form.StatusApproved))
	e.want(granted, form.StatusRunning, 2)
	err := e.decide(e.b, granted, 2, form.StatusApproved)
	e.fails(err, form.ErrSheetLocked)
	e.fails(err, pages.ErrLocked)
	e.want(granted, form.StatusRunning, 2)
	r, err := e.app().forms.Request(e.ctx, e.b, granted)
	if err != nil || !r.CanDecide || !r.SheetLocked || r.Steps[1].Approvers[0].Decision != form.DecisionPending {
		t.Fatalf("the open request = %+v %v", r, err)
	}
	for name, want := range map[string]struct {
		u    auth.User
		told bool
	}{"the submitter": {e.viewer, false}, "the form's owner": {e.owner, true}, "an approver who is done": {e.a, false}} {
		if r, err := e.app().forms.Request(e.ctx, want.u, granted); err != nil || r.SheetLocked != want.told {
			t.Errorf("%s is told %v that the sheet is locked, %v", name, r.SheetLocked, err)
		}
	}
	e.screensSayTheSheetIsLocked(granted)
	e.ok(e.decide(e.a, refused, 1, form.StatusRefused))
	_, err = e.app().forms.Withdraw(e.ctx, e.viewer, withdrawn)
	e.ok(err)
	if e.rows() != rows {
		t.Errorf("the locked sheet changed: %q", e.rows())
	}
	due := func() (n int) {
		e.ok(e.db.QueryRow(`SELECT count(*) FROM form_requests WHERE mirror_at <= ?`, time.Now().Unix()).Scan(&n))
		return n
	}
	if n := due(); n != 3 {
		t.Errorf("%d requests wait for the sheet, want 3 that were not tried", n)
	}
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	if n := due(); n != 3 {
		t.Errorf("catching up tried the locked sheet: %d still wait", n)
	}

	e.unlock(e.sheetID())
	waitFor(t, "the states kept for the sheet", func() bool {
		return strings.Contains(e.rows(), "Bị từ chối") && strings.Contains(e.rows(), "Đã rút")
	})
	e.ok(e.decide(e.b, granted, 2, form.StatusApproved))
	waitFor(t, "the approved row", func() bool { return strings.Contains(e.rows(), "Đã duyệt") })
	if r := e.state(granted); r.SheetLocked || strings.Count(e.rows(), "Nguyễn An") != 3 {
		t.Errorf("rows = %q", e.rows())
	}
}

func TestAFileWaitsWithItsFormWhileTheLockLasts(t *testing.T) {
	e := newFileEnv(t)
	e.sent(e.viewer, "dau.pdf", samplePDF)
	for _, page := range []string{e.page.ID, e.sheetID()} {
		id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
		e.lock(page)
		e.age()
		e.sweep()
		if !e.onDisk(id) {
			t.Error("a file chosen before the lock was dropped")
		}
		e.unlock(page)
		if code, out := e.sendFile(e.viewer, id); code != http.StatusCreated {
			t.Errorf("sending it after the lock = %d %v", code, out)
		}
	}
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	e.age()
	e.sweep()
	if e.onDisk(id) {
		t.Error("a file nobody sent stays on an open form")
	}
}

func TestAnAnswerTakenBeforeTheFormWasLockedIsStillFinished(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	id := e.send(e.viewer)
	e.lock(e.page.ID)
	e.fails(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{}), pages.ErrLocked)
	e.ok(e.decide(e.a, id, 1, form.StatusApproved))
	e.want(id, form.StatusApproved, 1)
	waitFor(t, "the approved row", func() bool { return strings.Contains(e.rows(), "Đã duyệt") })
}

func TestQuestionsChangedWhileTheSheetIsLockedReachItLater(t *testing.T) {
	e := newApprovalEnv(t)
	if code, _ := e.post(e.liveTok(e.viewer.ID), e.answers("Nguyễn An", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Fatal(code)
	}
	e.lock(e.sheetID())
	_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "fields", ID: "them", Data: json.RawMessage(`{"at":"a9","type":"text","label":"Câu mới"}`)}}, nil
	})
	e.ok(err)
	e.ok(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: []form.Step{step(form.ModeAny, e.a)}}))
	head := func() bool {
		return slices.ContainsFunc(e.snapshot(e.sheetID()), func(r live.Record) bool { return strings.Contains(string(r.Data), "Câu mới") })
	}
	if head() {
		t.Fatal("the header of a locked sheet changed")
	}
	e.unlock(e.sheetID())
	waitFor(t, "the new column", head)
}

func TestARecurringCardWaitsForTheBoardToBeUnlocked(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	p, err := a.pages.Create(ctx, owner, "Việc", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/tasks@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	seed := []live.Op{set("columns", "todo", `{"at":"a0","title":"Cần làm"}`), set("columns", "done", `{"at":"a1","title":"Xong"}`),
		set("cards", "k1", `{"column":"todo","at":"a0","title":"Họp","due":"2026-12-21","recur":{"every":"weekly","interval":1}}`)}
	if _, err := a.live.Apply(ctx, p.ID, tasks.Kind.Name, live.Author{ID: owner.ID}, seed, nil, tasks.Kind.Limits); err != nil {
		t.Fatal(err)
	}
	cards := func() (n int) {
		_, recs, err := a.live.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			if r.Coll == "cards" {
				n++
			}
		}
		return n
	}
	done := []live.Op{{Op: "patch", Coll: "cards", ID: "k1", Fields: map[string]json.RawMessage{"column": json.RawMessage(`"done"`)}}}
	if _, err := a.live.Apply(ctx, p.ID, tasks.Kind.Name, live.Author{ID: owner.ID}, done, nil, tasks.Kind.Limits); err != nil {
		t.Fatal(err)
	}
	if err := a.pages.Lock(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	recurTasks(ctx, a.liveSrv, a.pages, p.ID, time.Now())
	if n := cards(); n != 1 {
		t.Fatalf("a locked board has %d cards", n)
	}
	if err := a.pages.Unlock(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the next card", func() bool { return cards() == 2 })
	recurTasks(ctx, a.liveSrv, a.pages, p.ID, time.Now())
	if n := cards(); n != 2 {
		t.Errorf("%d cards after unlocking, want one new", n)
	}
}

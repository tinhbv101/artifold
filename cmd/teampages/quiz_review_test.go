package main

import (
	"encoding/json"
	"errors"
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
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const partAnswers = `{"answers":{"m":["Vàng","Đỏ"],"n":3.14,"t":"sông hồng"}}`

func (e quizEnv) guestEditor() auth.User {
	e.t.Helper()
	e.ok(e.app().pages.InviteGuest(e.ctx, e.owner, e.page.ID, "helper@example.net", "edit", time.Now().Add(24*time.Hour)))
	g, err := e.app().store.UpsertUser(e.ctx, "helper@example.net", "", "")
	e.ok(err)
	return g
}

func (e quizEnv) ops(u auth.User, ops ...live.Op) (int, string) {
	e.t.Helper()
	body, err := json.Marshal(map[string]any{"ops": ops})
	e.ok(err)
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://"+contentHost+"/t/"+e.liveTok(u.ID)+"/_live/ops", strings.NewReader(string(body))))
	return w.Code, w.Body.String()
}

func (e quizEnv) apiKey(u auth.User, scope string) string {
	e.t.Helper()
	k, _, err := apikey.NewService(e.db, e.app().store, time.Now).CreateScoped(e.ctx, u.ID, "k", scope)
	e.ok(err)
	return k
}

func (e quizEnv) web(u auth.User) user {
	e.t.Helper()
	sess, err := e.app().store.CreateSession(e.ctx, u.ID)
	e.ok(err)
	return user{e.t, e.app().handler, e.formEnv.key, sess}
}

func (e quizEnv) questions() string {
	b, err := json.Marshal(e.form().Fields)
	e.ok(err)
	return string(b)
}

func TestWhoMayNotReadTheKeyMayNotChangeWhatItDependsOn(t *testing.T) {
	e := newQuizEnv(t)
	guest := e.guestEditor()
	e.key(nil)
	before := e.questions()
	for name, op := range map[string]live.Op{
		"a question":    patched("c", `{"label":"Thủ đô nước nào?"}`),
		"options":       patched("c", `{"options":["Hà Nội","Vinh"]}`),
		"a rename":      patched("c", `{"options":["HN","Huế","Vinh"],"renamed":[["Hà Nội","HN"]]}`),
		"a condition":   patched("m", `{"show":{"if":[{"q":"c","op":"is","v":"Hà Nội"}]}}`),
		"the order":     patched("t", `{"at":"a0"}`),
		"a new page":    question("p", `{"at":"a05","type":"heading","label":"Trang","page":1}`),
		"a new one":     question("z", `{"at":"a05","type":"text","label":"Thêm"}`),
		"a replacement": question("c", `{"at":"a1","type":"choice","label":"Thủ đô?","options":["Hà Nội"]}`),
		"a deletion":    {Op: "delete", Coll: "fields", ID: "m"},
	} {
		if code, body := e.ops(guest, op); code != http.StatusConflict || !strings.Contains(body, "đang chấm điểm") {
			t.Errorf("%s = %d %s", name, code, body)
		}
	}
	if after := e.questions(); after != before {
		t.Fatalf("the questions are now %s", after)
	}
	if code, body := e.ops(guest, live.Op{Op: "patch", Coll: "settings", ID: "form", Fields: map[string]json.RawMessage{"title": json.RawMessage(`"Tên mới"`), "description": json.RawMessage(`"Mô tả"`)}}); code != http.StatusOK || e.form().Settings.Title != "Tên mới" {
		t.Errorf("the title = %d %s", code, body)
	}
	if code, body := e.ops(e.editor, patched("m", `{"label":"Màu của cờ?"}`)); code != http.StatusOK {
		t.Errorf("an editor = %d %s", code, body)
	}
	e.key(func(q *form.Quiz) { q.On = false })
	if code, body := e.ops(guest, patched("m", `{"label":"Màu gì?"}`)); code != http.StatusOK {
		t.Errorf("marking is off: %d %s", code, body)
	}
}

func TestAGuestCannotRestoreOlderQuestionsWhileMarkingIsOn(t *testing.T) {
	e := newQuizEnv(t)
	guest := e.guestEditor()
	list, err := e.app().liveSrv.History(e.ctx, e.owner.ID, e.page.ID)
	e.ok(err)
	if len(list) == 0 {
		t.Fatal("no history")
	}
	old := list[len(list)-1].ID
	e.key(nil)
	before := e.questions()
	if _, err = e.app().liveSrv.Restore(e.ctx, guest.ID, e.page.ID, old); err == nil || !strings.Contains(err.Error(), "đang chấm điểm") || e.questions() != before {
		t.Errorf("a guest restored: %v, questions %s", err, e.questions())
	}
	if _, err = e.app().liveSrv.Restore(e.ctx, e.editor.ID, e.page.ID, old); err != nil || e.questions() == before {
		t.Errorf("an editor could not restore: %v", err)
	}
}

func TestAQuestionBroughtBackFitsTheKeyAgain(t *testing.T) {
	again := question("c", `{"at":"a1","type":"choice","label":"Thủ đô?","options":["Huế","Hà Nội","Vinh"]}`)
	for name, tc := range map[string]struct{ away, back live.Op }{
		"the question":     {live.Op{Op: "delete", Coll: "fields", ID: "c"}, again},
		"the right option": {patched("c", `{"options":["Huế","Vinh"]}`), patched("c", `{"options":["Huế","Vinh","Hà Nội"]}`)},
		"a wrong option":   {patched("c", `{"options":["Hà Nội","Vinh"]}`), again},
		"the type":         {question("c", `{"at":"a1","type":"text","label":"Thủ đô?"}`), again},
	} {
		t.Run(name, func(t *testing.T) {
			e := newQuizEnv(t)
			e.key(nil)
			e.edit(tc.away)
			if st := e.state(); !slices.Equal(st.Stale, []string{"c"}) {
				t.Fatalf("gone: stale = %v", st.Stale)
			}
			if _, own := e.take(e.viewer, partAnswers); own["status"] != "pending" {
				t.Fatalf("own = %v", own)
			}
			e.edit(tc.back)
			st := e.state()
			if len(st.Stale) != 0 || st.Waiting != 1 || st.Changed != 1 {
				t.Fatalf("back: stale %v, %d wait, %d would change", st.Stale, st.Waiting, st.Changed)
			}
			web := e.web(e.editor)
			if w := web.do(http.MethodGet, "/a/"+e.page.ID+"/quiz", nil, ""); !strings.Contains(w.Body.String(), "Chấm lại 1 câu trả lời") {
				t.Error("the page does not offer to mark again")
			}
			if w := web.do(http.MethodGet, "/a/"+e.page.ID+"/quiz/papers", nil, ""); !strings.Contains(w.Body.String(), "bấm “Chấm lại”") {
				t.Error("the waiting answer does not say how it gets marked")
			}
			n, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev)
			e.ok(err)
			if st := e.state(); n != 1 || st.Waiting != 0 || st.Changed != 0 {
				t.Errorf("%d marked, state %+v", n, st)
			}
			e.passed(e.viewer, true)
		})
	}
}

func TestAnotherQuestionUnderTheOldIDDoesNotTakeTheKey(t *testing.T) {
	other := question("c", `{"at":"a1","type":"choice","label":"Không phải thủ đô?","options":["Huế","Hà Nội","Vinh"]}`)
	gone := live.Op{Op: "delete", Coll: "fields", ID: "c"}
	for name, batches := range map[string][][]live.Op{"later": {{gone}, {other}}, "at once": {{gone, other}}} {
		e := newQuizEnv(t)
		e.key(nil)
		for _, ops := range batches {
			e.edit(ops...)
		}
		if st := e.state(); !slices.Equal(st.Stale, []string{"c"}) {
			t.Errorf("%s: stale = %v", name, st.Stale)
		}
		if _, own := e.take(e.viewer, allRight); own["status"] != "pending" {
			t.Errorf("%s: own = %v", name, own)
		}
	}
}

func TestAnOptionGoneTellsNobodyWhetherItWasRight(t *testing.T) {
	for _, renamed := range []bool{false, true} {
		seen := map[string]string{}
		for _, option := range []string{"Huế", "Hà Nội", "Vinh"} {
			e := newQuizEnv(t)
			e.key(func(q *form.Quiz) { q.Reveal = form.RevealScore })
			var left []string
			for _, o := range []string{"Huế", "Hà Nội", "Vinh"} {
				if o != option {
					left = append(left, o)
				} else if renamed {
					left = append(left, "Tên khác")
				}
			}
			options, _ := json.Marshal(left)
			e.edit(patched("c", fmt.Sprintf(`{"options":%s}`, options)))
			_, own := e.take(e.viewer, partAnswers)
			reply, _ := json.Marshal(own)
			_, page := e.result(e.liveTok(e.viewer.ID))
			_, mine := bearerCall(t, e.app(), appHost, "GET", "/api/v1/pages/"+e.page.ID+"/quiz/mine", e.apiKey(e.viewer, apikey.ScopeRead), "")
			seen[option] = string(reply) + page + mine + e.lastRow()[strings.Index(e.lastRow(), "|"):]
		}
		if seen["Huế"] != seen["Hà Nội"] || seen["Vinh"] != seen["Hà Nội"] {
			t.Errorf("renamed %v: %v", renamed, seen)
		}
	}
}

func (e quizEnv) fillSheet(cell string) {
	e.t.Helper()
	n := 0
	ids := func() string { n++; return fmt.Sprint("fill", cell, n) }
	_, err := e.app().liveSrv.EditAsSystem(e.ctx, e.form().Sys.Sheet, sheet.Kind.Name, sheet.MaxWriteOps, func(_ int64, recs []live.Record) ([]live.Op, error) {
		g := sheet.Load(recs)
		return sheet.Expand(g, []sheet.A1Op{{Tab: g.Tabs()[0].Name, Set: cell, Input: "của tôi"}}, ids)
	})
	e.ok(err)
}

func TestMarkingIsTurnedOnAsAWholeOrNotAtAll(t *testing.T) {
	e := newQuizEnv(t)
	e.ok(e.app().forms.Sync(e.ctx, e.page.ID))
	e.fillSheet("GP1")
	e.take2(e.viewer, allRight)
	before := e.form().Sys
	if _, err := e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, fullKey()); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("err = %v", err)
	}
	path := "/a/" + e.page.ID + "/quiz"
	w := e.web(e.editor).form(path, url.Values{"on": {"1"}, "pass": {"75"}, "reveal": {"score"}, "rev": {"0"}, "points_t": {"1"}, "text_t": {"Chữ vừa gõ"}})
	if body := w.Body.String(); w.Code != http.StatusBadRequest || !strings.Contains(body, "không còn chỗ để thêm cột điểm") || !strings.Contains(body, "Chữ vừa gõ") {
		t.Errorf("web = %d %.300s", w.Code, body)
	}
	const small = `{"on":true,"pass":50,"reveal":"pass","tries":0,"rev":0,"questions":[{"id":"t","points":1,"right":["x"]}]}`
	if code, body := bearerCall(t, e.app(), appHost, "PUT", "/api/v1"+strings.Replace(path, "/a/", "/pages/", 1), e.apiKey(e.editor, apikey.ScopeFull), small); code != http.StatusBadRequest || !strings.Contains(body, "không còn chỗ") {
		t.Errorf("API = %d %s", code, body)
	}
	var args map[string]any
	e.ok(json.Unmarshal([]byte(small), &args))
	args["id"] = e.page.ID
	if got := e.mcp(e.editor)("quiz_write", args); !strings.HasPrefix(got, "error") || !strings.Contains(got, "không còn chỗ") {
		t.Errorf("MCP = %s", got)
	}
	if st := e.state(); st.On || st.Rev != 0 || len(st.Items) != 0 {
		t.Errorf("the key was kept: %+v", st)
	}
	if after := e.form().Sys; after.Quiz != 0 || len(after.Cols) != len(before.Cols) {
		t.Errorf("the form changed: %+v", after)
	}
	e.take2(e.viewer, allRight)
}

func TestMarkingCanAlwaysBeTurnedOff(t *testing.T) {
	for name, block := range map[string]func(e quizEnv){
		"the sheet is full": func(e quizEnv) {
			e.fillSheet("GQ1")
			e.edit(question("y", `{"at":"a7","type":"text","label":"Y"}`), question("z", `{"at":"a8","type":"text","label":"Z"}`))
		},
		"the sheet is locked":  func(e quizEnv) { e.ok(e.app().pages.Lock(e.ctx, e.owner, e.form().Sys.Sheet)) },
		"a question is gone":   func(e quizEnv) { e.edit(live.Op{Op: "delete", Coll: "fields", ID: "c"}) },
		"no right option left": func(e quizEnv) { e.edit(patched("c", `{"options":["Có","Không"]}`)) },
	} {
		e := newQuizEnv(t)
		e.key(nil)
		block(e)
		rev := e.state().Rev
		w := e.web(e.editor).form("/a/"+e.page.ID+"/quiz", url.Values{"pass": {"75"}, "reveal": {"score"}, "rev": {fmt.Sprint(rev)}, "points_c": {"1"}, "points_t": {"1"}, "text_t": {"Sông Hồng"}})
		st := e.state()
		if w.Code != http.StatusSeeOther || st.On || len(st.Items) == 0 || e.form().Sys.Quiz != 0 {
			t.Errorf("%s: %d, on %v, %d questions kept, sys %d", name, w.Code, st.On, len(st.Items), e.form().Sys.Quiz)
		}
	}
}

func withID(id, body string) string { return fmt.Sprintf(`{"id":%q,`, id) + body[1:] }

const sendID = "0123456789abcdef0123456789abcdef"

func TestARepeatedAnswerGivesTheFirstResult(t *testing.T) {
	e := newQuizEnv(t)
	bus, told := &events.Bus{}, 0
	bus.Subscribe(func(events.Event) { told++ })
	e.app().liveSrv.OnFormSubmit(formEvents(bus, e.app().forms.Submit))
	e.key(func(q *form.Quiz) { q.Tries, q.Reveal = 1, form.RevealScore })
	send := func(u auth.User, body string) (int, string) {
		code, out := e.post(e.liveTok(u.ID), body, "")
		own, _ := json.Marshal(out["quiz"])
		return code, string(own)
	}
	first, own := send(e.viewer, withID(sendID, halfRight))
	if first != http.StatusCreated {
		t.Fatalf("first = %d %s", first, own)
	}
	again := func(when string) {
		t.Helper()
		if code, got := send(e.viewer, withID(sendID, halfRight)); code != http.StatusOK || got != own {
			t.Errorf("%s: a repeat = %d %s, the first was %s", when, code, got, own)
		}
	}
	again("at once")
	e.settings(`{"closed":1}`)
	again("closed")
	e.settings(`{"closed":null}`)
	e.ok(e.app().pages.Lock(e.ctx, e.owner, e.page.ID))
	again("locked")
	e.ok(e.app().pages.Unlock(e.ctx, e.owner, e.page.ID))
	if code, _ := send(e.viewer, withID(sendID[1:]+"0", halfRight)); code != http.StatusForbidden {
		t.Errorf("another id with no try left = %d", code)
	}
	if code, got := send(e.a, withID(sendID, allRight)); code != http.StatusCreated || !strings.Contains(got, "passed\":true") {
		t.Errorf("someone else with the same id = %d %s", code, got)
	}
	if code, _ := send(e.b, allRight); code != http.StatusCreated {
		t.Errorf("an old client = %d", code)
	}
	if code, _ := send(e.owner, withID("không hợp lệ", allRight)); code != http.StatusBadRequest {
		t.Errorf("a bad id = %d", code)
	}
	if n := strings.Count(e.rows(), "|4|"); n != 3 || told != 3 {
		t.Errorf("%d rows and %d events for 3 answers:\n%s", n, told, e.rows())
	}
}

func TestARepeatedAnswerOfAVisitor(t *testing.T) {
	e := newLeakEnv(t)
	e.quizEnv.key(nil)
	tok := e.publicTok(e.gen)
	send := func(visit, body string) int {
		code, _ := e.post(tok, fmt.Sprintf(`{"visit":%q,`, visit)+withID(sendID, body)[1:], "192.0.2.9")
		return code
	}
	one, two := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for i, want := range []int{201, 200, 201} {
		if code := send([]string{one, one, two}[i], halfRight); code != want {
			t.Errorf("send %d = %d, want %d", i, code, want)
		}
	}
	for range 2 {
		if code, _ := e.post(tok, withID(sendID, halfRight), "192.0.2.10"); code != http.StatusCreated {
			t.Errorf("a visitor without a visit = %d", code)
		}
	}
}

func TestAReadOnlyKeyDoesNotReadTheAnswerKey(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	read, full := e.apiKey(e.editor, apikey.ScopeRead), e.apiKey(e.editor, apikey.ScopeFull)
	base := "/api/v1/pages/" + e.page.ID + "/quiz"
	for _, rest := range []string{"", "/papers", "/papers?done=true"} {
		if code, body := bearerCall(t, e.app(), appHost, "GET", base+rest, read, ""); code != http.StatusForbidden || !strings.Contains(body, "read-only") || !strings.Contains(body, "write access") {
			t.Errorf("read-only GET %s = %d %s", rest, code, body)
		}
		if code, _ := bearerCall(t, e.app(), appHost, "HEAD", base+rest, read, ""); code != http.StatusForbidden {
			t.Errorf("read-only HEAD %s = %d", rest, code)
		}
		if code, body := bearerCall(t, e.app(), appHost, "GET", base+rest, full, ""); code != http.StatusOK {
			t.Errorf("full GET %s = %d %s", rest, code, body)
		}
	}
	if code, body := bearerCall(t, e.app(), appHost, "GET", base+"/mine", read, ""); code != http.StatusOK {
		t.Errorf("mine = %d %s", code, body)
	}
	quiz := e.mcpWith(e.editor, apikey.ScopeRead)
	for _, what := range []string{"", "key", "waiting", "done"} {
		if got := quiz("quiz_read", map[string]any{"id": e.page.ID, "what": what}); !strings.HasPrefix(got, "error") || !strings.Contains(got, "read-only") || strings.Contains(got, "Hà Nội") {
			t.Errorf("read-only MCP %q = %s", what, got)
		}
	}
	if got := quiz("quiz_read", map[string]any{"id": e.page.ID, "what": "mine"}); strings.HasPrefix(got, "error") {
		t.Errorf("mine over MCP = %s", got)
	}
}

func TestTwoRenamesOfOneOptionAtOnce(t *testing.T) {
	rename := func(from, to string) map[string]any {
		return map[string]any{"update_field": map[string]any{"id": "c", "rename_option": map[string]any{"from": from, "to": to}}}
	}
	e := newQuizEnv(t)
	e.key(nil)
	if got := e.mcp(e.editor)("form_write", map[string]any{"id": e.page.ID, "ops": []any{rename("Hà Nội", "HN"), rename("HN", "Thủ đô Hà Nội")}}); strings.HasPrefix(got, "error") {
		t.Fatal(got)
	}
	if st := e.state(); len(st.Stale) != 0 || !slices.Equal(st.Items[0].Right, []string{"Thủ đô Hà Nội"}) {
		t.Errorf("stale %v, right %v", st.Stale, st.Items[0].Right)
	}
	e.edit(patched("c", `{"options":["Hà Nội","Huế","TP Vinh"],"renamed":[["Huế","Hà Nội"],["Thủ đô Hà Nội","Huế"],["Vinh","V"],["V","TP Vinh"]]}`))
	if st := e.state(); len(st.Stale) != 1 {
		t.Errorf("options that swap names: stale %v, right %v", st.Stale, st.Items[0].Right)
	}
}

func TestMarkingThatIsOffReadsNoAnswersAndForgetsNoChange(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.take(e.viewer, threeOf4)
	st := e.key(func(q *form.Quiz) { q.On, q.Pass = false, 100 })
	if st.Changed != 0 {
		t.Errorf("off: %d would change", st.Changed)
	}
	if st = e.key(func(q *form.Quiz) { q.Pass = 100 }); st.Changed != 1 {
		t.Errorf("on again: %d would change", st.Changed)
	}
}

func TestAFailureWhileMarkingIsTurnedOnLeavesNothingBehind(t *testing.T) {
	e := newQuizEnv(t)
	e.ok(e.app().forms.Sync(e.ctx, e.page.ID))
	before := e.rows()
	_, err := e.db.Exec(`CREATE TRIGGER broken BEFORE UPDATE ON live_records WHEN NEW.coll = 'sys' BEGIN SELECT RAISE(ABORT, 'broken'); END`)
	e.ok(err)
	if _, err := e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, fullKey()); err == nil {
		t.Fatal("saved")
	}
	if st := e.state(); st.On || st.Rev != 0 || e.form().Sys.Quiz != 0 || e.rows() != before {
		t.Errorf("state %+v, sheet\n%s", st, e.rows())
	}
	_, err = e.db.Exec(`DROP TRIGGER broken`)
	e.ok(err)
	if st := e.key(nil); !st.On || !strings.Contains(e.rows(), "Điểm tối đa") {
		t.Errorf("state %+v, sheet\n%s", st, e.rows())
	}
}

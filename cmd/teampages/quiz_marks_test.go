package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/live"
	"teampages/internal/live/form"
)

func (e quizEnv) again() int {
	e.t.Helper()
	n, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, e.state().Rev)
	e.ok(err)
	return n
}

func (e quizEnv) byHand(id string, points int) {
	e.t.Helper()
	list, _, err := e.app().forms.Papers(e.ctx, e.editor, e.page.ID, e.state().Waiting == 0)
	e.ok(err)
	if len(list) != 1 {
		e.t.Fatalf("papers = %+v", list)
	}
	e.ok(e.app().forms.MarkPaper(e.ctx, e.editor, e.page.ID, list[0].ID, list[0].Rev, map[string]int{id: points}))
}

func (e quizEnv) scored(when, want string) {
	e.t.Helper()
	own, err := e.app().forms.OwnResult(e.ctx, e.viewer.ID, e.page.ID)
	e.ok(err)
	got := own.Status
	if own.Score != nil {
		got = fmt.Sprintf("%s %d/%d", own.Status, *own.Score, *own.Max)
	}
	if got != want {
		e.t.Errorf("%s: %s, want %s", when, got, want)
	}
}

func TestPointsGivenByHandOutliveEveryChangeOfTheMaximum(t *testing.T) {
	e := newQuizEnv(t)
	e.edit(question("l", `{"at":"a5","type":"longtext","label":"Kể lại"}`))
	worth := func(points int) {
		e.t.Helper()
		e.key(func(q *form.Quiz) {
			if points > 0 {
				q.Items = append(q.Items, form.QuizItem{ID: "l", Points: points})
			}
		})
		e.again()
	}
	worth(5)
	e.take(e.viewer, strings.Replace(allRight, `"c":`, `"l":"Ngày xưa","c":`, 1))
	e.byHand("l", 5)
	e.scored("marked", "passed 9/9")
	worth(3)
	e.scored("3 points", "passed 7/7")
	if got := e.lastRow(); !strings.HasSuffix(got, "|7|7|Đạt|") {
		t.Errorf("row = %q", got)
	}
	e.byHand("l", 3)
	worth(4)
	e.scored("4 points", "passed 8/8")
	worth(0)
	e.scored("not marked", "passed 4/4")
	if list, _, err := e.app().forms.Papers(e.ctx, e.editor, e.page.ID, true); err != nil || len(list) != 0 {
		t.Errorf("nothing is marked by hand now: %+v %v", list, err)
	}
	worth(5)
	e.scored("5 points again", "passed 9/9")
	e.byHand("l", 2)
	worth(3)
	worth(5)
	e.scored("2 typed instead", "failed 6/9")
}

func TestAnAutomaticMarkNeverReplacesOneGivenByHand(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.edit(patched("c", `{"options":["Huế","Hà Nội"]}`))
	e.edit(patched("c", `{"options":["Huế","Hà Nội","Vinh"]}`))
	e.edit(patched("n", `{"label":"Pi?"}`))
	e.take(e.viewer, strings.Replace(allRight, "Hà Nội", "Vinh", 1))
	e.edit(patched("c", `{"options":["Huế","Hà Nội"]}`))
	e.key(func(q *form.Quiz) { q.Items[0].Points = 2 })
	_, err := e.db.Exec(`UPDATE form_quiz_results SET status = 'pending', marks = json_remove(marks, '$[0].got')`)
	e.ok(err)
	e.byHand("c", 1)
	e.edit(patched("c", `{"options":["Huế","Hà Nội","Vinh"]}`))
	e.key(func(q *form.Quiz) { q.Items[0].Points = 2 })
	e.again()
	e.scored("the option is back", "passed 4/5")
}

func TestTheMarkingPageNamesTheQuestionsBehindConditions(t *testing.T) {
	e := newQuizEnv(t)
	web := e.web(e.editor)
	page := func() string { return web.do(http.MethodGet, "/a/"+e.page.ID+"/quiz", nil, "").Body.String() }
	if strings.Contains(page(), "chỉ hiện khi đủ điều kiện") {
		t.Error("no question has a condition")
	}
	e.edit(question("d", `{"at":"a0","type":"date","label":"Ngày"}`),
		patched("n", `{"show":{"if":[{"q":"c","op":"is","v":"Huế"}]}}`), patched("t", `{"show":{"if":[{"q":"c","op":"is","v":"Huế"}]}}`))
	if body := page(); !strings.Contains(body, "chỉ hiện khi đủ điều kiện") || !strings.Contains(body, "<li>3. Số pi?</li>") || !strings.Contains(body, "<li>4. Tên sông?</li>") || strings.Contains(body, "<li>1. ") {
		t.Errorf("before marking is on: %s", body)
	}
	const want = `"conditional":["3. Số pi?","4. Tên sông?"]`
	if _, body := bearerCall(t, e.app(), appHost, "GET", "/api/v1/pages/"+e.page.ID+"/quiz", e.apiKey(e.editor, apikey.ScopeFull), ""); !strings.Contains(body, want) {
		t.Errorf("API = %s", body)
	}
	if got := e.mcp(e.editor)("quiz_read", map[string]any{"id": e.page.ID}); !strings.Contains(got, want) {
		t.Errorf("MCP = %s", got)
	}
	if st := e.key(nil); !st.On {
		t.Error("it is a notice, not a refusal")
	}
	if !strings.Contains(page(), "<li>3. Số pi?</li>") {
		t.Error("nothing is said once marking is on")
	}
}

func TestAnIDIsNotTakenForOtherAnswers(t *testing.T) {
	e := newQuizEnv(t)
	e.key(func(q *form.Quiz) { q.Tries = 3 })
	send := func(body string) (int, map[string]any) {
		return e.post(e.liveTok(e.viewer.ID), withID(sendID, body), "")
	}
	if code, out := send(halfRight); code != http.StatusCreated {
		t.Fatalf("first = %d %v", code, out)
	}
	if code, out := send(allRight); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "câu trả lời khác") || out["quiz"] != nil {
		t.Errorf("other answers = %d %v", code, out)
	}
	e.edit(live.Op{Op: "patch", Coll: "fields", ID: "c", Fields: map[string]json.RawMessage{"options": json.RawMessage(`["Huế","HN","Vinh"]`), "renamed": json.RawMessage(`[["Hà Nội","HN"]]`)}})
	if code, out := send(halfRight); code != http.StatusOK {
		t.Errorf("the same answers after a rename = %d %v", code, out)
	}
	if n := strings.Count(e.rows(), "viewer@"); n != 1 {
		t.Errorf("%d rows", n)
	}
}

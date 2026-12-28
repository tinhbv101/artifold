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
	"sync"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/pages"
)

type quizEnv struct {
	approvalEnv
	editor auth.User
}

func question(id, data string) live.Op {
	return live.Op{Op: "set", Coll: "fields", ID: id, Data: json.RawMessage(data)}
}

func patched(id, fields string) live.Op {
	o := live.Op{Op: "patch", Coll: "fields", ID: id}
	if err := json.Unmarshal([]byte(fields), &o.Fields); err != nil {
		panic(err)
	}
	return o
}

func newQuizEnv(t *testing.T) quizEnv {
	t.Helper()
	e := quizEnv{approvalEnv: newApprovalEnv(t)}
	e.editor = e.member("editor@example.com")
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, e.editor.Email, pages.RoleEdit))
	ops := []live.Op{
		question("c", `{"at":"a1","type":"choice","label":"Thủ đô?","options":["Huế","Hà Nội","Vinh"]}`),
		question("m", `{"at":"a2","type":"multi","label":"Màu cờ?","options":["Đỏ","Vàng","Xanh, tím"]}`),
		question("n", `{"at":"a3","type":"number","label":"Số pi?"}`),
		question("t", `{"at":"a4","type":"text","label":"Tên sông?"}`),
	}
	for _, f := range e.form().Fields {
		ops = append(ops, live.Op{Op: "delete", Coll: "fields", ID: f.ID})
	}
	e.edit(ops...)
	return e
}

func (e quizEnv) edit(ops ...live.Op) {
	e.t.Helper()
	e.ok(e.tryEdit(ops...))
}

func (e quizEnv) tryEdit(ops ...live.Op) error {
	_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, len(ops), func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	return err
}

func pi() *float64 { n := 3.14; return &n }

func fullKey() form.Quiz {
	return form.Quiz{On: true, Pass: 75, Reveal: form.RevealScore, Items: []form.QuizItem{
		{ID: "c", Points: 1, Right: []string{"Hà Nội"}}, {ID: "m", Points: 1, Right: []string{"Đỏ", "Vàng"}},
		{ID: "n", Points: 1, Number: pi(), Tolerance: 0.01}, {ID: "t", Points: 1, Right: []string{"Sông Hồng"}}}}
}

func (e quizEnv) key(change func(q *form.Quiz)) form.QuizState {
	e.t.Helper()
	st, err := e.app().forms.Quiz(e.ctx, e.editor, e.page.ID)
	e.ok(err)
	q := fullKey()
	if change != nil {
		change(&q)
	}
	q.Rev = st.Rev
	st, err = e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, q)
	e.ok(err)
	return st
}

func (e quizEnv) state() form.QuizState {
	e.t.Helper()
	st, err := e.app().forms.Quiz(e.ctx, e.editor, e.page.ID)
	e.ok(err)
	return st
}

const (
	allRight  = `{"answers":{"c":"Hà Nội","m":["Vàng","Đỏ"],"n":3.15,"t":" sông  HỒNG"}}`
	threeOf4  = `{"answers":{"c":"Hà Nội","m":["Vàng","Đỏ"],"n":3.15,"t":"sông Đà"}}`
	halfRight = `{"answers":{"c":"Hà Nội","m":["Vàng"],"n":3.15,"t":"sông Đà"}}`
)

func (e quizEnv) take(u auth.User, body string) (int, map[string]any) {
	e.t.Helper()
	code, out := e.post(e.liveTok(u.ID), body, "")
	own, _ := out["quiz"].(map[string]any)
	if code == http.StatusCreated && own == nil {
		e.t.Fatalf("no result in %v", out)
	}
	if code != http.StatusCreated {
		own = out
	}
	return code, own
}

func (e quizEnv) passed(u auth.User, want bool) {
	e.t.Helper()
	if ok, err := e.app().forms.PassedQuiz(e.ctx, u.ID, e.page.ID); err != nil || ok != want {
		e.t.Errorf("%s passed = %v %v, want %v", u.Email, ok, err, want)
	}
}

func (e quizEnv) lastRow() string {
	e.t.Helper()
	rows := strings.Split(e.rows(), "\n")
	return rows[len(rows)-1]
}

func TestQuizMarksInTheSheetAndTellsThePersonWhatTheSettingSays(t *testing.T) {
	e := newQuizEnv(t)
	for reveal, want := range map[string]string{
		form.RevealPass:  `{"on":true,"passed":true,"status":"passed"}`,
		form.RevealScore: `{"max":4,"on":true,"passed":true,"score":3,"status":"passed"}`,
	} {
		e.key(func(q *form.Quiz) { q.Reveal = reveal })
		_, own := e.take(e.viewer, threeOf4)
		if got, _ := json.Marshal(own); string(got) != want {
			t.Errorf("%s: %s, want %s", reveal, got, want)
		}
		if got := e.lastRow(); !strings.HasSuffix(got, "|3|4|Đạt|") {
			t.Errorf("row = %q", got)
		}
	}
	e.passed(e.viewer, true)
	e.take(e.a, halfRight)
	e.passed(e.a, false)
	if got := e.lastRow(); !strings.HasSuffix(got, "|2|4|Không đạt|") {
		t.Errorf("row = %q", got)
	}
}

func TestQuizTriesAreNeverExceeded(t *testing.T) {
	e := newQuizEnv(t)
	e.key(func(q *form.Quiz) { q.Tries = 2 })
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Go(func() { codes[i], _ = e.post(e.liveTok(e.viewer.ID), halfRight, "") })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{201, 201, 403, 403, 403, 403}) {
		t.Errorf("codes = %v", codes)
	}
	if n := strings.Count(e.rows(), "Không đạt"); n != 2 {
		t.Errorf("%d rows in the sheet", n)
	}
	if code, own := e.take(e.a, allRight); code != 201 || own["left"] != 1.0 || own["tries"] != 2.0 {
		t.Errorf("another person = %d %v", code, own)
	}
}

func TestQuizWhoMayAnswer(t *testing.T) {
	e := newQuizEnv(t)
	_, err := e.app().pages.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	e.ok(err)
	gen, err := e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	e.settings(`{"public":1}`)
	st := e.state()
	limited := fullKey()
	limited.Tries = 1
	limited.Rev = st.Rev
	_, err = e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, limited)
	e.fails(err, pages.ErrInvalid)
	e.key(nil)
	code, out := e.post(e.publicTok(gen), allRight, "203.0.113.7")
	own, _ := out["quiz"].(map[string]any)
	if code != 201 || own["status"] != "passed" || own["left"] != nil {
		t.Errorf("a visitor = %d %v", code, out)
	}
	if code, out := e.post(e.formEnv.liveTok(e.viewer.ID), allRight, ""); code != 403 {
		t.Errorf("a page with its own script = %d %v", code, out)
	}
	e.settings(`{"public":null}`)
	e.key(func(q *form.Quiz) { q.Tries = 1 })
	_, err = e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "settings", ID: "form", Fields: map[string]json.RawMessage{"public": json.RawMessage("1")}}}, nil
	})
	var refused *live.RefusedError
	if !errors.As(err, &refused) {
		t.Errorf("a form with a limit on tries was opened to the public: %v", err)
	}
	e.fails(e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: []form.Step{step(form.ModeAny, e.a)}}), pages.ErrInvalid)
	e.key(func(q *form.Quiz) { q.On = false })
	e.flow(false, step(form.ModeAny, e.a))
	q := fullKey()
	q.Rev = e.state().Rev
	_, err = e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, q)
	e.fails(err, pages.ErrInvalid)
}

func TestQuizKeyIsForEditorsOnly(t *testing.T) {
	e := newQuizEnv(t)
	st := e.key(nil)
	stranger := mustUser(t, e.app(), "stranger@example.com")
	for u, want := range map[*auth.User]error{&e.viewer: pages.ErrForbidden, &stranger: pages.ErrNotFound} {
		_, err := e.app().forms.Quiz(e.ctx, *u, e.page.ID)
		e.fails(err, want)
		_, err = e.app().forms.SaveQuiz(e.ctx, *u, e.page.ID, st.Quiz)
		e.fails(err, want)
		_, _, err = e.app().forms.Papers(e.ctx, *u, e.page.ID, false)
		e.fails(err, want)
		e.fails(e.app().forms.MarkPaper(e.ctx, *u, e.page.ID, 1, 1, map[string]int{"c": 1}), want)
		_, err = e.app().forms.MarkAgain(e.ctx, *u, e.page.ID, st.Rev)
		e.fails(err, want)
	}
	_, err := e.app().forms.OwnResult(e.ctx, stranger.ID, e.page.ID)
	e.fails(err, pages.ErrNotFound)
	old := st.Quiz
	e.key(func(q *form.Quiz) { q.Pass = 50 })
	_, err = e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, old)
	e.fails(err, form.ErrQuizChanged)
}

func TestQuizKeyFollowsARenamedOption(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.take(e.viewer, allRight)
	e.edit(patched("c", `{"options":["Huế","Thủ đô Hà Nội","Vinh"],"renamed":[["Hà Nội","Thủ đô Hà Nội"]]}`),
		patched("m", `{"options":["Đỏ tươi","Vàng","Xanh, tím"],"renamed":[["Đỏ","Đỏ tươi"]]}`),
		patched("m", `{"options":["Đỏ tươi","Vàng sao","Xanh, tím"],"renamed":[["Vàng","Vàng sao"]]}`),
		patched("t", `{"label":"Tên con sông?"}`))
	st := e.state()
	if len(st.Stale) != 0 || st.Items[0].Right[0] != "Thủ đô Hà Nội" || !slices.Equal(st.Items[1].Right, []string{"Vàng sao", "Đỏ tươi"}) && !slices.Equal(st.Items[1].Right, []string{"Đỏ tươi", "Vàng sao"}) {
		t.Fatalf("key = %+v", st)
	}
	for _, r := range e.snapshot(e.page.ID) {
		if strings.Contains(string(r.Data), "renamed") {
			t.Errorf("the hint was stored: %s", r.Data)
		}
	}
	if _, own := e.take(e.a, `{"answers":{"c":"Thủ đô Hà Nội","m":["Vàng sao","Đỏ tươi"],"n":3.14,"t":"sông hồng"}}`); own["score"] != 4.0 {
		t.Errorf("own = %v", own)
	}
	if st := e.key(func(q *form.Quiz) {
		q.Items[0].Right, q.Items[1].Right = []string{"Thủ đô Hà Nội"}, []string{"Đỏ tươi", "Vàng sao"}
		q.Items[0].Points = 2
	}); st.Changed != 2 {
		t.Errorf("%d results would change, want 2", st.Changed)
	}
	n, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, e.state().Rev)
	e.ok(err)
	if n != 2 || strings.Count(e.rows(), "|5|5|Đạt|") != 2 || e.state().Changed != 0 {
		t.Errorf("%d changed, rows\n%s", n, e.rows())
	}
}

func TestAStaleKeyNeverMarksWrongly(t *testing.T) {
	for name, ops := range map[string][]live.Op{
		"an old tab renames without saying so": {patched("c", `{"options":["Huế","HN","Vinh"]}`)},
		"the option is deleted":                {patched("c", `{"options":["Huế","Vinh"]}`)},
		"deleted, and another takes its name": {patched("c", `{"options":["Huế","Vinh"]}`),
			patched("c", `{"options":["Hà Nội","Vinh"],"renamed":[["Huế","Hà Nội"]]}`)},
		"a rename to nothing there":  {patched("c", `{"options":["Huế","HN","Vinh"],"renamed":[["Hà Nội","khác"]]}`)},
		"a hint that is no list":     {patched("c", `{"options":["Huế","HN","Vinh"],"renamed":"Hà Nội"}`)},
		"the type of question":       {question("c", `{"at":"a1","type":"text","label":"Thủ đô?"}`)},
		"the question is deleted":    {{Op: "delete", Coll: "fields", ID: "c"}},
		"the question is replaced":   {question("c", `{"at":"a1","type":"choice","label":"Khác?","options":["Có","Không"]}`)},
		"a restore of older options": {question("c", `{"at":"a1","type":"choice","label":"Thủ đô?","options":["Huế","Vinh"]}`)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newQuizEnv(t)
			e.key(nil)
			e.edit(ops...)
			if st := e.state(); len(st.Stale) != 1 {
				t.Fatalf("stale = %v", st.Stale)
			}
			_, own := e.take(e.viewer, `{"answers":{"m":["Vàng","Đỏ"],"t":"sông hồng"}}`)
			if own["status"] != "pending" || own["score"] != nil {
				t.Errorf("own = %v", own)
			}
			e.passed(e.viewer, false)
			if got := e.lastRow(); !strings.HasSuffix(got, "|4|Chờ chấm|") {
				t.Errorf("row = %q", got)
			}
			_, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, e.state().Rev)
			e.fails(err, pages.ErrInvalid)
		})
	}
}

func TestARepairedKeyMarksWhatWaited(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.edit(live.Op{Op: "delete", Coll: "fields", ID: "c"})
	waitFor(t, "the notice", func() bool { return e.notes(e.editor, "automation") == 1 })
	if e.notes(e.owner, "automation") != 1 || e.notes(e.viewer, "automation") != 0 {
		t.Error("the wrong people were told")
	}
	e.edit(patched("t", `{"label":"Sông nào?"}`))
	e.take(e.viewer, `{"answers":{"m":["Vàng","Đỏ"],"n":3.14,"t":"sông hồng"}}`)
	st := e.key(func(q *form.Quiz) { q.Items = q.Items[1:] })
	if st.Waiting != 1 || st.Changed != 1 || len(st.Stale) != 0 {
		t.Fatalf("state = %+v", st)
	}
	_, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev-1)
	e.fails(err, form.ErrQuizChanged)
	_, err = e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev)
	e.ok(err)
	e.passed(e.viewer, true)
	if got := e.lastRow(); !strings.HasSuffix(got, "|3|3|Đạt|") {
		t.Errorf("row = %q", got)
	}
	if e.notes(e.editor, "automation") != 1 {
		t.Error("told twice")
	}
}

func TestLongTextIsMarkedByHand(t *testing.T) {
	e := newQuizEnv(t)
	e.edit(question("l", `{"at":"a5","type":"longtext","label":"Kể lại"}`))
	e.key(func(q *form.Quiz) { q.Items = append(q.Items, form.QuizItem{ID: "l", Points: 4}) })
	if _, own := e.take(e.viewer, strings.Replace(allRight, `"c":`, `"l":"Ngày xưa","c":`, 1)); own["status"] != "pending" {
		t.Fatalf("own = %v", own)
	}
	list, more, err := e.app().forms.Papers(e.ctx, e.editor, e.page.ID, false)
	e.ok(err)
	if len(list) != 1 || more || len(list[0].Items) != 1 || list[0].Items[0].Answer != "Ngày xưa" || list[0].Name != "" {
		t.Fatalf("papers = %+v", list)
	}
	if owned, _, err := e.app().forms.Papers(e.ctx, e.owner, e.page.ID, false); err != nil || owned[0].Name == "" {
		t.Errorf("the owner of the sheet sees no name: %+v %v", owned, err)
	}
	p := list[0]
	mark := func(rev int64, points map[string]int) error {
		return e.app().forms.MarkPaper(e.ctx, e.editor, e.page.ID, p.ID, rev, points)
	}
	e.fails(mark(p.Rev, map[string]int{"l": 5}), pages.ErrInvalid)
	e.fails(mark(p.Rev, map[string]int{"l": -1}), pages.ErrInvalid)
	e.fails(mark(p.Rev, map[string]int{"c": 1}), pages.ErrInvalid)
	e.ok(mark(p.Rev, map[string]int{"l": 1}))
	e.fails(mark(p.Rev, map[string]int{"l": 2}), form.ErrQuizChanged)
	e.passed(e.viewer, false)
	if got := e.lastRow(); !strings.HasSuffix(got, "|5|8|Không đạt|") {
		t.Errorf("row = %q", got)
	}
	done, _, err := e.app().forms.Papers(e.ctx, e.editor, e.page.ID, true)
	e.ok(err)
	if len(done) != 1 || *done[0].Items[0].Got != 1 {
		t.Fatalf("done = %+v", done)
	}
	e.ok(mark(done[0].Rev, map[string]int{"l": 2}))
	e.passed(e.viewer, true)
	own, err := e.app().forms.OwnResult(e.ctx, e.viewer.ID, e.page.ID)
	e.ok(err)
	if own.Status != "passed" || *own.Score != 6 || *own.Max != 8 {
		t.Errorf("own = %+v", own)
	}
}

func TestQuizColumnsStayWhereTheyAre(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	before := e.form().Sys.Cols
	e.edit(question("z", `{"at":"a9","type":"text","label":"Câu mới"}`))
	e.ok(e.app().forms.Sync(e.ctx, e.page.ID))
	e.key(func(q *form.Quiz) { q.On = false })
	e.take2(e.viewer, `{"answers":{"z":"sau cùng"}}`)
	after := e.form().Sys.Cols
	for k, id := range before {
		if after[k] != id {
			t.Errorf("column %s moved from %s to %s", k, id, after[k])
		}
	}
	if after["z"] == "" || before[form.ScoreKey] == "" || before[form.MaxKey] == "" || before[form.ResultKey] == "" {
		t.Errorf("columns = %v", after)
	}
	head := strings.Split(e.rows(), "\n")[0]
	if !strings.HasSuffix(head, "Điểm|Điểm tối đa|Kết quả|Câu mới|") {
		t.Errorf("header = %q", head)
	}
}

func (e quizEnv) take2(u auth.User, body string) {
	e.t.Helper()
	if code, out := e.post(e.liveTok(u.ID), body, ""); code != http.StatusCreated || out["quiz"] != nil {
		e.t.Fatalf("a form that does not mark = %d %v", code, out)
	}
}

func TestMarkingManyAnswersAgain(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.take(e.viewer, threeOf4)
	const many = 700
	_, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev, sheet_row)
		SELECT form_id, user_id, created_at, given, marks, status, score, max, key_rev, sheet_row FROM form_quiz_results, n`, many)
	e.ok(err)
	st := e.key(func(q *form.Quiz) { q.Pass = 100 })
	if st.Changed != many+1 {
		t.Fatalf("%d would change", st.Changed)
	}
	n, err := e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev)
	e.ok(err)
	var left int
	e.ok(e.db.QueryRow(`SELECT count(*) FROM form_quiz_results WHERE mirror_at IS NOT NULL OR status <> 'failed'`).Scan(&left))
	if n != many+1 || left != 0 || !strings.HasSuffix(e.lastRow(), "|3|4|Không đạt|") {
		t.Errorf("changed %d, %d left, row %q", n, left, e.lastRow())
	}
}

func TestQuizOnALockedFormOrSheet(t *testing.T) {
	e := newQuizEnv(t)
	st := e.key(nil)
	e.take(e.viewer, threeOf4)
	for _, id := range []string{e.page.ID, e.form().Sys.Sheet} {
		e.ok(e.app().pages.Lock(e.ctx, e.owner, id))
		_, err := e.app().forms.SaveQuiz(e.ctx, e.editor, e.page.ID, st.Quiz)
		e.fails(err, pages.ErrLocked)
		_, err = e.app().forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev)
		e.fails(err, pages.ErrLocked)
		e.fails(e.app().forms.MarkPaper(e.ctx, e.editor, e.page.ID, 1, 1, map[string]int{"c": 1}), pages.ErrLocked)
		if code, _ := e.take(e.a, allRight); code != 403 {
			t.Errorf("answer on a locked page = %d", code)
		}
		e.ok(e.app().pages.Unlock(e.ctx, e.owner, id))
	}
	var n int
	e.ok(e.db.QueryRow(`SELECT count(*) FROM form_quiz_results`).Scan(&n))
	if n != 1 {
		t.Errorf("%d results", n)
	}
}

func TestAResultTheSheetMissedIsWrittenLater(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.take(e.viewer, threeOf4)
	sent := `[{"id":"t","label":"x","type":"text","value":"muộn"}]`
	_, err := e.db.Exec(`INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev, sent, mirror_at)
		SELECT form_id, user_id, created_at, given, marks, status, score, max, key_rev, ?, 1 FROM form_quiz_results`, sent)
	e.ok(err)
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	e.ok(e.app().forms.CatchUp(e.ctx, false))
	if n := strings.Count(e.rows(), "muộn|3|4|Đạt|"); n != 1 {
		t.Errorf("written %d times:\n%s", n, e.rows())
	}
}

func TestACopyTakesTheKeyOnlyForEditors(t *testing.T) {
	e := newQuizEnv(t)
	e.key(nil)
	e.take(e.viewer, allRight)
	for u, want := range map[*auth.User]int{&e.editor: 4, &e.viewer: 0} {
		p, err := e.app().pages.Copy(e.ctx, *u, e.page.ID, pages.CopyInput{Title: "Bản sao"})
		e.ok(err)
		st, err := e.app().forms.Quiz(e.ctx, *u, p.ID)
		e.ok(err)
		if len(st.Items) != want || st.On != (want > 0) || len(st.Stale) != 0 || st.Waiting+st.Changed != 0 {
			t.Errorf("the copy of %s = %+v", u.Email, st)
		}
		if f := form.Load(e.snapshot(p.ID)); (f.Sys.Quiz == 1) != (want > 0) {
			t.Errorf("sys of the copy = %+v", f.Sys)
		}
		e.passed(e.viewer, true)
		if ok, _ := e.app().forms.PassedQuiz(e.ctx, e.viewer.ID, p.ID); ok {
			t.Error("a result went along")
		}
	}
}

func (e quizEnv) result(tok string) (int, string) {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+contentHost+"/t/"+tok+"/_live/form-result", nil))
	return w.Code, w.Body.String()
}

func TestThePageReadsOnesOwnResultOnly(t *testing.T) {
	e := newQuizEnv(t)
	e.key(func(q *form.Quiz) { q.Tries, q.Reveal = 2, form.RevealAnswers })
	see := func(u auth.User, want string) {
		t.Helper()
		if code, body := e.result(e.liveTok(u.ID)); code != http.StatusOK || strings.TrimSpace(body) != want {
			t.Errorf("%s sees %d %s\nwant %s", u.Email, code, body, want)
		}
	}
	see(e.viewer, `{"on":true,"passed":false,"tries":2,"left":2}`)
	e.take(e.viewer, halfRight)
	see(e.viewer, `{"on":true,"status":"failed","passed":false,"score":2,"max":4,"tries":2,"left":1}`)
	see(e.a, `{"on":true,"passed":false,"tries":2,"left":2}`)
	e.take(e.viewer, halfRight)
	if _, body := e.result(e.liveTok(e.viewer.ID)); !strings.Contains(body, `"right":["Sông Hồng"]`) || !strings.Contains(body, `"yours":"sông Đà"`) {
		t.Errorf("no try is left and the right answers are missing: %s", body)
	}
	e.take(e.a, halfRight)
	if _, body := e.result(e.liveTok(e.a.ID)); strings.Contains(body, "right") {
		t.Errorf("a try is left: %s", body)
	}
	e.settings(`{"closed":1}`)
	if _, body := e.result(e.liveTok(e.a.ID)); !strings.Contains(body, `"right"`) {
		t.Errorf("the form is closed: %s", body)
	}
	if _, body := e.result(e.liveTok(e.b.ID)); strings.Contains(body, "right") {
		t.Errorf("who sent nothing sees %s", body)
	}
	stranger := mustUser(t, e.app(), "stranger@example.com")
	_, err := e.app().pages.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	e.ok(err)
	gen, err := e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	for name, tok := range map[string]string{"a stranger": e.liveTok(stranger.ID), "the public": e.publicTok(gen), "a scripted page": e.formEnv.liveTok(e.viewer.ID)} {
		if code, body := e.result(tok); code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("%s = %d %s", name, code, body)
		}
	}
}

func TestQuizOverHTTP(t *testing.T) {
	e := newQuizEnv(t)
	sess, err := e.app().store.CreateSession(e.ctx, e.editor.ID)
	e.ok(err)
	web := user{t, e.app().handler, e.formEnv.key, sess}
	key := func(u auth.User) string {
		k, _, err := apikey.NewService(e.db, e.app().store, time.Now).CreateScoped(e.ctx, u.ID, "k", apikey.ScopeFull)
		e.ok(err)
		return k
	}
	path := "/a/" + e.page.ID + "/quiz"
	posted := func() url.Values {
		return url.Values{"on": {"1"}, "pass": {"75"}, "tries": {""}, "reveal": {"score"}, "rev": {fmt.Sprint(e.state().Rev)}, "points_c": {"1"}, "right_c": {"Hà Nội"},
			"points_m": {"1"}, "right_m": {"Đỏ", "Vàng"}, "points_n": {"1"}, "number_n": {"3.14"}, "tolerance_n": {"0.01"}, "points_t": {"1"}, "text_t": {"Sông Hồng\r\nHồng Hà"}}
	}
	if w := web.form(path, posted()); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	st := e.state()
	if !st.On || len(st.Items) != 4 || !slices.Equal(st.Items[3].Right, []string{"Sông Hồng", "Hồng Hà"}) || *st.Items[2].Number != 3.14 {
		t.Fatalf("saved %+v", st)
	}
	for name, change := range map[string]func(url.Values){
		"no points": func(v url.Values) {
			for _, id := range []string{"c", "m", "n", "t"} {
				v.Del("points_" + id)
			}
		},
		"no right option":    func(v url.Values) { v.Del("right_c") },
		"pass over 100":      func(v url.Values) { v.Set("pass", "101") },
		"words for points":   func(v url.Values) { v.Set("points_c", "x") },
		"negative tolerance": func(v url.Values) { v.Set("tolerance_n", "-1") },
		"answers, no limit":  func(v url.Values) { v.Set("reveal", "answers") },
	} {
		v := posted()
		v.Set("text_t", "Chữ vừa gõ")
		change(v)
		if w := web.form(path, v); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `role="alert"`) || !strings.Contains(w.Body.String(), "Chữ vừa gõ") && name != "no points" {
			t.Errorf("%s = %d", name, w.Code)
		}
	}
	old := posted()
	old.Set("rev", "0")
	if w := web.form(path, old); w.Code != http.StatusConflict {
		t.Errorf("old rev = %d", w.Code)
	}
	call := func(u auth.User, method, rest, body string) (int, string) {
		return bearerCall(t, e.app(), appHost, method, "/api/v1/pages/"+e.page.ID+"/quiz"+rest, key(u), body)
	}
	if code, body := call(e.editor, "PUT", "", `{"on":true,"pass":50,"reveal":"pass","questions":[{"id":"c","points":1,"right":["Huế"]}],"rev":0}`); code != http.StatusConflict {
		t.Errorf("API with an old rev = %d %s", code, body)
	}
	e.edit(question("l", `{"at":"a5","type":"longtext","label":"Kể thêm"}`))
	e.key(func(q *form.Quiz) { q.Items = append(q.Items, form.QuizItem{ID: "l", Points: 2}) })
	e.take(e.viewer, `{"answers":{"c":"Hà Nội","m":["Vàng","Đỏ"],"n":3.15,"t":"sông Hồng","l":"bài <b>làm</b>"}}`)
	w := web.do(http.MethodGet, path+"/papers", nil, "")
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "bài &lt;b&gt;làm") || strings.Contains(body, "viewer") {
		t.Errorf("papers = %d %s", w.Code, body)
	}
	var list struct {
		Papers []form.Paper `json:"papers"`
	}
	_, body := call(e.editor, "GET", "/papers", "")
	e.ok(json.Unmarshal([]byte(body), &list))
	if len(list.Papers) != 1 {
		t.Fatalf("papers = %s", body)
	}
	one := fmt.Sprint("/papers/", list.Papers[0].ID)
	if w := web.form(path+one, url.Values{"rev": {fmt.Sprint(list.Papers[0].Rev)}, "got_l": {"9"}}); w.Code != http.StatusBadRequest {
		t.Errorf("too many points = %d", w.Code)
	}
	if w := web.form(path+one, url.Values{"rev": {fmt.Sprint(list.Papers[0].Rev)}, "got_l": {"0"}}); w.Code != http.StatusSeeOther {
		t.Errorf("mark = %d", w.Code)
	}
	if w := web.do(http.MethodGet, path+"/papers?done=1", nil, ""); !strings.Contains(w.Body.String(), `name="got_l" value="0"`) {
		t.Errorf("0 points by hand are not shown: %s", w.Body)
	}
	if code, body := call(e.editor, "PUT", one, `{"rev":0,"points":{"l":1}}`); code != http.StatusConflict {
		t.Errorf("API mark with an old rev = %d %s", code, body)
	}
	st = e.key(func(q *form.Quiz) { q.Items[0].Right = []string{"Huế"} })
	if w := web.do(http.MethodGet, path, nil, ""); !strings.Contains(w.Body.String(), "Chấm lại 1 câu trả lời") {
		t.Errorf("no offer to mark again: %s", w.Body)
	}
	if code, body := call(e.editor, "POST", "/remark", fmt.Sprintf(`{"rev":%d}`, st.Rev)); code != http.StatusOK || !strings.Contains(body, `"changed":1`) {
		t.Errorf("remark = %d %s", code, body)
	}
	if code, body := call(e.viewer, "GET", "/mine", ""); code != http.StatusOK || !strings.Contains(body, `"status"`) {
		t.Errorf("mine = %d %s", code, body)
	}
	for _, c := range [][2]string{{"GET", ""}, {"PUT", ""}, {"POST", "/remark"}, {"GET", "/papers"}, {"PUT", one}} {
		if code, body := call(e.viewer, c[0], c[1], `{}`); code != http.StatusForbidden {
			t.Errorf("a viewer's %s %s = %d %s", c[0], c[1], code, body)
		}
	}
}

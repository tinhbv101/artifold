package main

import (
	"context"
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
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type docTaskEnv struct {
	*testing.T
	a                  app
	ctx                context.Context
	owner, an, binh, x auth.User
	page               string
	exec               func(q string, args ...any)
	count              func(q string, args ...any) int
}

func newDocTaskEnv(t *testing.T) *docTaskEnv {
	t.Helper()
	a, cfg := newTestApp(t)
	e := &docTaskEnv{T: t, a: a, ctx: context.Background()}
	for email, u := range map[string]*auth.User{"owner@example.com": &e.owner, "an@example.com": &e.an, "binh@example.com": &e.binh, "x@example.com": &e.x} {
		e.must(a.store.AddAllowed(e.ctx, email))
		got, err := a.store.UpsertUser(e.ctx, email, strings.Split(email, "@")[0], "")
		e.must(err)
		*u = got
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	e.must(err)
	t.Cleanup(func() { d.Close() })
	e.exec = func(q string, args ...any) { t.Helper(); _, err := d.Exec(q, args...); e.must(err) }
	e.count = func(q string, args ...any) (n int) { t.Helper(); e.must(d.QueryRow(q, args...).Scan(&n)); return n }
	e.page = e.newPage("Kế hoạch")
	return e
}

func (e *docTaskEnv) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *docTaskEnv) newPage(title string) string {
	e.Helper()
	p, err := e.a.pages.Create(e.ctx, e.owner, title, templates.Shell(doc.Kind.Name, title, nil))
	e.must(err)
	for _, u := range []auth.User{e.an, e.binh} {
		e.must(e.a.pages.SetShare(e.ctx, e.owner, p.ID, u.Email, pages.RoleEdit))
	}
	_, err = e.a.liveSrv.View(e.ctx, e.owner.ID, p.ID, doc.Kind.Name)
	e.must(err)
	return p.ID
}

func (e *docTaskEnv) write(u auth.User, page string, ops ...live.Op) error {
	_, err := e.a.liveSrv.Update(e.ctx, u.ID, page, doc.Kind.Name, doc.MaxRecords, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	return err
}

func task(id, text string, who int64, due string) live.Op {
	b := doc.Block{At: "a5", Type: "check", Who: who, Due: due}
	if text != "" {
		b.Runs = []doc.Run{{T: text}}
	}
	data, _ := doc.Marshal(b)
	return live.Op{Op: "set", Coll: "blocks", ID: id, Data: data}
}

func patch(id, fields string) live.Op {
	o := live.Op{Op: "patch", Coll: "blocks", ID: id}
	_ = json.Unmarshal([]byte(fields), &o.Fields)
	return o
}

func remove(id string) live.Op { return live.Op{Op: "delete", Coll: "blocks", ID: id} }

func (e *docTaskEnv) notes(u auth.User) string {
	e.Helper()
	list, err := e.a.notify.List(e.ctx, u.ID, 0, 50)
	e.must(err)
	var out []string
	for _, n := range list {
		if n.Kind == "assign" || n.Kind == "due" {
			out = append(out, n.Kind+":"+n.Ref)
		}
	}
	slices.Reverse(out)
	return strings.Join(out, " ")
}

func (e *docTaskEnv) wantNotes(u auth.User, want string) {
	e.Helper()
	for i := 0; e.notes(u) != want && i < 200; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := e.notes(u); got != want {
		e.Fatalf("notes of %s = %q, want %q", u.Name, got, want)
	}
}

func (e *docTaskEnv) list(q doc.TaskQuery) string {
	e.Helper()
	got, more, err := e.a.docTasks.List(e.ctx, q)
	e.must(err)
	var out []string
	for _, t := range got {
		s := t.Block
		if t.Lost {
			s += "?"
		}
		out = append(out, s)
	}
	if more {
		out = append(out, "+")
	}
	return strings.Join(out, " ")
}

func TestDocTaskPersonMustSeeThePage(t *testing.T) {
	e := newDocTaskEnv(t)
	for name, op := range map[string]live.Op{"set": task("t1", "Gọi", e.x.ID, ""), "patch": patch("b1", fmt.Sprintf(`{"type":"check","who":%d}`, e.x.ID)), "nobody": task("t1", "Gọi", 4040, "")} {
		var refused *live.RefusedError
		if err := e.write(e.owner, e.page, op); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "xem được trang") {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.must(e.write(e.owner, e.page, task("t1", "Gọi khách", e.an.ID, "2026-12-31")))
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	for name, ops := range map[string][]live.Op{
		"text":              {patch("t1", `{"runs":[{"t":"Gọi khách"}],"checked":1}`)},
		"whole block again": {task("t1", "Gọi khách", e.an.ID, "")},
		"rewrite":           {remove("t1"), task("t2", "Gọi khách", e.an.ID, "")},
		"put back":          {task("t1", "Gọi lại khách", e.an.ID, "")},
	} {
		if err := e.write(e.owner, e.page, ops...); err != nil {
			t.Errorf("%s with a person who lost the page: %v", name, err)
		}
	}
	if err := e.write(e.owner, e.page, task("t9", "Việc khác", e.an.ID, "")); err == nil {
		t.Error("a new task was given to someone who lost the page")
	}
}

func TestDocTaskIndexFollowsEveryChange(t *testing.T) {
	e := newDocTaskEnv(t)
	mine := doc.TaskQuery{Viewer: e.an.ID, Who: e.an.ID}
	step := func(name, want string, ops ...live.Op) {
		t.Helper()
		e.must(e.write(e.owner, e.page, ops...))
		if got := e.list(mine); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	step("given", "t1", task("t1", "Gọi", e.an.ID, "2026-12-31"))
	step("earlier day first, no day last", "t2 t1 t3", task("t2", "Viết", e.an.ID, "2026-12-30"), task("t3", "Đọc", e.an.ID, ""), task("t4", "Khác", e.binh.ID, ""))
	step("ticked", "t1 t3", patch("t2", `{"checked":1}`))
	step("unticked", "t2 t1 t3", patch("t2", `{"checked":null}`))
	step("another type", "t1 t3", patch("t2", `{"type":"paragraph"}`))
	step("back", "t2 t1 t3", patch("t2", `{"type":"check"}`))
	step("handed on", "t2 t3", patch("t1", fmt.Sprintf(`{"who":%d}`, e.binh.ID)))
	step("deleted", "t3", remove("t2"))
	step("person taken off", "", patch("t3", `{"who":null}`))
	got, _, err := e.a.docTasks.List(e.ctx, doc.TaskQuery{Viewer: e.owner.ID, From: "2026-12-01", To: "2026-12-31"})
	e.must(err)
	if len(got) != 1 || got[0].Page != e.page || got[0].Title != "Kế hoạch" || got[0].Block != "t1" || got[0].Text != "Gọi" || got[0].Who != e.binh.ID || got[0].Due != "2026-12-31" || got[0].Done || got[0].Changed.IsZero() {
		t.Errorf("task = %+v", got)
	}
	e.must(e.write(e.owner, e.page, task("t5", strings.Repeat("dài ", 300), 0, "2026-12-31")))
	if n := e.count(`SELECT length(text) FROM doc_tasks WHERE block_id = 't5'`); n != 200 {
		t.Errorf("stored text has %d characters", n)
	}
	before := e.count(`SELECT changed_at + rowsum FROM (SELECT max(changed_at) AS changed_at, count(*) AS rowsum FROM doc_tasks)`)
	e.exec(`UPDATE doc_tasks SET changed_at = 5`)
	e.must(e.write(e.owner, e.page, patch("t1", `{"at":"a7"}`)))
	if n := e.count(`SELECT changed_at FROM doc_tasks WHERE block_id = 't1'`); n != 5 {
		t.Errorf("a move counts as a change of the task: %d (was %d)", n, before)
	}
}

func TestDocTaskListShowsOnlyPagesOpenNow(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "2026-12-31"), task("t2", "Viết", e.binh.ID, "2026-12-30")))
	days := func(u auth.User) string {
		return e.list(doc.TaskQuery{Viewer: u.ID, From: "2026-12-01", To: "2026-12-31"})
	}
	if got := days(e.binh); got != "t2 t1" {
		t.Errorf("tasks with a day = %q", got)
	}
	if got := days(e.x); got != "" {
		t.Errorf("a stranger sees %q", got)
	}
	if got := e.list(doc.TaskQuery{Viewer: e.binh.ID, From: "2026-12-31"}) + "|" + e.list(doc.TaskQuery{Viewer: e.binh.ID, To: "2026-12-30"}); got != "t1|t2" {
		t.Errorf("ranges = %q", got)
	}
	if got := e.list(doc.TaskQuery{Viewer: e.binh.ID, Limit: 1}); got != "t2 +" {
		t.Errorf("limit = %q", got)
	}
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	if got := days(e.binh) + "|" + days(e.an); got != "t2 t1?|" {
		t.Errorf("after An lost the page = %q", got)
	}
	e.exec(`UPDATE pages SET live_kind = '' WHERE id = ?`, e.page)
	if got := days(e.binh); got != "" {
		t.Errorf("a page that is no longer a document gives %q", got)
	}
	e.exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, e.page)
	e.must(e.a.pages.Delete(e.ctx, e.owner, e.page))
	if got := days(e.binh); got != "" {
		t.Errorf("a page in the trash gives %q", got)
	}
	remindDue(e.ctx, e.a, time.Date(2026, 12, 29, 9, 0, 0, 0, time.Local))
	e.wantNotes(e.binh, "assign:bt2")
	e.exec(`DELETE FROM pages WHERE id = ?`, e.page)
	if n := e.count(`SELECT (SELECT count(*) FROM doc_tasks) + (SELECT count(*) FROM doc_task_pages)`); n != 0 {
		t.Errorf("%d rows outlive the page", n)
	}
}

func TestDocTaskIndexIsRebuiltWhenMissing(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "2026-12-31"), task("t2", "Viết", e.an.ID, "")))
	e.wantNotes(e.an, "assign:bt1 assign:bt2")
	mine := doc.TaskQuery{Viewer: e.an.ID, Who: e.an.ID}
	forget := func() { e.exec(`DELETE FROM doc_tasks`); e.exec(`DELETE FROM doc_task_pages`) }
	forget()
	if n, err := e.a.docTasks.Fill(e.ctx); err != nil || n != 1 {
		t.Fatalf("filled %d %v", n, err)
	}
	if got := e.list(mine); got != "t1 t2" {
		t.Errorf("after filling = %q", got)
	}
	if n, err := e.a.docTasks.Fill(e.ctx); err != nil || n != 0 {
		t.Errorf("filled again: %d %v", n, err)
	}
	forget()
	e.must(e.write(e.owner, e.page, patch("t1", `{"runs":[{"t":"Gọi lại"}]}`)))
	if got := e.list(mine); got != "t1 t2" {
		t.Errorf("an edit before the filling = %q", got)
	}
	e.wantNotes(e.an, "assign:bt1 assign:bt2")
}

func TestDocTaskNotifiesOncePerAssignment(t *testing.T) {
	e := newDocTaskEnv(t)
	step := func(name, an, binh string, ops ...live.Op) {
		t.Helper()
		e.must(e.write(e.owner, e.page, ops...))
		t.Log(name)
		e.wantNotes(e.an, an)
		e.wantNotes(e.binh, binh)
	}
	step("to oneself", "", "", task("t0", "Của tôi", e.owner.ID, ""))
	if got := e.notes(e.owner); got != "" {
		t.Errorf("the owner heard of their own: %q", got)
	}
	step("given", "assign:bt1", "", task("t1", "Gọi", e.an.ID, "2026-12-31"))
	step("text edited", "assign:bt1", "", patch("t1", `{"runs":[{"t":"Gọi khách"}]}`))
	step("day changed", "assign:bt1", "", patch("t1", `{"due":"2026-12-30"}`))
	step("cut", "assign:bt1", "", remove("t1"))
	step("pasted as a new line", "assign:bt1", "", task("t2", "Gọi khách", e.an.ID, "2026-12-30"))
	step("undo of the paste, then of the cut", "assign:bt1", "", remove("t2"), task("t1", "Gọi khách", e.an.ID, "2026-12-30"))
	step("copied", "assign:bt1 assign:bt3", "", task("t3", "Gọi khách", e.an.ID, "2026-12-30"))
	step("rewritten by Markdown", "assign:bt1 assign:bt3", "", remove("t1"), remove("t3"), task("m1", "Gọi khách", e.an.ID, ""), task("m2", "Gọi khách", e.an.ID, ""))
	step("rewritten beside a new task", "assign:bt1 assign:bt3 assign:bm4", "", remove("m2"), task("m3", "Gọi khách", e.an.ID, ""), task("m4", "Việc mới", e.an.ID, ""))
	step("rewritten with new words", "assign:bt1 assign:bt3 assign:bm4 assign:bm5", "", remove("m4"), task("m5", "Việc khác", e.an.ID, ""))
	an := "assign:bt1 assign:bt3 assign:bm4 assign:bm5"
	step("taken off and put back", an, "", patch("m1", `{"who":null}`), patch("m1", fmt.Sprintf(`{"who":%d}`, e.an.ID)))
	step("handed on", an, "assign:bm1", patch("m1", fmt.Sprintf(`{"who":%d}`, e.binh.ID)))
	step("already done", an, "assign:bm1", live.Op{Op: "set", Coll: "blocks", ID: "d1", Data: json.RawMessage(fmt.Sprintf(`{"at":"a9","type":"check","checked":1,"who":%d,"runs":[{"t":"Đặt phòng"}]}`, e.binh.ID))})
	step("opened again for the first time", an, "assign:bm1 assign:bd1", patch("d1", `{"checked":null}`))
	step("done and open again", an, "assign:bm1 assign:bd1", patch("d1", `{"checked":1}`))
	step("still told", an, "assign:bm1 assign:bd1", patch("d1", `{"checked":null}`))
	step("two without words", an+" assign:bn2 assign:bn3", "assign:bm1 assign:bd1", task("n2", "", e.an.ID, ""), task("n3", "", e.an.ID, ""))
}

func TestDocTaskOneRemovalHidesOneNewLine(t *testing.T) {
	e := newDocTaskEnv(t)
	give := func(id string) live.Op { return task(id, "Gửi báo cáo", e.an.ID, "") }
	step := func(name, want string, ops ...live.Op) {
		t.Helper()
		e.must(e.write(e.owner, e.page, ops...))
		t.Log(name)
		e.wantNotes(e.an, want)
	}
	step("given", "assign:bt1", give("t1"))
	step("cut", "assign:bt1", remove("t1"))
	step("pasted twice", "assign:bt1 assign:bt3", give("t2"), give("t3"))
	step("pasted a third time", "assign:bt1 assign:bt3 assign:bt4", give("t4"))
	step("the old ones are ticked", "assign:bt1 assign:bt3 assign:bt4", patch("t2", `{"checked":1}`), patch("t3", `{"checked":1}`), patch("t4", `{"checked":1}`))
	step("the same words next week", "assign:bt1 assign:bt3 assign:bt4 assign:bt5", give("t5"))
	step("a finished line replaced by a new one", "assign:bt1 assign:bt3 assign:bt4 assign:bt5 assign:bt6", remove("t2"), give("t6"))
	e.must(e.write(e.owner, e.page, remove("t6")))
	e.exec(`UPDATE doc_tasks SET gone_at = gone_at - 90000, changed_at = changed_at - 90000 WHERE block_id = 't6'`)
	step("cut two days ago", "assign:bt1 assign:bt3 assign:bt4 assign:bt5 assign:bt6 assign:bt7", give("t7"))
}

func TestDocTaskDraftThatSwapsAFinishedTaskForANewOneAnnouncesIt(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "")))
	e.must(e.write(e.owner, e.page, patch("t1", `{"checked":1}`)))
	e.wantNotes(e.an, "assign:bt1")
	_, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.page)
	e.must(err)
	_, err = e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.page, []live.Op{remove("t1"), task("t2", "Chuẩn bị hợp đồng", e.an.ID, "")})
	e.must(err)
	_, _, err = e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.page, nil)
	e.must(err)
	e.wantNotes(e.an, "assign:bt1 assign:bt2")
}

func TestDocTaskDueReminderSurvivesARewrite(t *testing.T) {
	e := newDocTaskEnv(t)
	at := func() { remindDue(e.ctx, e.a, time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)) }
	given := func(id, text string) live.Op { return task(id, text, e.an.ID, "2026-12-20") }
	e.must(e.write(e.owner, e.page, given("t1", "Gọi")))
	e.wantNotes(e.an, "assign:bt1")
	at()
	e.wantNotes(e.an, "assign:bt1 due:bt1")
	e.must(e.write(e.owner, e.page, remove("t1"), given("t2", "Gọi")))
	at()
	e.wantNotes(e.an, "assign:bt1 due:bt1")
	e.must(e.write(e.owner, e.page, patch("t2", `{"runs":[{"t":"Gọi khách"}]}`)))
	at()
	e.wantNotes(e.an, "assign:bt1 due:bt1")
	e.must(e.write(e.owner, e.page, remove("t2"), given("t3", "Gọi khách")))
	at()
	e.wantNotes(e.an, "assign:bt1 due:bt1")
	e.must(e.write(e.owner, e.page, given("t4", ""), given("t5", "")))
	e.wantNotes(e.an, "assign:bt1 due:bt1 assign:bt4 assign:bt5")
	at()
	e.wantNotes(e.an, "assign:bt1 due:bt1 assign:bt4 assign:bt5 due:bt4 due:bt5")
}

func TestDocTaskIndexPassesOverUnreadableRecords(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, ""), task("t2", "Hỏng", 0, "2026-12-20")))
	e.exec(`UPDATE live_records SET data = '{' WHERE page_id = ? AND id = 't2'`, e.page)
	e.exec(`DELETE FROM doc_tasks`)
	e.exec(`DELETE FROM doc_task_pages`)
	if n, err := e.a.docTasks.Fill(e.ctx); err != nil || n != 1 {
		t.Errorf("filled %d %v", n, err)
	}
	if got := e.list(doc.TaskQuery{Viewer: e.an.ID, Who: e.an.ID}); got != "t1" {
		t.Errorf("tasks = %q", got)
	}
}

func TestDocTaskPersonHiddenOnAParagraphNeverBlocksAnEdit(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "")))
	e.must(e.write(e.owner, e.page, patch("t1", `{"type":"paragraph"}`)))
	e.exec(`DELETE FROM doc_tasks`)
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	hidden := func(id string) live.Op {
		return live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(fmt.Sprintf(`{"at":"a5","type":"paragraph","runs":[{"t":"Khác"}],"who":%d}`, e.an.ID))}
	}
	e.must(e.write(e.owner, e.page, hidden("t1")))
	if err := e.write(e.owner, e.page, hidden("t2")); err == nil {
		t.Error("another block took a person who lost the page")
	}
}

func TestDocTaskThroughDraftRestoreAndTemplate(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "2026-12-31"), task("t2", "Viết", 0, "")))
	e.wantNotes(e.an, "assign:bt1")
	_, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.page)
	e.must(err)
	_, err = e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.page, []live.Op{task("t1", "Gọi khách", e.an.ID, "2026-12-31"), task("t2", "Viết", e.binh.ID, "")})
	e.must(err)
	e.wantNotes(e.binh, "")
	if got := e.list(doc.TaskQuery{Viewer: e.owner.ID, Who: e.binh.ID}); got != "" {
		t.Errorf("a draft shows in the task list: %q", got)
	}
	_, _, err = e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.page, nil)
	e.must(err)
	e.wantNotes(e.an, "assign:bt1")
	e.wantNotes(e.binh, "assign:bt2")

	e.must(e.write(e.owner, e.page, remove("t1"), remove("t2")))
	e.exec(`UPDATE doc_tasks SET gone_at = 1, changed_at = 1`)
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.binh.Email))
	history, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.page)
	e.must(err)
	i := slices.IndexFunc(history, func(s live.Snapshot) bool { return s.Reason == "draft" })
	_, err = e.a.liveSrv.Restore(e.ctx, e.owner.ID, e.page, history[i].ID)
	e.must(err)
	if got := e.list(doc.TaskQuery{Viewer: e.owner.ID, Who: e.an.ID}); got != "t1" {
		t.Errorf("tasks after a restore = %q", got)
	}
	e.wantNotes(e.an, "assign:bt1")

	_, recs, err := e.a.liveSrv.TemplateRecords(e.ctx, e.owner.ID, e.page)
	e.must(err)
	raw, _ := json.Marshal(recs)
	if strings.Contains(string(raw), `"who"`) || !strings.Contains(string(raw), "2026-12-31") {
		t.Errorf("a template carries %s", raw)
	}
	copied := e.newPage("Bản sao")
	_, err = e.a.liveSrv.Fill(e.ctx, e.owner.ID, copied, recs)
	e.must(err)
	e.wantNotes(e.an, "assign:bt1")
}

func TestDocTaskDueReminder(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("t1", "Gọi", e.an.ID, "2026-12-20"), task("t2", "Xong", e.an.ID, "2026-12-20"), task("t3", "Không ai", 0, "2026-12-20"), task("t4", "Của tôi", e.owner.ID, "2026-12-20")))
	e.wantNotes(e.an, "assign:bt1 assign:bt2")
	e.must(e.write(e.owner, e.page, patch("t2", `{"checked":1}`)))
	at := func(day int) { remindDue(e.ctx, e.a, time.Date(2026, 12, day, 9, 0, 0, 0, time.Local)) }
	at(18)
	e.wantNotes(e.an, "assign:bt1 assign:bt2")
	at(19)
	at(19)
	e.wantNotes(e.an, "assign:bt1 assign:bt2 due:bt1")
	e.wantNotes(e.owner, "due:bt4")
	e.must(e.write(e.owner, e.page, patch("t1", `{"due":"2026-12-22"}`)))
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	at(21)
	e.wantNotes(e.owner, "due:bt4")
	if n := e.count(`SELECT count(*) FROM notifications WHERE user_id = ? AND kind = 'due'`, e.an.ID); n != 1 {
		t.Errorf("a person who lost the page got %d reminders", n)
	}
}

func TestDocTaskSurvivesATabThatDoesNotKnowIt(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, task("a", "Gọi khách", e.an.ID, "2026-12-31"), task("b", "Viết", e.binh.ID, "2026-12-30")))
	made := 0
	raw := func(ops string) (out []live.Op) {
		t.Helper()
		e.must(json.Unmarshal([]byte(ops), &out))
		for i := range out {
			made++
			out[i].OpID = fmt.Sprintf("oldtab00.%d.abcdefghij0123456789", made)
		}
		return out
	}
	for _, s := range []struct{ name, ops, want string }{
		{"edit", `[{"op":"patch","coll":"blocks","id":"a","fields":{"runs":[{"t":"Gọi khách hàng"}]},"base":{"runs":[{"t":"Gọi khách"}]}}]`, "a:an:2026-12-31 b:binh:2026-12-30"},
		{"split", `[{"op":"split","coll":"blocks","id":"a","to":"n1","data":{"type":"check","at":"a5V"},"offset":3,"base":{"runs":[{"t":"Gọi khách hàng"}]}}]`, "a:an:2026-12-31 b:binh:2026-12-30 n1::"},
		{"another type and back", `[{"op":"patch","coll":"blocks","id":"b","fields":{"type":"paragraph"}},{"op":"patch","coll":"blocks","id":"b","fields":{"type":"check"}}]`, "a:an:2026-12-31 b:binh:2026-12-30 n1::"},
		{"join", `[{"op":"join","coll":"blocks","id":"n1","to":"a"}]`, "a:an:2026-12-31 b:binh:2026-12-30"},
		{"suggest", `[{"op":"patch","coll":"blocks","id":"a","fields":{"runs":[{"t":"Gọi khách hàng"},{"t":" ngay","s":"s1","k":"+"}]},"base":{"runs":[{"t":"Gọi khách hàng"}]}}]`, "a:an:2026-12-31 b:binh:2026-12-30"},
		{"join two tasks", `[{"op":"join","coll":"blocks","id":"b","to":"a"}]`, "a:an:2026-12-31"},
	} {
		e.must(e.write(e.owner, e.page, raw(s.ops)...))
		v, err := e.a.liveSrv.View(e.ctx, e.owner.ID, e.page, doc.Kind.Name)
		e.must(err)
		var got []string
		for _, r := range v.Records {
			if r.Coll != "blocks" || r.ID == "b1" {
				continue
			}
			var b doc.Block
			e.must(json.Unmarshal(r.Data, &b))
			got = append(got, r.ID+":"+map[int64]string{e.an.ID: "an", e.binh.ID: "binh"}[b.Who]+":"+b.Due)
		}
		slices.Sort(got)
		if g := strings.Join(got, " "); g != s.want {
			t.Errorf("%s: %q, want %q", s.name, g, s.want)
		}
	}
}

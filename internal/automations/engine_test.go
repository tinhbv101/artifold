package automations

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const twoCards = `{"cards":[{"column":0,"title":"Viết báo cáo"},{"column":1,"title":"Họp"}]}`

func moveCard(t *testing.T, e *env, uid int64, ctx context.Context, pageID, card, column string) {
	t.Helper()
	_, err := e.live.Update(ctx, uid, pageID, tasks.Kind.Name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		col, _ := json.Marshal(column)
		return []live.Op{{Op: "patch", Coll: "cards", ID: card, Fields: map[string]json.RawMessage{"column": col}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMovedCardCreatesTemplatedCardOnAnotherBoard(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	src := e.page(t, owner, tasks.Kind.Name, "Nguồn", twoCards)
	dst := e.page(t, owner, tasks.Kind.Name, "Đích", "")
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Chuyển", PageID: src.ID, Trigger: Trigger{Type: events.TaskMoved},
		Conditions: []Condition{{Field: "to_column_title", Op: "equals", Value: "Xong"}},
		Actions:    []Action{{Type: ActCreateCard, PageID: dst.ID, Column: "Đang làm", Title: "Kiểm tra: {{card_title}}", Text: "Từ {{page_title}} bởi {{actor_name}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	ev := events.Event{Type: events.TaskMoved, PageID: src.ID, ActorID: owner.ID, At: e.now,
		Data: map[string]any{"card_id": "card1", "card_title": "Viết báo cáo", "to_column_title": "Đang làm"}}
	e.svc.Publish(ev)
	ev.Data = map[string]any{"card_id": "card1", "card_title": "Viết báo cáo", "to_column_title": "Xong"}
	e.svc.Publish(ev)
	e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: dst.ID, At: e.now, Data: ev.Data})
	e.drain(t)
	cards := e.board(t, owner, dst.ID).Cards("col2")
	if len(cards) != 1 || cards[0].Title != "Kiểm tra: Viết báo cáo" || !strings.Contains(cards[0].Desc[0].T, "Từ Nguồn bởi owner") {
		t.Fatalf("cards = %+v", cards)
	}
	runs := e.runs(t, owner.ID, r.ID)
	if len(runs) != 1 || runs[0].Status != StatusOK || runs[0].Cause != events.TaskMoved {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestAutomationCausedEventsNeverTrigger(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", twoCards)
	var bus events.Bus
	bus.Subscribe(e.svc.Publish)
	moves := events.NewMoves(&bus, e.store.Snapshot)
	e.live.OnCommit(func(id, kind string, a live.Author, res live.Result) { moves.Committed(id, a, res.Applied) })
	mctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go moves.Run(mctx)
	toDone := Rule{Name: "A", PageID: board.ID, Trigger: Trigger{Type: events.TaskMoved},
		Conditions: []Condition{{Field: "to_column_title", Op: "equals", Value: "Đang làm"}},
		Actions:    []Action{{Type: ActMoveCard, Column: "Xong"}}}
	back := Rule{Name: "B", PageID: board.ID, Trigger: Trigger{Type: events.TaskMoved},
		Conditions: []Condition{{Field: "to_column_title", Op: "equals", Value: "Xong"}},
		Actions:    []Action{{Type: ActMoveCard, Column: "Đang làm"}}}
	ra, err := e.svc.Create(ctx, owner, toDone)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := e.svc.Create(ctx, owner, back)
	if err != nil {
		t.Fatal(err)
	}
	e.board(t, owner, board.ID)
	moveCard(t, e, owner.ID, ctx, board.ID, "card2", "col1")
	time.Sleep(100 * time.Millisecond)
	e.drain(t)
	moveCard(t, e, owner.ID, ctx, board.ID, "card1", "col2")
	waitQueue(t, e, 1)
	e.drain(t)
	time.Sleep(100 * time.Millisecond)
	if n := e.drain(t); n != 0 {
		t.Fatalf("automation move triggered %d more jobs", n)
	}
	if c := e.board(t, owner, board.ID).Cards("col3"); len(c) != 1 || c[0].ID != "card1" {
		t.Fatalf("card not moved to Xong: %+v", c)
	}
	if a, b := e.runs(t, owner.ID, ra.ID), e.runs(t, owner.ID, rb.ID); len(a) != 1 || len(b) != 0 {
		t.Fatalf("runs A %+v B %+v", a, b)
	}
	e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: board.ID, Source: live.SourceAutomation})
	if len(e.svc.queue) != 0 {
		t.Fatal("an automation-sourced event was queued")
	}
}

func waitQueue(t *testing.T, e *env, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(e.svc.queue) < n {
		if time.Now().After(deadline) {
			t.Fatalf("queue = %d, want %d", len(e.svc.queue), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if len(e.svc.queue) != n {
		t.Fatalf("queue = %d, want %d", len(e.svc.queue), n)
	}
}

func TestRunsAreCappedPerRuleHour(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Nhắc", PageID: board.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "{{card_title}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	for range MaxRunsPerHour + 5 {
		e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID, At: e.now})
		e.drain(t)
	}
	runs := e.runs(t, owner.ID, r.ID)
	capped := 0
	for _, run := range runs {
		if run.Status == StatusCapped {
			capped++
		}
	}
	if len(e.f.notes) != MaxRunsPerHour || capped != 1 || len(runs) != MaxRunsPerHour+1 {
		t.Fatalf("notes %d, capped %d, runs %d", len(e.f.notes), capped, len(runs))
	}
	e.now = e.now.Add(61 * time.Minute)
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID, At: e.now})
	e.drain(t)
	if len(e.f.notes) != MaxRunsPerHour+1 {
		t.Fatalf("an hour later the rule did not run: %d", len(e.f.notes))
	}
}

func TestOwnerLosingAccessPausesRule(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	author := e.user(t, "author@example.com")
	owner := e.user(t, "owner@example.com")
	board := e.page(t, author, tasks.Kind.Name, "Bảng chung", twoCards)
	if err := e.ps.SetShare(ctx, author, board.ID, owner.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Theo dõi", PageID: board.ID, Trigger: Trigger{Type: events.TaskMoved},
		Actions: []Action{{Type: ActMoveCard, Column: "Xong"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, author, board.ID, owner.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: board.ID, At: e.now, Data: map[string]any{"card_id": "card1"}})
	e.drain(t)
	got, _ := e.svc.Get(ctx, owner.ID, r.ID)
	if got.Paused == "" || len(e.f.notices) != 1 || e.f.notices[0].owner != owner.ID {
		t.Fatalf("rule %+v notices %+v", got, e.f.notices)
	}
	if runs := e.runs(t, owner.ID, r.ID); len(runs) != 1 || runs[0].Status != StatusPaused {
		t.Fatalf("runs = %+v", runs)
	}
	e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: board.ID, At: e.now})
	if e.drain(t); len(e.runs(t, owner.ID, r.ID)) != 1 {
		t.Fatal("a paused rule ran")
	}
	if err := e.ps.RemoveShare(ctx, author, board.ID, owner.Email); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetEnabled(ctx, owner, r.ID, true); err == nil {
		t.Fatal("resumed a rule whose page the owner cannot view")
	}
	if err := e.ps.SetShare(ctx, author, board.ID, owner.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetEnabled(ctx, owner, r.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Get(ctx, owner.ID, r.ID); got.Paused != "" || !got.Enabled {
		t.Fatalf("after resume: %+v", got)
	}
}

func TestScheduleFiresOncePerOccurrence(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	daily, err := e.svc.Create(ctx, owner, Rule{Name: "Sáng", PageID: board.ID, Trigger: Trigger{Type: TriggerSchedule, Every: "daily", At: "09:00"},
		Actions: []Action{{Type: ActCreateCard, PageID: board.ID, Title: "Họp sáng {{date}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	weekly, err := e.svc.Create(ctx, owner, Rule{Name: "Tuần", PageID: board.ID, Trigger: Trigger{Type: TriggerSchedule, Every: "weekly", Weekday: 1, At: "09:30"},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "Tuần mới"}}})
	if err != nil {
		t.Fatal(err)
	}
	tick := func(at time.Time) {
		e.now = at
		e.svc.Tick(ctx, at)
		e.drain(t)
	}
	tick(time.Date(2026, 12, 21, 8, 59, 0, 0, Zone))
	tick(time.Date(2026, 12, 21, 9, 0, 0, 0, Zone))
	tick(time.Date(2026, 12, 21, 9, 1, 0, 0, Zone))
	tick(time.Date(2026, 12, 21, 9, 45, 0, 0, Zone))
	tick(time.Date(2026, 12, 22, 9, 0, 30, 0, Zone))
	tick(time.Date(2026, 12, 23, 10, 0, 0, 0, Zone))
	if runs := e.runs(t, owner.ID, daily.ID); len(runs) != 3 {
		t.Fatalf("daily runs = %+v", runs)
	}
	cards := e.board(t, owner, board.ID).Cards("col1")
	if len(cards) != 3 || cards[0].Title != "Họp sáng 2026-12-21" {
		t.Fatalf("cards = %+v", cards)
	}
	if runs := e.runs(t, owner.ID, weekly.ID); len(runs) != 1 {
		t.Fatalf("weekly runs = %+v (2026-12-21 is a Monday)", runs)
	}
}

func TestTaskDueFiresForCardsDueToday(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	e.now = time.Date(2026, 12, 21, 7, 0, 0, 0, Zone)
	board := e.page(t, owner, tasks.Kind.Name, "Bảng",
		`{"cards":[{"column":0,"title":"Hôm nay","due":"2026-12-21"},{"column":2,"title":"Xong rồi","due":"2026-12-21"},{"column":0,"title":"Mai","due":"2026-12-22"}]}`)
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Hạn", PageID: board.ID, Trigger: Trigger{Type: events.TaskDue, At: "08:00"},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "Đến hạn: {{card_title}} ({{due}})"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 12, 21, 8, 1, 0, 0, Zone)
	e.svc.Tick(ctx, e.now)
	e.drain(t)
	if len(e.f.notes) != 1 || e.f.notes[0].msg != "Đến hạn: Hôm nay (2026-12-21)" {
		t.Fatalf("notes = %+v", e.f.notes)
	}
	if runs := e.runs(t, owner.ID, r.ID); len(runs) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestCommentKeywordTrigger(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	_, err := e.svc.Create(ctx, owner, Rule{Name: "Gấp", PageID: board.ID, Trigger: Trigger{Type: TriggerComment, Keyword: "#gấp"},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "{{actor_name}}: {{comment}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Comment(board.ID, owner.ID, "không có từ khoá")
	e.svc.Comment(board.ID, owner.ID, "Việc này #GẤP nhé")
	e.drain(t)
	if len(e.f.notes) != 1 || e.f.notes[0].msg != "owner: Việc này #GẤP nhé" {
		t.Fatalf("notes = %+v", e.f.notes)
	}
}

func TestPurgeKeepsThirtyDays(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	r, err := e.svc.Create(ctx, owner, Rule{Name: "x", PageID: board.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID})
	e.drain(t)
	e.now = e.now.Add(29 * 24 * time.Hour)
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID})
	e.drain(t)
	if err := e.svc.Purge(ctx, e.now.Add(2*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if runs := e.runs(t, owner.ID, r.ID); len(runs) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestWorkspaceRuleSkipsPagesTheOwnerCannotView(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	owner := e.user(t, "owner@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin, "Nhóm")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []int64{admin.ID, owner.ID} {
		if err := e.ps.AddWorkspaceMember(ctx, admin, ws.ID, u, 0); err != nil {
			t.Fatal(err)
		}
	}
	hidden := e.page(t, admin, tasks.Kind.Name, "Riêng", "")
	if err := e.ps.MoveToWorkspace(ctx, admin, hidden.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.Access(ctx, owner.ID, hidden.ID); err == nil {
		t.Fatal("precondition: the owner must not see the page")
	}
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Cả nhóm", WorkspaceID: ws.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "{{card_title}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: hidden.ID, Data: map[string]any{"card_title": "bí mật"}})
	e.drain(t)
	got, _ := e.svc.Get(ctx, owner.ID, r.ID)
	if got.Paused != "" || len(e.f.notes) != 0 || len(e.runs(t, owner.ID, r.ID)) != 0 {
		t.Fatalf("rule %+v notes %+v", got, e.f.notes)
	}
}

func TestFormResponseAnswersFillTemplatesForFormEditorsOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	viewer := e.user(t, "viewer@example.com")
	fm := e.page(t, owner, "form", "Đăng ký", `{"fields":[{"type":"heading","label":"Phần 1"},{"type":"text","label":"Họ tên"},{"type":"multi","label":"Món","options":["Phở","Bún"]}]}`)
	if err := e.ps.SetShare(ctx, owner, fm.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.live.SeedIfEmpty(ctx, form.Kind, fm.ID, 1); err != nil {
		t.Fatal(err)
	}
	board := e.page(t, owner, tasks.Kind.Name, "Việc", "")
	vboard := e.page(t, viewer, tasks.Kind.Name, "Việc của tôi", "")
	act := func(page string) []Action {
		return []Action{{Type: ActCreateCard, PageID: page, Title: "Đơn của {{answer_1}}: {{answer_2}}"}}
	}
	if _, err := e.svc.Create(ctx, owner, Rule{Name: "Đơn", PageID: fm.ID, Trigger: Trigger{Type: events.FormResponse}, Actions: act(board.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, viewer, Rule{Name: "Đơn", PageID: fm.ID, Trigger: Trigger{Type: events.FormResponse}, Actions: act(vboard.ID)}); err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.FormResponse, PageID: fm.ID, At: e.now})
	e.svc.FormResponse(fm.ID, 0, map[string]json.RawMessage{"f2": json.RawMessage(`"An"`), "f3": json.RawMessage(`["Phở","Bún"]`)})
	e.drain(t)
	if cards := e.board(t, owner, board.ID).Cards("col1"); len(cards) != 1 || cards[0].Title != "Đơn của An: Phở, Bún" {
		t.Fatalf("owner's cards = %+v", cards)
	}
	if cards := e.board(t, viewer, vboard.ID).Cards("col1"); len(cards) != 1 || strings.Contains(cards[0].Title, "An") {
		t.Fatalf("viewer's rule saw the answers: %+v", cards)
	}
}

func TestNumbersAreWrittenInFull(t *testing.T) {
	for want, v := range map[string]any{"5000000": 5e6, "12.5": 12.5, "-3": -3.0, "1500000, 0.25": []any{1.5e6, 0.25}, "true": true, "7": 7} {
		if got := answerText(v); got != want {
			t.Errorf("%v is written %q, want %q", v, got, want)
		}
	}
}

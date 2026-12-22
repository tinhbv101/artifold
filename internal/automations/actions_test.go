package automations

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"teampages/internal/channels"
	"teampages/internal/events"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestAppendRowWritesFormulaSafeText(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	form := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	s := e.page(t, owner, sheet.Kind.Name, "Nhật ký", "")
	_, err := e.svc.Create(ctx, owner, Rule{Name: "Ghi", PageID: form.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActAppendRow, PageID: s.ID, Cells: []Cell{{Col: "A", Value: "{{card_title}}"}, {Col: "C", Value: "{{date}}"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"=HYPERLINK(\"x\")", "+1"} {
		e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: form.ID, Data: map[string]any{"card_title": title}})
	}
	e.drain(t)
	v, err := e.live.View(ctx, owner.ID, s.ID, sheet.Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	g := sheet.Load(v.Records)
	tab := g.Tabs()[0].ID
	at := func(row, col int) any {
		r, _ := g.RowID(tab, row)
		c, _ := g.ColID(tab, col)
		return g.Input(r, c)
	}
	if at(1, 1) != `'=HYPERLINK("x")` || at(2, 1) != "'+1" || at(1, 3) != "'2026-12-21" {
		t.Fatalf("cells = %v %v %v", at(1, 1), at(2, 1), at(1, 3))
	}
}

func TestLabelTagNotifyChannelAndWebhookActions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "admin@example.com")
	mate := e.user(t, "mate@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", `{"labels":[{"name":"Gấp","color":"pink"}],"cards":[{"column":0,"title":"A"}]}`)
	ws, err := e.ps.CreateWorkspace(ctx, owner, "Nhóm")
	if err != nil {
		t.Fatal(err)
	}
	e.f.channels = []channels.Channel{{ID: 1, Name: "Cả đội"}, {ID: 2, Name: "Nhóm", WorkspaceID: ws.ID}, {ID: 3, Name: "Khác", WorkspaceID: ws.ID + 100}}
	if _, err := e.svc.Create(ctx, owner, Rule{Name: "x", PageID: board.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActPostChannel, ChannelID: 3, Text: "x"}}}); err == nil {
		t.Fatal("posting to a channel of a workspace the owner is not in")
	}
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Đủ thứ", PageID: board.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{
			{Type: ActAddLabel, Text: "gấp"},
			{Type: ActAddTag, Text: "Có {{event}}"},
			{Type: ActNotify, Users: []int64{owner.ID, mate.ID}, Text: "Thẻ {{card_title}}"},
			{Type: ActPostChannel, ChannelID: 2, Text: "Thẻ mới: {{card_title}} {{page_url}}"},
			{Type: ActWebhook, WebhookID: 5},
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.SetTags(ctx, owner, board.ID, []string{"cũ"}); err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID, ActorID: mate.ID, Data: map[string]any{"card_id": "card1", "card_title": "A"}})
	e.drain(t)
	b := e.board(t, owner, board.ID)
	if c := b.Cards("col1"); len(c) != 1 || !slices.Equal(c[0].Labels, []string{"lb1"}) {
		t.Fatalf("labels = %+v", c)
	}
	tags, err := e.svc.pageTags(ctx, board.ID)
	if err != nil || !slices.Contains(tags, "có thẻ mới") || !slices.Contains(tags, "cũ") {
		t.Fatalf("tags = %v %v", tags, err)
	}
	if len(e.f.notes) != 1 || e.f.notes[0].page != board.ID || e.f.notes[0].msg != "Thẻ A" || len(e.f.notes[0].users) != 2 {
		t.Fatalf("notes = %+v", e.f.notes)
	}
	if len(e.f.posts) != 1 || e.f.posts[0] != "Thẻ mới: A https://app.example.test/a/"+board.ID {
		t.Fatalf("posts = %+v", e.f.posts)
	}
	if len(e.f.hooks) != 1 || e.f.hooks[0].Type != "automation" || e.f.hooks[0].Data["card_title"] != "A" || e.f.hooks[0].PageID != board.ID {
		t.Fatalf("hooks = %+v", e.f.hooks)
	}
	e.f.hookErr = errors.New("webhook: Máy nhận trả về 502")
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: board.ID, Data: map[string]any{"card_id": "card1", "card_title": "A"}})
	e.drain(t)
	runs := e.runs(t, owner.ID, r.ID)
	if len(runs) != 2 || runs[0].Status != StatusError || runs[0].Error == "" || runs[1].Status != StatusOK {
		t.Fatalf("runs = %+v", runs)
	}
}

func TestWorkspaceRuleOnViewOnlyBoardLogsErrorWithoutPausing(t *testing.T) {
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
	board := func(role pages.Role) pages.Page {
		p := e.page(t, admin, tasks.Kind.Name, "Bảng", `{"cards":[{"column":0,"title":"A"}]}`)
		if err := e.ps.MoveToWorkspace(ctx, admin, p.ID, ws.ID, ""); err != nil {
			t.Fatal(err)
		}
		if err := e.ps.SetShare(ctx, admin, p.ID, owner.Email, role); err != nil {
			t.Fatal(err)
		}
		return p
	}
	viewOnly, editable := board(pages.RoleView), board(pages.RoleEdit)
	r, err := e.svc.Create(ctx, owner, Rule{Name: "Chuyển", WorkspaceID: ws.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActMoveCard, Column: "Xong"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []pages.Page{viewOnly, editable} {
		e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: p.ID, Data: map[string]any{"card_id": "card1"}})
	}
	e.drain(t)
	got, _ := e.svc.Get(ctx, owner.ID, r.ID)
	runs := e.runs(t, owner.ID, r.ID)
	if got.Paused != "" || len(runs) != 2 || runs[1].Status != StatusError || runs[0].Status != StatusOK {
		t.Fatalf("rule %+v runs %+v", got, runs)
	}
	if c := e.board(t, owner, editable.ID).Cards("col3"); len(c) != 1 {
		t.Fatalf("editable board not moved: %+v", c)
	}
}

func TestWorkspaceScheduleRulePostsToChannel(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin, "Nhóm")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin, ws.ID, admin.ID, 0); err != nil {
		t.Fatal(err)
	}
	e.f.channels = []channels.Channel{{ID: 1, Name: "Cả đội"}}
	weekly := Trigger{Type: TriggerSchedule, Every: "weekly", Weekday: 1, At: "09:00"}
	if _, err := e.svc.Create(ctx, admin, Rule{Name: "x", WorkspaceID: ws.ID, Trigger: weekly,
		Actions: []Action{{Type: ActNotify, Users: []int64{admin.ID}, Text: "x"}}}); err == nil {
		t.Fatal("a workspace schedule rule notified without a page")
	}
	r, err := e.svc.Create(ctx, admin, Rule{Name: "Thứ hai", WorkspaceID: ws.ID, Trigger: weekly,
		Actions: []Action{{Type: ActPostChannel, ChannelID: 1, Text: "Tuần mới, {{weekday}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 12, 21, 9, 5, 0, 0, Zone)
	e.svc.Tick(ctx, e.now)
	e.drain(t)
	if runs := e.runs(t, admin.ID, r.ID); len(runs) != 1 || runs[0].Status != StatusOK || len(e.f.posts) != 1 || e.f.posts[0] != "Tuần mới, Thứ hai" {
		t.Fatalf("runs %+v posts %+v", runs, e.f.posts)
	}
}

func TestNotifyAndChannelNeedEditOnTheTriggerPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	viewer := e.user(t, "viewer@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin, "Nhóm")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []int64{admin.ID, viewer.ID} {
		if err := e.ps.AddWorkspaceMember(ctx, admin, ws.ID, u, 0); err != nil {
			t.Fatal(err)
		}
	}
	e.f.channels = []channels.Channel{{ID: 1, Name: "Cả đội"}}
	p := e.page(t, admin, tasks.Kind.Name, "Bảng", `{"cards":[{"column":0,"title":"A"}]}`)
	if err := e.ps.MoveToWorkspace(ctx, admin, p.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, admin, p.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	for _, a := range []Action{{Type: ActNotify, Users: []int64{admin.ID}, Text: "x"}, {Type: ActPostChannel, ChannelID: 1, Text: "x"}} {
		if _, err := e.svc.Create(ctx, viewer, Rule{Name: "x", PageID: p.ID, Trigger: Trigger{Type: events.TaskCreated}, Actions: []Action{a}}); err == nil {
			t.Errorf("view-only owner created a %s rule on the page", a.Type)
		}
	}
	r, err := e.svc.Create(ctx, viewer, Rule{Name: "Báo", WorkspaceID: ws.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActNotify, Users: []int64{admin.ID}, Text: "Thẻ {{card_title}}"}, {Type: ActPostChannel, ChannelID: 1, Text: "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: p.ID, Data: map[string]any{"card_id": "card1", "card_title": "A"}})
	e.drain(t)
	if runs := e.runs(t, viewer.ID, r.ID); len(runs) != 1 || runs[0].Status != StatusError {
		t.Fatalf("runs = %+v", runs)
	}
	if len(e.f.posts) != 0 || len(e.f.notes) != 0 {
		t.Fatalf("posts %v notes %v", e.f.posts, e.f.notes)
	}
}

func TestNotifyToATargetStillNeedsEditOnTheTriggerPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	viewer := e.user(t, "viewer@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin, "Nhóm")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []int64{admin.ID, viewer.ID} {
		if err := e.ps.AddWorkspaceMember(ctx, admin, ws.ID, u, 0); err != nil {
			t.Fatal(err)
		}
	}
	trigger := e.page(t, admin, tasks.Kind.Name, "Bảng", "")
	target := e.page(t, viewer, tasks.Kind.Name, "Của tôi", "")
	for _, p := range []pages.Page{trigger, target} {
		if err := e.ps.MoveToWorkspace(ctx, admin, p.ID, ws.ID, ""); err != nil && p.ID == trigger.ID {
			t.Fatal(err)
		}
	}
	if err := e.ps.SetShare(ctx, admin, trigger.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.Create(ctx, viewer, Rule{Name: "Báo", WorkspaceID: ws.ID, Trigger: Trigger{Type: events.TaskCreated},
		Actions: []Action{{Type: ActNotify, PageID: target.ID, Users: []int64{viewer.ID}, Text: "Thẻ {{card_title}}"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Publish(events.Event{Type: events.TaskCreated, PageID: trigger.ID, Data: map[string]any{"card_id": "c1", "card_title": "Lương"}})
	e.drain(t)
	if len(e.f.notes) != 0 {
		t.Fatalf("notified from a view-only trigger page: %+v", e.f.notes)
	}
	if runs := e.runs(t, viewer.ID, r.ID); len(runs) != 1 || runs[0].Status == StatusOK {
		t.Fatalf("runs = %+v", runs)
	}
}

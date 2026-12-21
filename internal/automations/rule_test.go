package automations

import (
	"context"
	"errors"
	"testing"

	"teampages/internal/events"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestRenderIsPlainSubstitution(t *testing.T) {
	p := map[string]string{"card_title": "Sửa lỗi {{rule}}", "rule": "R"}
	cases := map[string]string{
		"Việc: {{card_title}}":         "Việc: Sửa lỗi {{rule}}",
		"{{ card_title }}/{{missing}}": "Sửa lỗi {{rule}}/",
		"{{CARD_TITLE}} {{x-y}}":       "{{CARD_TITLE}} {{x-y}}",
		"không có trường":              "không có trường",
	}
	for in, want := range cases {
		if got := render(in, p); got != want {
			t.Errorf("render(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConditions(t *testing.T) {
	p := map[string]string{"to_column_title": "Xong", "card_title": "Báo cáo quý"}
	cases := []struct {
		c    []Condition
		want bool
	}{
		{nil, true},
		{[]Condition{{Field: "to_column_title", Op: "equals", Value: " xong "}}, true},
		{[]Condition{{Field: "to_column_title", Op: "equals", Value: "Đang làm"}}, false},
		{[]Condition{{Field: "card_title", Op: "contains", Value: "BÁO CÁO"}}, true},
		{[]Condition{{Field: "card_title", Op: "contains", Value: "báo"}, {Field: "missing", Op: "equals", Value: "x"}}, false},
		{[]Condition{{Field: "missing", Op: "equals", Value: ""}}, true},
	}
	for i, c := range cases {
		if got := matches(c.c, p); got != c.want {
			t.Errorf("case %d: %v", i, got)
		}
	}
}

func TestCreateValidatesRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	other := e.user(t, "other@example.com")
	board := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	private := e.page(t, other, sheet.Kind.Name, "Riêng", "")
	ok := Rule{Name: "Quy tắc", PageID: board.ID, Trigger: Trigger{Type: events.TaskMoved},
		Actions: []Action{{Type: ActNotify, Users: []int64{owner.ID}, Text: "{{card_title}}"}}}
	bad := map[string]func(r *Rule){
		"no name":        func(r *Rule) { r.Name = " " },
		"no scope":       func(r *Rule) { r.PageID = "" },
		"both scopes":    func(r *Rule) { r.WorkspaceID = 1 },
		"bad trigger":    func(r *Rule) { r.Trigger.Type = "page.deleted" },
		"no actions":     func(r *Rule) { r.Actions = nil },
		"bad action":     func(r *Rule) { r.Actions[0].Type = "delete_page" },
		"keyword":        func(r *Rule) { r.Trigger = Trigger{Type: TriggerComment} },
		"schedule time":  func(r *Rule) { r.Trigger = Trigger{Type: TriggerSchedule, Every: "daily", At: "25:00"} },
		"schedule every": func(r *Rule) { r.Trigger = Trigger{Type: TriggerSchedule, Every: "hourly", At: "09:00"} },
		"bad condition":  func(r *Rule) { r.Conditions = []Condition{{Field: "card_title", Op: "regex", Value: "x"}} },
		"private target": func(r *Rule) {
			r.Actions = []Action{{Type: ActAppendRow, PageID: private.ID, Cells: []Cell{{Col: "A", Value: "x"}}}}
		},
		"row col": func(r *Rule) {
			r.Actions = []Action{{Type: ActAppendRow, PageID: board.ID, Cells: []Cell{{Col: "A1", Value: "x"}}}}
		},
		"card no board": func(r *Rule) { r.Actions = []Action{{Type: ActCreateCard, Title: "x"}} },
		"no channel":    func(r *Rule) { r.Actions = []Action{{Type: ActPostChannel, ChannelID: 9, Text: "x"}} },
	}
	for name, mutate := range bad {
		r := ok
		r.Actions = append([]Action(nil), ok.Actions...)
		mutate(&r)
		if _, err := e.svc.Create(ctx, owner, r); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := e.svc.Create(ctx, owner, Rule{Name: "x", PageID: private.ID, Trigger: ok.Trigger, Actions: ok.Actions}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("rule on a page the owner cannot view: %v", err)
	}
	got, err := e.svc.Create(ctx, owner, ok)
	if err != nil || got.ID == 0 || !got.Enabled || got.PageTitle != "Bảng" {
		t.Fatalf("Create = %+v, %v", got, err)
	}
	if _, err := e.svc.Get(ctx, other.ID, got.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("other user reads the rule: %v", err)
	}
	list, err := e.svc.List(ctx, owner.ID)
	if err != nil || len(list) != 1 || list[0].Actions[0].Text != "{{card_title}}" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	got.Name = "Đổi tên"
	if upd, err := e.svc.Update(ctx, owner, got.ID, got); err != nil || upd.Name != "Đổi tên" {
		t.Fatalf("Update = %+v, %v", upd, err)
	}
	if err := e.svc.Delete(ctx, other.ID, got.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("other user deletes: %v", err)
	}
	if err := e.svc.Delete(ctx, owner.ID, got.ID); err != nil {
		t.Fatal(err)
	}
}

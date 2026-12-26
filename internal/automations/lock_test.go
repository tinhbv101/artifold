package automations

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/events"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestRulesLeaveALockedPageAloneAndLogIt(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		act        func(src, dst pages.Page) Action
		onSource   bool
	}{
		{"new card", tasks.Kind.Name, func(_, dst pages.Page) Action {
			return Action{Type: ActCreateCard, PageID: dst.ID, Column: "Đang làm", Title: "Kiểm tra"}
		}, false},
		{"moved card", tasks.Kind.Name, func(_, _ pages.Page) Action { return Action{Type: ActMoveCard, Column: "Xong"} }, true},
		{"new row", sheet.Kind.Name, func(_, dst pages.Page) Action {
			return Action{Type: ActAppendRow, PageID: dst.ID, Cells: []Cell{{Col: "A", Value: "{{card_title}}"}}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			owner := e.user(t, "owner@example.com")
			src := e.page(t, owner, tasks.Kind.Name, "Nguồn", twoCards)
			dst := e.page(t, owner, tc.kind, "Đích", "")
			r, err := e.svc.Create(ctx, owner, Rule{Name: "Chuyển", PageID: src.ID, Trigger: Trigger{Type: events.TaskMoved}, Actions: []Action{tc.act(src, dst)}})
			if err != nil {
				t.Fatal(err)
			}
			target := dst
			if tc.onSource {
				target = src
			}
			content := func() string {
				v, err := e.live.View(ctx, owner.ID, target.ID, target.LiveKind)
				if err != nil {
					t.Fatal(err)
				}
				var b strings.Builder
				for _, rec := range v.Records {
					b.WriteString(rec.Coll + rec.ID + string(rec.Data))
				}
				return b.String()
			}
			fire := func() []Run {
				e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: src.ID, ActorID: owner.ID, At: e.now,
					Data: map[string]any{"card_id": "card1", "card_title": "Viết báo cáo", "to_column_title": "Đang làm"}})
				e.drain(t)
				return e.runs(t, owner.ID, r.ID)
			}
			before := content()
			if err := e.ps.Lock(ctx, owner, target.ID); err != nil {
				t.Fatal(err)
			}
			if runs := fire(); len(runs) != 1 || runs[0].Status == StatusOK || !strings.Contains(runs[0].Error, "đã chốt") {
				t.Errorf("runs = %+v", runs)
			}
			if content() != before {
				t.Error("the rule changed a locked page")
			}
			if err := e.ps.Unlock(ctx, owner, target.ID); err != nil {
				t.Fatal(err)
			}
			if runs := fire(); len(runs) != 2 || runs[0].Status != StatusOK {
				t.Errorf("runs after unlocking = %+v", runs)
			}
			if content() == before {
				t.Error("the rule changes nothing on an open page either")
			}
		})
	}
}

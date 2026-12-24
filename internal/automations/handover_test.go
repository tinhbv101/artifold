package automations

import (
	"context"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func (e *env) handOver(t *testing.T, from, to auth.User, id string, keep pages.Role) {
	t.Helper()
	req := pages.HandoverRequest{IDs: []string{id}, To: to.Email, Keep: keep}
	h, err := e.ps.PlanHandover(context.Background(), from, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Confirm = h.Hash
	if _, err := e.ps.HandOver(context.Background(), from, req); err != nil {
		t.Fatal(err)
	}
}

func TestARuleOfTheOldOwnerFollowsTheirRoleAfterAHandover(t *testing.T) {
	for keep, runs := range map[pages.Role]bool{pages.RoleEdit: true, pages.RoleView: false, pages.RoleNone: false} {
		t.Run(keep.String(), func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			owner, heir := e.user(t, "owner@example.com"), e.user(t, "heir@example.com")
			board := e.page(t, owner, tasks.Kind.Name, "Bảng", twoCards)
			before := len(e.board(t, owner, board.ID).Cards("col2"))
			r, err := e.svc.Create(ctx, owner, Rule{Name: "Theo dõi", PageID: board.ID, Trigger: Trigger{Type: events.TaskMoved},
				Actions: []Action{{Type: ActCreateCard, PageID: board.ID, Column: "Đang làm", Title: "Kiểm tra"}}})
			if err != nil {
				t.Fatal(err)
			}
			e.handOver(t, owner, heir, board.ID, keep)
			e.svc.Publish(events.Event{Type: events.TaskMoved, PageID: board.ID, At: e.now, Data: map[string]any{"card_id": "card1"}})
			e.drain(t)
			if got := len(e.board(t, heir, board.ID).Cards("col2")) > before; got != runs {
				t.Errorf("the rule wrote = %v, want %v", got, runs)
			}
			got, err := e.svc.Get(ctx, owner.ID, r.ID)
			if err != nil || (got.Paused == "") != runs {
				t.Errorf("paused = %q %v", got.Paused, err)
			}
		})
	}
}

package webhooks

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live/sheet"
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

func TestWebhooksOfTheOldOwnerFollowTheirRoleAfterAHandover(t *testing.T) {
	for _, c := range []struct {
		keep pages.Role
		in   int
		out  int
	}{{pages.RoleEdit, http.StatusOK, 1}, {pages.RoleView, http.StatusForbidden, 1}, {pages.RoleNone, http.StatusForbidden, 0}} {
		t.Run(c.keep.String(), func(t *testing.T) {
			rc := newReceiver(t, 0)
			e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
			ctx := context.Background()
			owner, heir := e.user(t, "owner@example.com"), e.user(t, "heir@example.com")
			p := e.page(t, owner, sheet.Kind.Name, "Số liệu", "")
			_, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "Cảm biến", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL, []string{events.PageVersioned}); err != nil {
				t.Fatal(err)
			}
			e.handOver(t, owner, heir, p.ID, c.keep)
			if w := e.post(tok, `{"v":1}`, "198.51.100.1"); w.Code != c.in {
				t.Errorf("incoming = %d, want %d", w.Code, c.in)
			}
			runOnce(t, e, events.Event{Type: events.PageVersioned, PageID: p.ID, At: e.now})
			if n := len(rc.got()); n != c.out {
				t.Errorf("%d deliveries, want %d", n, c.out)
			}
		})
	}
}

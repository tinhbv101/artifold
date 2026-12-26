package webhooks

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/ai"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
)

func TestIncomingIsRefusedByALockedPageAndLogged(t *testing.T) {
	for kind, m := range map[string]Mapping{
		sheet.Kind.Name: {Columns: []ColumnMap{{Col: "A", Path: "v"}}},
		tasks.Kind.Name: {Title: "v"},
	} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t, nil, ai.Guard{})
			ctx := context.Background()
			owner := e.user(t, "owner@example.com")
			seed := ""
			if kind == tasks.Kind.Name {
				seed, m.Column = `{"columns":[{"title":"Mới"}]}`, "Mới"
			}
			p := e.page(t, owner, kind, "Số liệu", seed)
			in, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "Cảm biến", m)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.live.View(ctx, owner.ID, p.ID, kind); err != nil {
				t.Fatal(err)
			}
			if err := e.ps.Lock(ctx, owner, p.ID); err != nil {
				t.Fatal(err)
			}
			before := len(e.records(t, p.ID))
			if w := e.post(tok, `{"v":"1"}`, "198.51.100.1"); w.Code != http.StatusLocked {
				t.Errorf("locked = %d %s", w.Code, w.Body)
			}
			if n := len(e.records(t, p.ID)); n != before {
				t.Errorf("a locked page went from %d to %d records", before, n)
			}
			if log, _ := e.svc.Deliveries(ctx, owner.ID, "in", in.ID); len(log) != 1 || log[0].OK || log[0].Status != http.StatusLocked {
				t.Errorf("log = %+v", log)
			}
			if err := e.ps.Unlock(ctx, owner, p.ID); err != nil {
				t.Fatal(err)
			}
			if w := e.post(tok, `{"v":"1"}`, "198.51.100.1"); w.Code != http.StatusOK {
				t.Errorf("after unlocking = %d %s", w.Code, w.Body)
			}
		})
	}
}

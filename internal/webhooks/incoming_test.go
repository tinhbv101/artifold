package webhooks

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/events"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

func cell(t *testing.T, e *env, pageID string, row, col int) any {
	t.Helper()
	g := sheet.Load(e.records(t, pageID))
	if len(g.Tabs()) == 0 {
		return nil
	}
	tab := g.Tabs()[0].ID
	r, _ := g.RowID(tab, row)
	c, _ := g.ColID(tab, col)
	return g.Input(r, c)
}

func TestIncomingSheetAppendsTextRow(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "Đơn hàng", "")
	in, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "Cửa hàng", Mapping{Columns: []ColumnMap{{Col: "A", Path: "order.id"}, {Col: "B", Path: "note"}}})
	if err != nil {
		t.Fatal(err)
	}
	if in.Target != TargetSheet || !validToken(tok) {
		t.Fatalf("hook = %+v %q", in, tok)
	}
	for i, body := range []string{`{"order":{"id":7},"note":"=HYPERLINK(\"x\")"}`, `{"order":{"id":8},"note":"Giao gấp"}`} {
		if w := e.post(tok, body, "198.51.100.1"); w.Code != http.StatusOK {
			t.Fatalf("post %d: %d %s", i, w.Code, w.Body)
		}
	}
	if got := cell(t, e, p.ID, 1, 1); got != "'7" {
		t.Errorf("A1 = %v", got)
	}
	if got := cell(t, e, p.ID, 1, 2); got != `'=HYPERLINK("x")` {
		t.Errorf("B1 = %v, want text", got)
	}
	if got := cell(t, e, p.ID, 2, 2); got != "'Giao gấp" {
		t.Errorf("B2 = %v", got)
	}
	log, err := e.svc.Deliveries(ctx, owner.ID, "in", in.ID)
	if err != nil || len(log) != 2 || !log[0].OK || log[0].Status != http.StatusOK {
		t.Fatalf("log = %+v %v", log, err)
	}
}

func TestIncomingTaskCard(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	viewer := e.user(t, "viewer@example.com")
	e.user(t, "stranger@example.com")
	p := e.page(t, owner, tasks.Kind.Name, "Hỗ trợ", `{"columns":[{"title":"Mới"},{"title":"Đang làm"}],"labels":[{"name":"Gấp","color":"pink"}]}`)
	if err := e.ps.SetShare(ctx, owner, p.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	in, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "Hỗ trợ khách", Mapping{Column: "đang làm", Title: "ticket.subject", Desc: "ticket.body",
		Assignee: "ticket.to", Due: "ticket.due", Labels: "ticket.tags"})
	if err != nil {
		t.Fatal(err)
	}
	if in.Target != TargetTasks {
		t.Fatalf("target = %s", in.Target)
	}
	body := `{"ticket":{"subject":"Máy in hỏng","body":"Tầng 3","to":["viewer@example.com","stranger@example.com","nobody@example.com"],"due":"2026-12-24T09:00:00+07:00","tags":"gấp, khác"}}`
	w := e.post(tok, body, "198.51.100.1")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "@example.com") {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	if log, _ := e.svc.Deliveries(ctx, owner.ID, "in", in.ID); len(log) != 1 || strings.Contains(log[0].Detail, "@") || !strings.Contains(log[0].Detail, "2 người") {
		t.Fatalf("log = %+v", log)
	}
	b := tasks.Load(e.records(t, p.ID))
	cols := b.Columns()
	cards := b.Cards(cols[1].ID)
	if len(cards) != 1 || len(b.Cards(cols[0].ID)) != 0 {
		t.Fatalf("cards = %+v", cards)
	}
	c := cards[0]
	if c.Title != "Máy in hỏng" || doc.PlainText(c.Desc) != "Tầng 3" || c.Due != "2026-12-24" {
		t.Errorf("card = %+v", c)
	}
	if len(c.Assignees) != 1 || c.Assignees[0] != viewer.ID {
		t.Errorf("assignees = %v, want only the member who can view", c.Assignees)
	}
	if len(c.Labels) != 1 {
		t.Errorf("labels = %v", c.Labels)
	}
	if w := e.post(tok, `{"ticket":{}}`, "198.51.100.1"); w.Code != http.StatusOK {
		t.Fatalf("untitled: %d %s", w.Code, w.Body)
	}
	if got := tasks.Load(e.records(t, p.ID)).Cards(cols[1].ID); len(got) != 2 || got[1].Title != defaultCardTitle || got[1].At <= got[0].At {
		t.Errorf("second card = %+v", got)
	}
}

func TestIncomingPausesWhenCreatorLosesAccess(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	editor := e.user(t, "editor@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "Số liệu", "")
	if err := e.ps.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	in, tok, err := e.svc.CreateIncoming(ctx, editor, p.ID, "Cảm biến", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if w := e.post(tok, `{"v":1}`, "198.51.100.1"); w.Code != http.StatusForbidden {
		t.Fatalf("after losing edit: %d %s", w.Code, w.Body)
	}
	list, _ := e.svc.ListIncoming(ctx, editor.ID)
	if len(list) != 1 || list[0].Paused == "" {
		t.Fatalf("hook not paused: %+v", list)
	}
	if got := cell(t, e, p.ID, 1, 1); got != nil {
		t.Errorf("paused hook wrote %v", got)
	}
	if err := e.svc.ResumeIncoming(ctx, editor.ID, in.ID); err == nil {
		t.Error("resumed without edit access")
	}
	if err := e.ps.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if w := e.post(tok, `{"v":1}`, "198.51.100.1"); w.Code != http.StatusForbidden {
		t.Fatalf("paused hook ran: %d", w.Code)
	}
	if err := e.svc.ResumeIncoming(ctx, editor.ID, in.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.post(tok, `{"v":1}`, "198.51.100.1"); w.Code != http.StatusOK {
		t.Fatalf("after resume: %d %s", w.Code, w.Body)
	}
	log, _ := e.svc.Deliveries(ctx, editor.ID, "in", in.ID)
	if len(log) != 3 || log[2].OK || log[0].Status != http.StatusOK {
		t.Fatalf("log = %+v", log)
	}
	if _, err := e.svc.Deliveries(ctx, owner.ID, "in", in.ID); err == nil {
		t.Error("another user read the delivery log")
	}
}

func TestIncomingRejects(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	_, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "x", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		tok, body string
		code      int
	}{
		{NewToken(), `{}`, http.StatusNotFound},
		{"short", `{}`, http.StatusNotFound},
		{tok, `{"v":`, http.StatusBadRequest},
		{tok, `{"v":"` + strings.Repeat("x", MaxPayloadBytes) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		if w := e.post(c.tok, c.body, "198.51.100.1"); w.Code != c.code {
			t.Errorf("%.20s: %d, want %d", c.body, w.Code, c.code)
		}
	}
	doc := e.page(t, owner, "doc", "D", "")
	if _, _, err := e.svc.CreateIncoming(ctx, owner, doc.ID, "x", Mapping{Title: "t"}); err == nil {
		t.Error("doc page accepted as a target")
	}
	other := e.user(t, "other@example.com")
	if _, _, err := e.svc.CreateIncoming(ctx, other, p.ID, "x", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}}); err == nil {
		t.Error("non-member created a hook")
	}
}

func TestIncomingRateLimits(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	_, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "x", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}})
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return e.now }
	e.svc.perToken, e.svc.perIP = ratelimit.New(2, time.Minute, now), ratelimit.New(3, time.Minute, now)
	codes := []int{}
	for _, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		codes = append(codes, e.post(tok, `{"v":1}`, ip).Code)
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("per token codes = %v", codes)
	}
	for range 2 {
		e.post(NewToken(), `{}`, "198.51.100.9")
	}
	if w := e.post(NewToken(), `{}`, "198.51.100.9"); w.Code != http.StatusNotFound {
		t.Fatalf("3rd from ip = %d", w.Code)
	}
	if w := e.post(tok, `{}`, "198.51.100.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th from ip = %d, want 429 before the token lookup", w.Code)
	}
}

func TestRotateRevokeAndLogCap(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "S", "")
	in, tok, err := e.svc.CreateIncoming(ctx, owner, p.ID, "x", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}})
	if err != nil {
		t.Fatal(err)
	}
	other := e.user(t, "other@example.com")
	if _, err := e.svc.RotateIncoming(ctx, other.ID, in.ID); err == nil {
		t.Error("other user rotated")
	}
	tok2, err := e.svc.RotateIncoming(ctx, owner.ID, in.ID)
	if err != nil || tok2 == tok {
		t.Fatal(err)
	}
	if w := e.post(tok, `{}`, "198.51.100.1"); w.Code != http.StatusNotFound {
		t.Errorf("old token: %d", w.Code)
	}
	for i := range maxLog + 5 {
		if err := e.svc.logDelivery(ctx, "in", in.ID, "in", 200, true, 1, json.Number(string(rune('0'+i%10))).String()); err != nil {
			t.Fatal(err)
		}
	}
	if log, _ := e.svc.Deliveries(ctx, owner.ID, "in", in.ID); len(log) != maxLog {
		t.Errorf("log len = %d", len(log))
	}
	if err := e.svc.DeleteIncoming(ctx, owner.ID, in.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.post(tok2, `{}`, "198.51.100.1"); w.Code != http.StatusNotFound {
		t.Errorf("deleted hook: %d", w.Code)
	}
}

func TestHookListsHideTitlesAfterLostAccess(t *testing.T) {
	e := newEnv(t, nil, ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	editor := e.user(t, "editor@example.com")
	p := e.page(t, owner, sheet.Kind.Name, "Lương bí mật", "")
	if err := e.ps.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.CreateIncoming(ctx, editor, p.ID, "Cảm biến", Mapping{Columns: []ColumnMap{{Col: "A", Path: "v"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.CreateOutgoing(ctx, editor, p.ID, 0, "https://203.0.113.9/hook", []string{events.PageVersioned}); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.RemoveShare(ctx, owner, p.ID, editor.Email); err != nil {
		t.Fatal(err)
	}
	ins, err := e.svc.ListIncoming(ctx, editor.ID)
	if err != nil || len(ins) != 1 || strings.Contains(ins[0].PageTitle, "Lương") {
		t.Fatalf("incoming = %+v %v", ins, err)
	}
	outs, err := e.svc.ListOutgoing(ctx, editor.ID)
	if err != nil || len(outs) != 1 || strings.Contains(outs[0].PageTitle, "Lương") {
		t.Fatalf("outgoing = %+v %v", outs, err)
	}
	if ins, _ := e.svc.ListIncoming(ctx, owner.ID); len(ins) != 0 {
		t.Fatalf("owner sees the editor's hooks: %+v", ins)
	}
}

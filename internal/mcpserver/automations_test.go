package mcpserver

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestAutomationTools(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{tasks.Kind}
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, live.Markers(kinds), time.Now)
	ls := live.NewStore(d, time.Now)
	boards := live.NewServer(ls, live.NewHub(), liveAccess{ps, store}, []byte("k"), kinds, time.Now)
	h := &handler{svc: ps, boards: boards, users: store, appOrigin: appOrigin}
	WithAutomations(automations.New(automations.Deps{DB: d, Pages: ps, Live: boards, Users: store, AppOrigin: appOrigin, Now: time.Now}))(h)
	if err := store.AddAllowed(ctx, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	u, _ := store.UpsertUser(ctx, "a@example.com", "A", "")
	p, err := ps.Create(ctx, u, "Việc", templates.Shell(tasks.Kind.Name, "Việc", nil))
	if err != nil {
		t.Fatal(err)
	}
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &mcpauth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10)}}}
	rule := automations.Rule{Name: "Chuyển", PageID: p.ID, Trigger: automations.Trigger{Type: "task.created"},
		Actions: []automations.Action{{Type: automations.ActMoveCard, Column: "Đang làm"}}}
	_, out, err := h.automationWrite(ctx, req, AutomationWriteIn{Action: "create", Rule: &rule})
	if err != nil || out.Rule == nil || out.Rule.ID == 0 {
		t.Fatalf("create = %+v %v", out, err)
	}
	id := out.Rule.ID
	if _, _, err := h.automationWrite(ctx, req, AutomationWriteIn{Action: "create", Rule: &automations.Rule{Name: "x", PageID: p.ID}}); err == nil {
		t.Error("invalid rule accepted")
	}
	if _, _, err := h.automationWrite(ctx, req, AutomationWriteIn{Action: "disable", ID: id}); err != nil {
		t.Fatal(err)
	}
	_, list, err := h.automationsTool(ctx, req, AutomationsIn{})
	if err != nil || len(list.Rules) != 1 || list.Rules[0].Enabled || len(list.Triggers) == 0 {
		t.Fatalf("list = %+v %v", list, err)
	}
	_, runs, err := h.automationsTool(ctx, req, AutomationsIn{ID: id})
	if err != nil || runs.Runs == nil {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	if _, _, err := h.automationWrite(ctx, req, AutomationWriteIn{Action: "delete", ID: id}); err != nil {
		t.Fatal(err)
	}
}

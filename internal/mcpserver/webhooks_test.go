package mcpserver

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/calfeed"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/webhooks"
)

func TestWebhookAndCalendarTools(t *testing.T) {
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
	sealer, _ := notion.NewSealer([]byte("test signing key"))
	h := &handler{svc: ps, boards: boards, users: store, appOrigin: appOrigin}
	WithWebhooks(webhooks.New(webhooks.Deps{DB: d, Pages: ps, Live: boards, Users: store, Sealer: sealer, Guard: ai.Guard{}, AppOrigin: appOrigin, Now: time.Now}),
		calfeed.New(calfeed.Deps{DB: d, Pages: ps, Snapshot: ls.Snapshot, AppOrigin: appOrigin, Now: time.Now}))(h)
	if err := store.AddAllowed(ctx, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	u, _ := store.UpsertUser(ctx, "a@example.com", "A", "")
	p, err := ps.Create(ctx, u, "Việc", templates.Shell(tasks.Kind.Name, "Việc", nil))
	if err != nil {
		t.Fatal(err)
	}
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &mcpauth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10)}}}
	_, out, err := h.webhooksTool(ctx, req, WebhooksIn{Action: "create_incoming", PageID: p.ID, Name: "Biểu mẫu", Mapping: &webhooks.Mapping{Title: "title"}})
	if err != nil || !strings.HasPrefix(out.URL, appOrigin+"/hooks/in/") || out.Incoming == nil {
		t.Fatalf("create_incoming = %+v %v", out, err)
	}
	if _, _, err := h.webhooksTool(ctx, req, WebhooksIn{Action: "create_outgoing", PageID: p.ID, URL: "http://203.0.113.5/x", Events: []string{"task.moved"}}); err == nil {
		t.Error("http url accepted")
	}
	_, out, err = h.webhooksTool(ctx, req, WebhooksIn{Action: "create_outgoing", PageID: p.ID, URL: "https://203.0.113.5/x", Events: []string{"task.moved"}})
	if err != nil || !strings.HasPrefix(out.Secret, "whsec_") {
		t.Fatalf("create_outgoing = %+v %v", out, err)
	}
	_, out, err = h.webhooksTool(ctx, req, WebhooksIn{Action: "list"})
	if err != nil || len(out.IncomingHooks) != 1 || len(out.OutgoingHooks) != 1 || out.URL != "" || out.Secret != "" {
		t.Fatalf("list = %+v %v", out, err)
	}
	if _, _, err := h.webhooksTool(ctx, req, WebhooksIn{Action: "nope"}); err == nil {
		t.Error("unknown action accepted")
	}
	_, cal, err := h.calendarTool(ctx, req, CalendarIn{Action: "rotate"})
	if err != nil || !strings.HasSuffix(cal.URL, ".ics") || !cal.Feed.On {
		t.Fatalf("rotate = %+v %v", cal, err)
	}
	_, cal, err = h.calendarTool(ctx, req, CalendarIn{Action: "set_pinned", PinnedBoards: true})
	if err != nil || !cal.Feed.PinnedBoards || cal.URL != "" {
		t.Fatalf("set_pinned = %+v %v", cal, err)
	}
}

package mcpserver

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live/dashboard"
)

func TestMCP_ANewLinkIsNeverOnWithoutWhatWasAsked(t *testing.T) {
	e := newEnv(t)
	u, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	at := time.Now().Add(24 * time.Hour).Format(time.RFC3339)
	for _, cancelled := range []bool{true, false} {
		var pub PublishOut
		mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "public_link", Arguments: PublicLinkIn{ID: pub.ID, Enabled: true, Password: "mật khẩu 1", OpensAt: &at}})
		}()
		look := func() bool {
			o, err := e.pages.PublicLinkOptions(context.Background(), u, pub.ID)
			if err != nil {
				t.Fatal(err)
			}
			if o.Token != "" && (!o.HasPassword || o.OpensAt.IsZero()) {
				t.Errorf("cancelled %v: the link is on without its password and opening time: %+v", cancelled, o)
				return true
			}
			return o.Token != ""
		}
		start := time.Now()
		for !look() && time.Since(start) < 20*time.Second {
			if cancelled && time.Since(start) > 15*time.Millisecond {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if cancelled {
			cancel()
		}
		<-done
		time.Sleep(300 * time.Millisecond)
		if on := look(); !on && !cancelled {
			t.Error("the link was not turned on")
		}
		cancel()
	}
}

func TestMCP_ALinkSwitchedOffMeanwhileStaysOffUnlessAsked(t *testing.T) {
	e := newEnv(t)
	u, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var src, dash PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Sổ quỹ", Files: append(site(sheetShell), FileIn{Path: "sheet.json", Content: `[{"set":"A1","input":4}]`})}, &src)
	mustCall(t, cs, "publish", PublishIn{Title: "Báo cáo", Files: site(dashboardShell)}, &dash)
	on := true
	mustCall(t, cs, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{
		{AddCard: &DashboardCardIn{Type: "kpi", Source: &dashboard.Source{Page: src.ID, Kind: "sheet", Range: "A1", Agg: "sum"}}},
		{Settings: &DashboardSettingsIn{PublicData: &on}},
	}}, nil)
	for i := range 80 {
		if _, err := e.pages.EnablePublicLink(context.Background(), u, dash.ID); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "public_link", Arguments: PublicLinkIn{ID: dash.ID, Enabled: true, GuestComments: &on}})
		})
		wg.Go(func() {
			time.Sleep(time.Duration(i*25) * time.Microsecond)
			if err := e.pages.DisablePublicLink(context.Background(), u, dash.ID); err != nil {
				t.Error(err)
			}
		})
		wg.Wait()
		if tok, err := e.pages.PublicLink(context.Background(), u, dash.ID); err != nil || tok != "" {
			t.Fatalf("round %d: the link came back on and nobody was asked (%v)", i, err)
		}
	}
}

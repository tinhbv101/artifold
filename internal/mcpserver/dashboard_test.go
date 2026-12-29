package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const dashboardShell = `<link rel="stylesheet" href="_rt/dashboard@1.css"><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script>` +
	`<script src="_rt/sheet-extras@1.js" defer></script><script src="_rt/dashboard@1.js" defer></script><div id="dashboard"></div>`

func TestDashboardReadWrite(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, oKey := e.user(t, "a@example.com")
	_, edKey := e.user(t, "editor@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	os, es, vs := e.session(t, oKey), e.session(t, edKey), e.session(t, vKey)
	var src, dash PublishOut
	mustCall(t, os, "publish", PublishIn{Title: "Số liệu", Files: append(site(sheetShell), FileIn{Path: "sheet.json", Content: `[{"set":"A1","inputs":[[4],[6]]}]`})}, &src)
	mustCall(t, os, "publish", PublishIn{Title: "Bảng điều khiển", Files: site(dashboardShell)}, &dash)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.pages.SetShare(ctx, owner, dash.ID, "editor@example.com", pages.RoleEdit))
	must(e.pages.SetShare(ctx, owner, dash.ID, "viewer@example.com", pages.RoleView))
	must(e.pages.SetShare(ctx, owner, src.ID, "editor@example.com", pages.RoleView))

	var w DashboardWriteOut
	mustCall(t, es, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{
		{AddCard: &DashboardCardIn{Type: "text", Title: ptr("Giới thiệu"), Text: ptr("Xin **chào**")}},
		{AddCard: &DashboardCardIn{Type: "kpi", Title: ptr("Tổng"), Source: &dashboard.Source{Page: src.ID, Kind: "sheet", Range: "A1:A2", Agg: "sum"}}},
		{AddCard: &DashboardCardIn{Type: "chart", X: iptr(4), Y: iptr(0), W: iptr(8), H: iptr(4), Source: &dashboard.Source{Page: src.ID, Kind: "sheet", Range: "A1:A2", Chart: "bar"}}},
	}}, &w)
	if len(w.IDs) != 3 {
		t.Fatalf("ids = %v", w.IDs)
	}
	var rd DashboardReadOut
	mustCall(t, es, "dashboard_read", DashboardReadIn{ID: dash.ID}, &rd)
	if len(rd.Cards) != 3 || rd.PublicData {
		t.Fatalf("read = %+v", rd)
	}
	byID := map[string]DashboardCardOut{}
	for _, c := range rd.Cards {
		byID[c.ID] = c
	}
	text, kpi := byID[w.IDs[0]], byID[w.IDs[1]]
	if text.Text != "Xin **chào**" || text.W != 12 || kpi.Y < text.Y+text.H || kpi.Source == nil {
		t.Fatalf("cards = %+v", rd.Cards)
	}
	if v := rd.Data[w.IDs[1]].Value; v == nil || *v != 10 {
		t.Fatalf("editor kpi = %+v", rd.Data[w.IDs[1]])
	}
	if s := rd.Data[w.IDs[2]].Series; len(s) != 1 || len(s[0].Values) != 2 {
		t.Fatalf("chart = %+v", rd.Data[w.IDs[2]])
	}
	mustCall(t, vs, "dashboard_read", DashboardReadIn{ID: dash.ID}, &rd)
	if !rd.Data[w.IDs[1]].Denied || rd.Data[w.IDs[1]].Value != nil {
		t.Fatalf("viewer kpi = %+v", rd.Data[w.IDs[1]])
	}

	sheetWrite := func(ops ...sheet.A1Op) {
		t.Helper()
		mustCall(t, os, "sheet_write", SheetWriteIn{ID: src.ID, Ops: ops}, nil)
	}
	sheetWrite(sheet.A1Op{InsertRows: &sheet.Span{At: 1, Count: 1}}, sheet.A1Op{Set: "A1", Input: 100})
	read := func(s *mcp.ClientSession) (*dashboard.Source, dashboard.Result) {
		t.Helper()
		var rd DashboardReadOut
		mustCall(t, s, "dashboard_read", DashboardReadIn{ID: dash.ID}, &rd)
		for _, c := range rd.Cards {
			if c.ID == w.IDs[1] {
				return c.Source, rd.Data[c.ID]
			}
		}
		t.Fatal("no card")
		return nil, dashboard.Result{}
	}
	seen, data := read(es)
	if seen.Range != "A2:A3" || seen.At == nil || seen.At.Range != "A2:A3" || data.Value == nil || *data.Value != 10 {
		t.Fatalf("after a new first row = %+v %+v", seen, data)
	}
	must(e.pages.RemoveShare(ctx, owner, dash.ID, "viewer@example.com"))
	must(e.pages.SetShare(ctx, owner, dash.ID, "viewer@example.com", pages.RoleEdit))
	for _, s := range []*mcp.ClientSession{es, vs} {
		same, _ := read(s)
		mustCall(t, s, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{UpdateCard: &DashboardCardUpdate{ID: w.IDs[1], DashboardCardIn: DashboardCardIn{Source: same}}}}}, nil)
		if _, data := read(es); data.Value == nil || *data.Value != 10 {
			t.Fatalf("after writing back the source as read = %+v", data)
		}
	}
	must(e.pages.SetShare(ctx, owner, dash.ID, "viewer@example.com", pages.RoleView))

	yes := true
	if msg := call(t, es, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{Settings: &DashboardSettingsIn{PublicData: &yes}}}}, nil); !strings.Contains(msg, "chủ bảng điều khiển") {
		t.Errorf("editor turning public data on = %q", msg)
	}
	mustCall(t, os, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{Settings: &DashboardSettingsIn{PublicData: &yes}}}}, nil)
	if msg := call(t, es, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{UpdateCard: &DashboardCardUpdate{ID: w.IDs[1], DashboardCardIn: DashboardCardIn{X: iptr(10), W: iptr(4)}}}}}, nil); msg == "" {
		t.Error("card past the 12th column accepted")
	}
	mustCall(t, es, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{
		{UpdateCard: &DashboardCardUpdate{ID: w.IDs[1], DashboardCardIn: DashboardCardIn{X: iptr(8), W: iptr(4), Title: ptr("Tổng cộng")}}},
		{UpdateCard: &DashboardCardUpdate{ID: w.IDs[2], ClearSource: true}},
		{DeleteCard: w.IDs[0]},
	}}, nil)
	mustCall(t, vs, "dashboard_read", DashboardReadIn{ID: dash.ID}, &rd)
	if len(rd.Cards) != 2 || !rd.PublicData {
		t.Fatalf("after writes = %+v", rd)
	}
	for _, c := range rd.Cards {
		if c.ID == w.IDs[1] && (c.X != 8 || c.Title != "Tổng cộng" || c.Source == nil) || c.ID == w.IDs[2] && c.Source != nil {
			t.Errorf("card = %+v", c)
		}
	}
	if msg := call(t, vs, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{DeleteCard: w.IDs[1]}}}, nil); msg == "" {
		t.Error("viewer wrote the dashboard")
	}
	if msg := call(t, es, "dashboard_read", DashboardReadIn{ID: src.ID}, nil); !strings.Contains(msg, "sheet_read") {
		t.Errorf("reading a sheet as a dashboard = %q", msg)
	}
}

func iptr(n int) *int { return &n }

func TestDashboardReadKeyReadsOnly(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	read := e.scopedKey(t, "read@example.com", apikey.ScopeRead)
	var dash PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Bảng", Files: site(dashboardShell)}, &dash)
	if err := e.pages.SetShare(context.Background(), owner, dash.ID, "read@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	cs := e.session(t, read)
	mustCall(t, cs, "dashboard_read", DashboardReadIn{ID: dash.ID}, nil)
	if msg := call(t, cs, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{{DeleteCard: "x"}}}, nil); !strings.Contains(msg, "read-only") {
		t.Fatalf("dashboard_write with a read key = %q", msg)
	}
}

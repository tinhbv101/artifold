package mcpserver

import (
	"regexp"
	"strings"
	"testing"

	"teampages/internal/live/dashboard"
)

var confirmText = regexp.MustCompile(`confirm: "([0-9a-f]{16})"`)

func TestMCP_DashboardDataNeedsConfirmBeforeItIsPublic(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var src, dash PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Sổ quỹ", Files: append(site(sheetShell), FileIn{Path: "sheet.json", Content: `[{"set":"A1","input":4}]`})}, &src)
	mustCall(t, cs, "publish", PublishIn{Title: "Báo cáo", Files: site(dashboardShell)}, &dash)
	on := true
	mustCall(t, cs, "dashboard_write", DashboardWriteIn{ID: dash.ID, Ops: []DashboardOp{
		{AddCard: &DashboardCardIn{Type: "kpi", Source: &dashboard.Source{Page: src.ID, Kind: "sheet", Range: "A1", Agg: "sum"}}},
		{Settings: &DashboardSettingsIn{PublicData: &on}},
	}}, nil)
	ask := func(tool string, in any) string {
		t.Helper()
		msg := call(t, cs, tool, in, nil)
		m := confirmText.FindStringSubmatch(msg)
		if m == nil || !strings.Contains(msg, "“Sổ quỹ”") {
			t.Fatalf("%s = %q", tool, msg)
		}
		return m[1]
	}
	link := PublicLinkIn{ID: dash.ID, Enabled: true, Password: "mật khẩu 1"}
	link.Confirm = ask("public_link", link)
	var sharing SharingOut
	mustCall(t, cs, "sharing", IDIn{ID: dash.ID}, &sharing)
	if sharing.PublicURL != "" {
		t.Fatalf("the link is on before the answer: %+v", sharing)
	}
	var out PublicLinkOut
	mustCall(t, cs, "public_link", link, &out)
	if out.PublicURL == "" || !out.HasPassword {
		t.Fatalf("confirmed link = %+v", out)
	}
	slug, title := "so-tay", "Sổ tay"
	st := SiteWriteIn{Slug: &slug, Title: &title, Published: &on, Nav: &[]SiteNavIn{{PageID: dash.ID}}}
	st.Confirm = ask("site_write", st)
	var s SiteOut
	mustCall(t, cs, "site_write", st, &s)
	if !s.Published {
		t.Fatalf("confirmed site = %+v", s)
	}
	if _, err := e.db.Exec(`UPDATE page_links SET expires_at = 1 WHERE page_id = ?`, dash.ID); err != nil {
		t.Fatal(err)
	}
	none := ""
	again := PublicLinkIn{ID: dash.ID, Enabled: true, Expires: &none}
	again.Confirm = ask("public_link", again)
	mustCall(t, cs, "public_link", again, &out)
	if out.Expires != "" {
		t.Errorf("extended link = %+v", out)
	}
	mustCall(t, cs, "delete", IDIn{ID: dash.ID}, nil)
	back := RestoreIn{ID: dash.ID}
	back.Confirm = ask("restore", back)
	mustCall(t, cs, "restore", back, nil)
}

func TestMCP_ChangingAPublicDashboardAsksOnlyAboutNewData(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	page := func(title, shell string) string {
		var p PublishOut
		mustCall(t, cs, "publish", PublishIn{Title: title, Files: site(shell)}, &p)
		return p.ID
	}
	fund, pay, dash := page("Sổ quỹ", sheetShell), page("Lương", sheetShell), page("Báo cáo", dashboardShell)
	on, off := true, false
	bind := func(src string) DashboardOp {
		return DashboardOp{AddCard: &DashboardCardIn{Type: "kpi", Source: &dashboard.Source{Page: src, Kind: "sheet", Range: "A1", Agg: "sum"}}}
	}
	show := func(v *bool) DashboardOp { return DashboardOp{Settings: &DashboardSettingsIn{PublicData: v}} }
	write := func(confirm string, ops ...DashboardOp) string {
		t.Helper()
		return call(t, cs, "dashboard_write", DashboardWriteIn{ID: dash, Ops: ops, Confirm: confirm}, nil)
	}
	quiet := func(what, msg string) {
		t.Helper()
		if msg != "" {
			t.Fatalf("%s = %q", what, msg)
		}
	}
	asks := func(what, msg, named, unnamed string) string {
		t.Helper()
		m := confirmText.FindStringSubmatch(msg)
		if m == nil || !strings.Contains(msg, named) || unnamed != "" && strings.Contains(msg, unnamed) {
			t.Fatalf("%s = %q", what, msg)
		}
		return m[1]
	}
	quiet("a private dashboard", write("", bind(fund), show(&on)))
	quiet("turning it off", write("", show(&off)))
	mustCall(t, cs, "public_link", PublicLinkIn{ID: dash, Enabled: true}, nil)

	var h LiveHistoryOut
	mustCall(t, cs, "live_history", IDIn{ID: dash}, &h)
	if len(h.Snapshots) == 0 {
		t.Fatal("no snapshot with public data on")
	}
	back := LiveRestoreIn{ID: dash, Snapshot: h.Snapshots[0].ID}
	back.Confirm = asks("restoring public data", call(t, cs, "live_restore", back, nil), "“Sổ quỹ”", "")
	var now DashboardReadOut
	mustCall(t, cs, "dashboard_read", DashboardReadIn{ID: dash}, &now)
	if now.PublicData {
		t.Fatal("restored before the answer")
	}
	mustCall(t, cs, "live_restore", back, nil)
	quiet("turning it off again", write("", show(&off)))

	yes := asks("turning it on", write("", show(&on)), "“Sổ quỹ”", "")
	quiet("confirmed", write(yes, show(&on)))
	quiet("already on, nothing new", write("", show(&on), bind(fund)))
	yes = asks("a new source", write("", bind(pay)), "“Lương”", "“Sổ quỹ”")
	quiet("confirmed source", write(yes, bind(pay)))
}

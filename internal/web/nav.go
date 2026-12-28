package web

import (
	"slices"
	"strings"

	"teampages/internal/goals"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
)

type navItem struct {
	URL, Label, Icon string
	Active           bool
}

type navSection struct {
	Title string
	Items []navItem
}

var (
	mainNav = []navItem{
		{URL: "/", Label: "nav.home", Icon: "home"},
		{URL: "/activity", Label: "common.activity", Icon: "bell"},
		{URL: workPath, Label: "work.title", Icon: "todo"},
		{URL: "/approvals", Label: "approvals.title", Icon: "check"},
		{URL: "/sites", Label: "nav.sites", Icon: "globe"},
	}
	calendarItem = navItem{URL: calendarPath, Label: "cal.title", Icon: "calendar"}
	teamNav      = []navItem{
		calendarItem,
		{URL: reportsPath, Label: "daily.title", Icon: "comment"},
		{URL: timeoff.Path, Label: "timeoff.title", Icon: "sun"},
		{URL: timelog.Path, Label: "timelog.title", Icon: "history"},
		{URL: "/workload", Label: "workload.title", Icon: "chart"},
		{URL: goals.Path, Label: "goals.title", Icon: "target"},
		{URL: pathsPath, Label: "paths.title", Icon: "branch"},
		{URL: decisionsPath, Label: "decisions.title", Icon: "log"},
		{URL: glossaryPath, Label: "glossary.title", Icon: "book"},
	}
	guestNav    = append(slices.Clone(mainNav[:3]), calendarItem)
	settingsNav = navSection{"common.settings", []navItem{
		{URL: "/keys", Label: "nav.general", Icon: "sliders"},
		{URL: "/settings/ai", Label: "common.ai_assistant", Icon: "spark"},
		{URL: "/settings/forges", Label: "common.github_gitlab", Icon: "branch"},
		{URL: "/settings/webhooks", Label: "common.webhooks_calendar", Icon: "plug"},
		{URL: "/automations", Label: "common.automations", Icon: "bolt"},
		{URL: passkeysPath, Label: "passkeys.title", Icon: "key"},
		{URL: devicesPath, Label: "devices.title", Icon: "device"},
		{URL: "/handover", Label: "handover.title", Icon: "swap"},
		{URL: "/broken-links", Label: "broken.title", Icon: "unlink"},
	}}
	adminNav = navSection{"nav.administration", []navItem{
		{URL: "/admin/whitelist", Label: "stats.members", Icon: "users"},
		{URL: "/admin/groups", Label: "title.groups", Icon: "group"},
		{URL: "/admin/workspaces", Label: "title.workspaces", Icon: "layers"},
		{URL: "/admin/guests", Label: "common.guests", Icon: "guest"},
		{URL: "/admin/storage", Label: "common.storage", Icon: "disk"},
		{URL: "/admin/channels", Label: "common.notification_channels", Icon: "send"},
		{URL: "/admin/audit", Label: "common.audit_log", Icon: "log"},
		{URL: "/admin/status", Label: "common.status", Icon: "pulse"},
	}}
)

func (it navItem) holds(path string) bool {
	return path == it.URL || it.URL != "/" && strings.HasPrefix(path, it.URL+"/")
}

func marked(items []navItem, path string) []navItem {
	out := slices.Clone(items)
	for i := range out {
		out[i].Active = out[i].holds(path)
	}
	return out
}

// MainNav lists the places of the sidebar.
func (v viewData) MainNav() []navItem {
	if v.User.External {
		return marked(guestNav, v.Path)
	}
	return marked(mainNav, v.Path)
}

// TeamNav lists the sidebar places a team shares; guests have none.
func (v viewData) TeamNav() []navItem {
	if v.User.External {
		return nil
	}
	return marked(teamNav, v.Path)
}

// Section is the side menu of the settings or administration page being shown, nil elsewhere.
func (v viewData) Section() *navSection {
	path := v.Path
	if path == "/admin/handover" {
		path = "/admin/storage"
	}
	for _, s := range []navSection{settingsNav, adminNav} {
		if v.User.External || s.Title == adminNav.Title && !v.User.IsAdmin {
			continue
		}
		items := marked(s.Items, path)
		if !slices.ContainsFunc(items, func(it navItem) bool { return it.Active }) {
			continue
		}
		if !v.PasskeysOn {
			items = slices.DeleteFunc(items, func(it navItem) bool { return it.URL == passkeysPath })
		}
		return &navSection{s.Title, items}
	}
	return nil
}

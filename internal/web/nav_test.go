package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"teampages/internal/auth"
)

func urls(items []navItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.URL)
	}
	return out
}

func active(items []navItem) []string {
	var out []string
	for _, it := range items {
		if it.Active {
			out = append(out, it.URL)
		}
	}
	return out
}

func TestNavMarksWhereThePersonIs(t *testing.T) {
	member, admin, guest := auth.User{ID: 1}, auth.User{ID: 2, IsAdmin: true}, auth.User{ID: 3, External: true}
	for _, c := range []struct {
		user          auth.User
		path          string
		main, section string
	}{
		{member, "/", "/", ""},
		{member, "/activity/threads", "/activity", ""},
		{member, "/approvals/4", "/approvals", ""},
		{member, "/sites/2", "/sites", ""},
		{member, "/glossary", "/glossary", ""},
		{member, "/keys", "", "/keys"},
		{member, "/settings/forges", "", "/settings/forges"},
		{member, "/automations/3", "", "/automations"},
		{member, "/broken-links", "", "/broken-links"},
		{member, "/a/x", "", ""},
		{admin, "/admin/status", "", "/admin/status"},
		{admin, "/admin/handover", "", "/admin/storage"},
		{member, "/admin/status", "", ""},
		{guest, "/", "/", ""},
	} {
		v := viewData{User: c.user, Path: c.path, PasskeysOn: true}
		if got := strings.Join(active(v.MainNav()), " "); got != c.main {
			t.Errorf("%s: main nav marks %q, want %q", c.path, got, c.main)
		}
		got := ""
		if s := v.Section(); s != nil {
			got = strings.Join(active(s.Items), " ")
		}
		if got != c.section {
			t.Errorf("%s: section marks %q, want %q", c.path, got, c.section)
		}
	}
}

func TestNavShowsGuestsOnlyWhatTheyCanOpen(t *testing.T) {
	v := viewData{User: auth.User{ID: 3, External: true}, Path: "/"}
	if got := urls(v.MainNav()); !slices.Equal(got, []string{"/", "/activity", "/my-work", "/calendar"}) {
		t.Errorf("guest nav = %v", got)
	}
}

func TestEveryPlaceOfTheOldMenusIsStillLinked(t *testing.T) {
	e := newTestEnv(t)
	admin := e.login(t, "admin@example.com")
	home := admin.get("/").Body.String()
	settings, administration := admin.get("/keys").Body.String(), admin.get("/admin/whitelist").Body.String()
	for body, links := range map[string]string{
		home:           "/ /activity /my-work /calendar /approvals /workload /sites /keys /admin/whitelist /help /new",
		settings:       "/keys /settings/ai /settings/forges /settings/webhooks /automations /settings/devices /handover /broken-links",
		administration: "/admin/whitelist /admin/groups /admin/workspaces /admin/guests /admin/storage /admin/channels /admin/audit /admin/status",
	} {
		for _, u := range strings.Fields(links) {
			if !regexp.MustCompile(`<a href="` + regexp.QuoteMeta(u) + `"`).MatchString(body) {
				t.Errorf("no link to %s", u)
			}
		}
	}
	if strings.Contains(e.login(t, "ann@x.com").get("/").Body.String(), `href="/admin/`) {
		t.Error("a member sees administration links")
	}
}

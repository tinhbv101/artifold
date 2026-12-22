package web

import (
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/help"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestHelpLinksPointToArticles(t *testing.T) {
	slugs := []string{live.Board.Name, sheet.Kind.Name, design.Kind.Name, doc.Kind.Name, tasks.Kind.Name, form.Kind.Name, livedb.Kind.Name, dashboard.Kind.Name}
	use := regexp.MustCompile(`\{\{template "help-link" "([^"]*)"\}\}`)
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, n := range names {
		b, err := fs.ReadFile(templateFS, n)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range use.FindAllStringSubmatch(string(b), -1) {
			slugs = append(slugs, m[1])
			found++
		}
	}
	if found < 15 {
		t.Errorf("only %d help links in templates", found)
	}
	for _, slug := range slugs {
		if _, ok := help.Get(i18n.VI, slug, true); !ok {
			t.Errorf("no article %q", slug)
		}
	}
}

func TestEveryArticleRendersInBothLanguages(t *testing.T) {
	e := newTestEnv(t)
	admin := e.login(t, testCfg.AdminEmail)
	for _, lang := range i18n.Langs {
		if err := e.store.SetLang(context.Background(), admin.user.ID, lang); err != nil {
			t.Fatal(err)
		}
		for _, s := range help.Sections(lang, true) {
			for _, a := range s.Articles {
				w := admin.get("/help/" + a.Slug)
				body := w.Body.String()
				if w.Code != http.StatusOK || !strings.Contains(body, `<h1 class="page-title">`) || !strings.Contains(body, "</html>") {
					t.Fatalf("%s %s: %d", lang, a.Slug, w.Code)
				}
				if strings.Contains(body, "data-help-fallback") != a.Fallback {
					t.Errorf("%s %s: fallback note does not match", lang, a.Slug)
				}
			}
		}
	}
}

func TestHelpCenterAccess(t *testing.T) {
	e := newTestEnv(t)
	owner, admin := e.login(t, "owner@x.com"), e.login(t, testCfg.AdminEmail)
	p := owner.create("Trang mời").ID
	if err := e.ps.InviteGuest(context.Background(), owner.user, p, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.test")
	var secret help.Article
	for _, s := range help.Sections(i18n.VI, true) {
		if s.Key == "admin" {
			secret = s.Articles[0]
		}
	}
	for name, c := range map[string]client{"member": owner, "guest": guest} {
		w := c.get("/help")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/help/share"`) {
			t.Errorf("%s: help index = %d", name, w.Code)
		}
		if strings.Contains(w.Body.String(), "/help/"+secret.Slug) {
			t.Errorf("%s sees an admin article", name)
		}
		if w := c.get("/help/" + secret.Slug); w.Code != http.StatusNotFound {
			t.Errorf("%s opens an admin article: %d", name, w.Code)
		}
		if w := c.get("/help?q=" + url.QueryEscape(secret.Title)); strings.Contains(w.Body.String(), "/help/"+secret.Slug) {
			t.Errorf("%s finds an admin article", name)
		}
	}
	if w := admin.get("/help/" + secret.Slug); w.Code != http.StatusOK {
		t.Errorf("admin article for an admin: %d", w.Code)
	}
	if w := owner.get("/help/khong-co"); w.Code != http.StatusNotFound {
		t.Errorf("unknown article: %d", w.Code)
	}
	if w := (client{t: t, srv: e.srv}).get("/help"); w.Code == http.StatusOK {
		t.Error("signed-out visitors open the help center")
	}
}

func TestHelpSearchFoldsAccentsAndEscapesTheQuery(t *testing.T) {
	c := newTestEnv(t).login(t, "an@example.test")
	if b := c.get("/help?q=bang+tinh").Body.String(); !strings.Contains(b, `href="/help/sheet"`) || strings.Contains(b, `href="/help/settings"`) {
		t.Error("search did not filter the articles")
	}
	b := c.get("/help?q=" + url.QueryEscape(`"><script>x</script>`)).Body.String()
	if strings.Contains(b, "<script>x") || !strings.Contains(b, "data-help-empty") {
		t.Error("query is not escaped or the empty state is missing")
	}
}

const tourMark = "data-tour="

func TestToursShowOnceAndRestart(t *testing.T) {
	e := newTestEnv(t)
	a, b := e.login(t, "a@example.test"), e.login(t, "b@example.test")
	board := "/a/" + a.createBoard("Bảng").ID
	has := func(c client, path, tour string) bool {
		return strings.Contains(c.get(path).Body.String(), tourMark+`"`+tour+`"`)
	}
	if !has(a, "/", "list") || !has(a, board, "board") {
		t.Fatal("the first visit shows no tour")
	}
	if strings.Contains(a.get("/", "HX-Request", "true").Body.String(), tourMark) {
		t.Error("the rows partial carries the tour")
	}
	if has(a, "/a/"+a.create("Trang thường").ID, "") {
		t.Error("a plain page has a tour")
	}
	if w := a.form("/tours/list/done", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("done = %d", w.Code)
	}
	if has(a, "/", "list") || !has(a, board, "board") || !has(b, "/", "list") {
		t.Error("finishing one tour changed another tour or user")
	}
	if w := a.form("/tours/khong-co/done", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("unknown tour = %d", w.Code)
	}
	if w := a.form("/tours/restart", url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Errorf("restart = %d", w.Code)
	}
	if !has(a, "/", "list") {
		t.Error("restart does not bring the tour back")
	}
}

func TestToursStayOutOfPublicPagesAndTrash(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "a@example.test")
	id := c.createBoard("Bảng").ID
	board := "/a/" + id
	ctx := context.Background()
	tok, err := e.ps.EnablePublicLink(ctx, c.user, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/p/" + tok, "/p/" + tok + "?embed=1"} {
		w := (client{t: t, srv: e.srv}).get(path)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), tourMark) || strings.Contains(w.Body.String(), "tour.js") {
			t.Errorf("%s: %d, or it carries a tour", path, w.Code)
		}
	}
	if err := e.ps.Delete(ctx, c.user, id); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.get(board).Body.String(), tourMark) {
		t.Error("a trashed board shows the tour")
	}
}

var quoted = regexp.MustCompile(`“([^”]+)”`)

func TestTourStepsFitEveryRoleAndQuoteRealLabels(t *testing.T) {
	labels := map[string]map[string]bool{i18n.VI: {}, i18n.EN: {}}
	for _, k := range i18n.Keys() {
		for lang := range labels {
			labels[lang][i18n.T(lang, k)] = true
		}
	}
	for vi, en := range i18n.Runtime(i18n.EN) {
		labels[i18n.VI][strings.TrimSpace(vi)], labels[i18n.EN][strings.TrimSpace(en)] = true, true
	}
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	var markup strings.Builder
	for _, n := range names {
		b, err := fs.ReadFile(templateFS, n)
		if err != nil {
			t.Fatal(err)
		}
		markup.Write(b)
	}
	isLabel := func(lang, s string) bool {
		return labels[lang][s] || strings.Contains(markup.String(), ">"+s+"<") || strings.Contains(markup.String(), " "+s+"<") ||
			slices.ContainsFunc(tabs, func(x tab) bool { return i18n.T(lang, x.Label) == s })
	}
	for name, steps := range tours {
		for _, v := range []viewData{
			{}, {CanEdit: true}, {CanEdit: true, IsOwner: true},
			{User: auth.User{External: true}}, {User: auth.User{External: true}, CanEdit: true},
			{User: auth.User{External: true}, Page: pages.Page{ViewOnly: true}},
		} {
			if n := len(stepsFor(name, v)); n > 5 || n < 2 && !v.Page.ViewOnly {
				t.Errorf("%s has %d steps for %+v", name, n, v.User.External)
			}
		}
		for _, s := range steps {
			for _, text := range []string{s.Title, s.Body} {
				if i18n.Phrase(i18n.EN, text) == text {
					t.Errorf("%s: no English for %q", name, text)
				}
			}
			for lang := range labels {
				for _, m := range quoted.FindAllStringSubmatch(i18n.Phrase(lang, s.Body), -1) {
					if !isLabel(lang, m[1]) {
						t.Errorf("%s: %q is not a label of the %s UI", name, m[1], lang)
					}
				}
			}
		}
	}
}

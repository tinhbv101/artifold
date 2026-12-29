package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
)

func contentGet(srv http.Handler, contentURL string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, contentURL, nil)
	r.Host = "127.0.0.1:8081"
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func hostGet(srv http.Handler, host, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func navJSON(t *testing.T, nav []pages.SiteNav) string {
	t.Helper()
	b, err := json.Marshal(nav)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func createSiteForm(t *testing.T, c client, slug string) int64 {
	t.Helper()
	w := c.form("/sites", url.Values{"title": {"Sổ tay nhóm"}, "slug": {slug}})
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/sites/") {
		t.Fatalf("create site = %d %q %s", w.Code, loc, w.Body)
	}
	list, err := c.ps.Sites(context.Background(), c.user)
	if err != nil || len(list) == 0 {
		t.Fatalf("Sites = %v, %v", list, err)
	}
	return list[0].ID
}

func siteID(id int64) string { return "/sites/" + strconv.FormatInt(id, 10) }

func TestSitesManageOwnerOnly(t *testing.T) {
	e := newTestEnv(t)
	owner, other := e.login(t, "owner@x.com"), e.login(t, "other@x.com")
	a, b := owner.create("Giới thiệu"), owner.create("Quy trình")
	id := createSiteForm(t, owner, "so-tay")

	if w := owner.get("/sites"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Sổ tay nhóm") {
		t.Fatalf("sites list = %d", w.Code)
	}
	if w := other.get("/sites"); strings.Contains(w.Body.String(), "Sổ tay nhóm") {
		t.Error("another member sees the site")
	}
	for _, w := range []*httptest.ResponseRecorder{
		other.get(siteID(id)),
		other.form(siteID(id), url.Values{"title": {"x"}, "slug": {"so-tay"}}),
		other.form(siteID(id)+"/publish", url.Values{"on": {"1"}}),
		other.form(siteID(id)+"/delete", url.Values{}),
		other.get(siteID(id) + "/preview/"),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("other member = %d", w.Code)
		}
	}
	if w := owner.do(http.MethodPost, siteID(id)+"/publish", strings.NewReader("on=1"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("publish without csrf = %d", w.Code)
	}
	nav := []pages.SiteNav{{PageID: a.ID, Label: "Bắt đầu", Children: []pages.SiteNav{{PageID: b.ID}}}}
	w := owner.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"so-tay"}, "theme": {"dark"}, "accent": {"blue"}, "home": {a.ID}, "nav": {navJSON(t, nav)}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	body := owner.get(siteID(id)).Body.String()
	for _, want := range []string{"Bắt đầu", "Quy trình", "công khai"} {
		if !strings.Contains(body, want) {
			t.Errorf("edit page lacks %q", want)
		}
	}
	if w := owner.get(siteID(id) + "/preview/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Bắt đầu") {
		t.Errorf("preview = %d", w.Code)
	}
	if w := owner.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"x"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad slug = %d", w.Code)
	}
	if w := owner.form(siteID(id)+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("delete = %d", w.Code)
	}
	if w := owner.get(siteID(id)); w.Code != http.StatusNotFound {
		t.Errorf("deleted site = %d", w.Code)
	}
}

func TestSitePublicServingAndRevocation(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	a, b, outside := owner.create("Giới thiệu"), owner.create("Quy trình"), owner.create("Bí mật")
	if _, err := e.ps.AddComment(context.Background(), owner.user, a.ID, "bình luận nội bộ"); err != nil {
		t.Fatal(err)
	}
	id := createSiteForm(t, owner, "so-tay")
	nav := []pages.SiteNav{{PageID: a.ID, Slug: "gioi-thieu"}, {PageID: b.ID}}
	if w := owner.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"so-tay"}, "theme": {"dark"}, "accent": {"blue"}, "nav": {navJSON(t, nav)}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/s/so-tay/", "/s/so-tay/gioi-thieu", "/s/nope/"} {
		if w := anon(e.srv, path); w.Code != http.StatusNotFound {
			t.Errorf("%s before publish = %d", path, w.Code)
		}
	}
	if w := owner.form(siteID(id)+"/publish", url.Values{"on": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publish = %d", w.Code)
	}

	if w := anon(e.srv, "/s/so-tay"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/s/so-tay/" {
		t.Errorf("bare slug = %d %q", w.Code, w.Header().Get("Location"))
	}
	w := anon(e.srv, "/s/so-tay/")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Quy trình") || !strings.Contains(body, `class="dark site-blue"`) {
		t.Fatalf("home = %d %s", w.Code, body)
	}
	for _, leak := range []string{"bình luận nội bộ", "owner@x.com", "Bí mật", "csrf"} {
		if strings.Contains(body, leak) {
			t.Errorf("site home leaks %q", leak)
		}
	}
	if w.Header().Get("Content-Security-Policy") != appCSP || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("site headers = %v", w.Header())
	}
	src := iframeSrc.FindStringSubmatch(body)
	if src == nil {
		t.Fatal("no frame")
	}
	frame := strings.ReplaceAll(src[1], "&amp;", "&")
	tok := siteToken(t, frame)
	if !tok.Public || tok.PageID != a.ID || tok.UserID != 0 {
		t.Fatalf("frame token = %+v", tok)
	}
	if w := contentGet(e.srv, frame); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "hi") {
		t.Fatalf("frame content = %d", w.Code)
	}
	if w := anon(e.srv, "/s/so-tay/"+b.ID); w.Code != http.StatusOK {
		t.Errorf("page by id = %d", w.Code)
	}
	if w := anon(e.srv, "/s/so-tay/"+outside.ID); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Bí mật") {
		t.Errorf("page outside the site = %d", w.Code)
	}
	var fu struct{ URL string }
	w = anon(e.srv, "/s/so-tay/"+b.ID+"/frame-url")
	if err := json.NewDecoder(w.Body).Decode(&fu); err != nil || siteToken(t, fu.URL).PageID != b.ID {
		t.Fatalf("frame-url = %v %q", err, fu.URL)
	}

	nav = []pages.SiteNav{{PageID: b.ID}}
	if w := owner.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"so-tay"}, "nav": {navJSON(t, nav)}}); w.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d", w.Code)
	}
	if w := contentGet(e.srv, frame); w.Code != http.StatusForbidden {
		t.Errorf("removed page frame = %d", w.Code)
	}
	if w := anon(e.srv, "/s/so-tay/gioi-thieu"); w.Code != http.StatusNotFound {
		t.Errorf("removed page = %d", w.Code)
	}
	if w := owner.form(siteID(id)+"/publish", url.Values{"on": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unpublish = %d", w.Code)
	}
	if w := contentGet(e.srv, fu.URL); w.Code != http.StatusForbidden {
		t.Errorf("frame after unpublish = %d", w.Code)
	}
	if w := anon(e.srv, "/s/so-tay/"); w.Code != http.StatusNotFound {
		t.Errorf("home after unpublish = %d", w.Code)
	}
	entries, err := audit.New(e.db, time.Now).List(context.Background(), audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, en := range entries {
		seen[en.Action] = true
	}
	for _, a := range []string{"site_publish", "site_unpublish", "site_add", "site_remove"} {
		if !seen[a] || audit.Label(a) == a {
			t.Errorf("audit %s missing or unlabelled", a)
		}
	}
}

func siteToken(t *testing.T, contentURL string) content.Token {
	t.Helper()
	rest, ok := strings.CutPrefix(contentURL, testCfg.ContentOrigin+"/t/")
	if !ok {
		t.Fatalf("not a content URL: %q", contentURL)
	}
	seg, _, _ := strings.Cut(rest, "/")
	seg, _, _ = strings.Cut(seg, "~")
	tok, err := content.Verify(testCfg.SigningKey, seg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestSiteSearchConfined(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	in, err := e.ps.Create(context.Background(), owner.user, "Quy trình", []pages.File{{Path: "index.html", Data: []byte("<p>Hướng dẫn khám sức khoẻ</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.Create(context.Background(), owner.user, "Ngoài", []pages.File{{Path: "index.html", Data: []byte("<p>khám bí mật</p>")}}); err != nil {
		t.Fatal(err)
	}
	on := true
	slug, title, nav := "tim-kiem", "Tìm", []pages.SiteNav{{PageID: in.ID}}
	if _, err := e.ps.WriteSite(context.Background(), owner.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &on}); err != nil {
		t.Fatal(err)
	}
	w := anon(e.srv, "/s/tim-kiem/_search?q=kham")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Hướng dẫn") || strings.Contains(body, "bí mật") || strings.Contains(body, "Ngoài") {
		t.Fatalf("search = %d %s", w.Code, body)
	}
	if w := anon(e.srv, "/s/nope/_search?q=kham"); w.Code != http.StatusNotFound {
		t.Errorf("search on a missing site = %d", w.Code)
	}
}

func TestSiteCustomHost(t *testing.T) {
	saved := testCfg.SiteHosts
	testCfg.SiteHosts = map[string]string{"docs.example.test": "so-tay"}
	t.Cleanup(func() { testCfg.SiteHosts = saved })
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	a := owner.create("Giới thiệu")
	on := true
	slug, title, nav := "so-tay", "Sổ tay", []pages.SiteNav{{PageID: a.ID, Slug: "gioi-thieu"}}
	if hostGet(e.srv, "docs.example.test", "/").Code != http.StatusNotFound {
		t.Fatal("a host mapped to no site at startup serves something")
	}
	if _, err := e.ps.WriteSite(context.Background(), owner.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &on}); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("an unresolved mapped slug was claimed: %v", err)
	}
	e.ps.MapSiteHosts(context.Background(), nil)
	st, err := e.ps.WriteSite(context.Background(), owner.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &on})
	if err != nil {
		t.Fatal(err)
	}
	e.srv = restartServer(t, e)
	renamed := "so-tay-moi"
	if _, err := e.ps.WriteSite(context.Background(), owner.user, st.ID, pages.SitePatch{Slug: &renamed}); err != nil {
		t.Fatal(err)
	}
	other := e.login(t, "other@x.com")
	if _, err := e.ps.WriteSite(context.Background(), other.user, 0, pages.SitePatch{Slug: &slug, Title: &title}); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("another member claimed the mapped slug after a rename: %v", err)
	}
	if w := owner.get("/s/so-tay/gioi-thieu"); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "/s/so-tay-moi/gioi-thieu" {
		t.Fatalf("old slug = %d %q", w.Code, w.Header().Get("Location"))
	}
	w := hostGet(e.srv, "docs.example.test", "/")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/gioi-thieu"`) || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("custom host home = %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/gioi-thieu", "/gioi-thieu/frame-url", "/_search?q=gioi", "/static/app.css"} {
		if w := hostGet(e.srv, "DOCS.example.test", path); w.Code != http.StatusOK {
			t.Errorf("custom host %s = %d", path, w.Code)
		}
	}
	for _, path := range []string{"/a/" + a.ID, "/sites", "/api/v1/me", "/mcp"} {
		if w := hostGet(e.srv, "docs.example.test", path); w.Code != http.StatusNotFound {
			t.Errorf("custom host %s = %d", path, w.Code)
		}
	}
	if w := hostGet(e.srv, "other.example.test", "/"); w.Code != http.StatusMisdirectedRequest {
		t.Errorf("unmapped host = %d", w.Code)
	}
}

func restartServer(t *testing.T, e testEnv) http.Handler {
	t.Helper()
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Keys: e.keys, Pages: e.ps, Data: e.deps.Data, Notify: e.notes, Monitor: e.mon, LiveLabels: map[string]string{}})
}

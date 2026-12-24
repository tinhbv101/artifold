package web

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestActiveFiltersShowAsChipsThatRemoveOne(t *testing.T) {
	q, _ := url.ParseQuery("tab=all&kind=board&owner=an@x.com&tag=ops&folder=7&workspace=3&review=approved&outdated=1&updated_from=2026-12-01&updated_to=2026-12-05&q=ke")
	f, err := pages.ParseFilter(q)
	if err != nil {
		t.Fatal(err)
	}
	o := organizeView{Filter: f, Kinds: kindOptions, Reviews: pages.ReviewStatuses, Folders: []pages.Folder{{ID: 7, Name: "Dự án"}},
		Workspaces: []pages.Workspace{{ID: 3, Name: "Bán hàng"}}, Owners: []pages.Person{{Name: "An", Email: "an@x.com"}}}
	var labels []string
	for _, c := range o.Chips("vi") {
		labels = append(labels, c.Label)
		left, err := url.ParseQuery(strings.TrimPrefix(c.URL, "/?"))
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != len(f.Values())-1 || left.Get("q") != "ke" || left.Get("tab") != "all" {
			t.Errorf("%s leaves %v", c.Label, left)
		}
	}
	if got, want := strings.Join(labels, "|"), "Bán hàng|bảng trắng|An|#ops|Dự án|Đã duyệt|Có thể đã cũ|Từ 01/12/2026|Đến 05/12/2026"; got != want {
		t.Errorf("chips = %s\nwant   %s", got, want)
	}
	if got := (organizeView{Filter: pages.ListFilter{Tab: pages.TabMine}}).Chips("vi"); len(got) != 0 {
		t.Errorf("chips without a filter = %v", got)
	}
}

func TestHomeOffersRecentPagesOnceTheListIsLong(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "ann@x.com")
	var last pages.Page
	for i := range shelfFrom - 1 {
		last = c.create(fmt.Sprintf("Trang %d", i))
	}
	c.get("/a/" + last.ID)
	const shelf = `id="shelf-title"`
	if strings.Contains(c.get("/").Body.String(), shelf) {
		t.Error("a short list repeats its pages in the shelf")
	}
	oldest := c.create("Trang cuối")
	if err := e.ps.Pin(context.Background(), c.user, oldest.ID, true); err != nil {
		t.Fatal(err)
	}
	body := c.get("/").Body.String()
	at := strings.Index(body, shelf)
	if at < 0 {
		t.Fatal("no shelf")
	}
	part := body[at:strings.Index(body, `id="rows"`)]
	pinned, recent := strings.Index(part, "/a/"+oldest.ID), strings.Index(part, "/a/"+last.ID)
	if pinned < 0 || recent < pinned || strings.Count(part, `href="/a/`) != 2 {
		t.Errorf("shelf = %s", part)
	}
	if body := c.get("/?tag=khong-co").Body.String(); !strings.Contains(body, "khớp điều kiện lọc") || strings.Contains(body, "Đăng trang đầu tiên") {
		t.Error("an empty filtered list reads like an empty account")
	}
	for _, u := range []string{"/?q=Trang", "/?kind=plain", "/?tab=all"} {
		if strings.Contains(c.get(u).Body.String(), shelf) {
			t.Errorf("%s shows the shelf", u)
		}
	}
}

func TestNewPageGroupsTemplatesByKind(t *testing.T) {
	groups := templateGroups()
	seen := map[string]bool{}
	n := 0
	for _, g := range groups {
		if seen[g.Kind] || len(g.Templates) == 0 {
			t.Errorf("group %q", g.Kind)
		}
		seen[g.Kind] = true
		n += len(g.Templates)
	}
	e := newTestEnv(t)
	body := e.login(t, "ann@x.com").get("/new").Body.String()
	if got := strings.Count(body, `name="template"`); got != n {
		t.Errorf("%d templates on the page, %d in the groups", got, n)
	}
	for _, g := range groups {
		if !strings.Contains(body, `data-kind-pick="`+g.Kind+`"`) || !strings.Contains(body, `data-kind-group="`+g.Kind+`"`) {
			t.Errorf("kind %q has no button or section", g.Kind)
		}
	}
}

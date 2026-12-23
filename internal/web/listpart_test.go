package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"teampages/internal/pages"
)

var (
	cardLink = regexp.MustCompile(`<a href="/a/([^"]+)" title="[^"]*" class="card-title`)
	moreLink = regexp.MustCompile(`<a href="([^"]+)" hx-get="([^"]+)" hx-target="#rows-more"`)
	listFrom = regexp.MustCompile(`data-list-url="([^"]+)"`)
)

func cardsIn(body string) []string {
	var out []string
	for _, m := range cardLink.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func nextPart(t *testing.T, body string) string {
	t.Helper()
	m := moreLink.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	if m[1] != m[2] {
		t.Errorf("the link goes to %q with scripts and %q without", m[2], m[1])
	}
	return html.UnescapeString(m[1])
}

func TestPageListLoadsInParts(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@example.com")
	total := listPartSize + 7
	for i := range total {
		owner.create(fmt.Sprintf("Báo cáo %d", i))
	}
	whole, err := e.ps.List(ctx, owner.user, pages.ListFilter{Tab: pages.TabMine})
	if err != nil || len(whole) != total {
		t.Fatalf("%d pages, %v", len(whole), err)
	}
	var want []string
	for _, p := range whole {
		want = append(want, p.ID)
	}
	hx := func(path, target string) string {
		t.Helper()
		w := owner.do(http.MethodGet, path, nil, "", false, "HX-Request", "true", "HX-Target", target)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	for _, query := range []string{"", "&kind=plain", "&q=" + url.QueryEscape("báo cáo")} {
		first := owner.get("/?tab=mine" + query).Body.String()
		next := nextPart(t, first)
		if len(cardsIn(first)) != listPartSize || next == "" {
			t.Fatalf("%q: first part has %d cards, next %q", query, len(cardsIn(first)), next)
		}
		if query != "" && !strings.Contains(next, strings.TrimPrefix(query, "&")) {
			t.Errorf("%q: the next link lost the filter: %q", query, next)
		}
		if strings.Contains(first, "autofocus") {
			t.Errorf("%q: the first part takes the focus", query)
		}
		added := hx(next, "rows-more")
		if strings.Contains(added, "<ul") || strings.Count(added, "autofocus") != 1 || nextPart(t, added) != "" {
			t.Errorf("%q: added part = %s", query, added)
		}
		if query != "&q="+url.QueryEscape("báo cáo") && !slices.Equal(append(cardsIn(first), cardsIn(added)...), want) {
			t.Errorf("%q: the parts are not the whole list in order", query)
		}
		if got := len(cardsIn(added)); got != total-listPartSize {
			t.Errorf("%q: second part has %d cards", query, got)
		}
		plain := owner.get(next).Body.String()
		if !slices.Equal(cardsIn(plain), cardsIn(added)) || !strings.Contains(plain, "Về đầu danh sách") {
			t.Errorf("%q: without scripts the next part is another page: %v", query, cardsIn(plain))
		}
		from := listFrom.FindStringSubmatch(first)
		if from == nil {
			t.Fatalf("%q: no refresh address", query)
		}
		all := hx(html.UnescapeString(from[1])+fmt.Sprintf("&shown=%d", total), "rows")
		if len(cardsIn(all)) != total || nextPart(t, all) != "" || !strings.Contains(all, "<ul") {
			t.Errorf("%q: a refresh keeps %d of %d cards", query, len(cardsIn(all)), total)
		}
	}
}

func TestPageListPastTheEndStartsAgain(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Trang")
	gone := "/?tab=mine&after=1.0." + p.ID
	if body := owner.get(gone).Body.String(); !slices.Equal(cardsIn(body), []string{p.ID}) {
		t.Errorf("an empty part shows %v", cardsIn(body))
	}
	w := owner.do(http.MethodGet, gone, nil, "", false, "HX-Request", "true", "HX-Target", "rows-more")
	if body := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || body != "" {
		t.Errorf("adding an empty part = %d %q", w.Code, body)
	}
	if w := owner.get("/?tab=mine&after=x"); w.Code != http.StatusBadRequest {
		t.Errorf("a bad cursor = %d", w.Code)
	}
	other := e.login(t, "other@example.com")
	if body := other.get("/").Body.String(); strings.Contains(body, "rows-more") || !strings.Contains(body, `href="/new"`) {
		t.Error("the empty state changed")
	}
}

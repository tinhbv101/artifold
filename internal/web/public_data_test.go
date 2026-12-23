package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestPublicLinkAsksBeforeShowingDashboardData(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@example.com")
	page := func(title, runtime string) string {
		p, err := e.ps.Create(ctx, owner.user, title, []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/` + runtime + `@1.js"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	fund, other, dash := page("Sổ <quỹ>", "sheet"), page("Lương", "sheet"), page("Báo cáo", "dashboard")
	write := func(op live.Op) {
		t.Helper()
		if _, err := e.live.Update(ctx, owner.user.ID, dash, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return []live.Op{op}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	card := func(id, src string) live.Op {
		data, err := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: src, Kind: sheet.Kind.Name, Range: "A1", Agg: "sum"}})
		if err != nil {
			t.Fatal(err)
		}
		return live.Op{Op: "set", Coll: "cards", ID: id, Data: data}
	}
	set := func(form string) (int, string) {
		w := owner.do(http.MethodPost, "/a/"+dash+"/public", strings.NewReader(form), "application/x-www-form-urlencoded", true, "HX-Request", "true")
		return w.Code, w.Body.String()
	}
	on := func() bool {
		o, err := e.ps.PublicLinkOptions(ctx, owner.user, dash)
		if err != nil {
			t.Fatal(err)
		}
		return o.Token != ""
	}
	write(card("c1", fund))
	if code, body := set("on=1"); code != http.StatusOK || !on() || confirmField.MatchString(body) {
		t.Fatalf("with public data off = %d %s", code, body)
	}
	set("on=0")
	write(live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)})

	code, body := set("on=1")
	first := confirmField.FindStringSubmatch(body)
	if code != http.StatusOK || on() || first == nil || !strings.Contains(body, "Sổ &lt;quỹ&gt;") || !strings.Contains(body, `hx-get="/a/`+dash+`/share"`) || !strings.Contains(body, `name="on" value="1"`) {
		t.Fatalf("with public data on = %d, link on %v, %s", code, on(), body)
	}
	write(card("c2", other))
	_, body = set(url.Values{"on": {"1"}, "confirm": {first[1]}}.Encode())
	second := confirmField.FindStringSubmatch(body)
	if on() || second == nil || !strings.Contains(body, "Lương") {
		t.Fatalf("a source added after the question = link on %v, %s", on(), body)
	}
	if code, _ := set(url.Values{"on": {"1"}, "confirm": {second[1]}}.Encode()); code != http.StatusOK || !on() {
		t.Fatalf("confirmed = %d, link on %v", code, on())
	}
	if code, body := set("on=0"); code != http.StatusOK || on() || confirmField.MatchString(body) {
		t.Fatalf("turning it off = %d %s", code, body)
	}

	id := createSiteForm(t, owner, "so-tay")
	nav := navJSON(t, []pages.SiteNav{{PageID: dash}})
	if w := owner.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"so-tay"}, "nav": {nav}}); w.Code != http.StatusSeeOther {
		t.Fatalf("a draft site = %d %s", w.Code, w.Body)
	}
	w := owner.form(siteID(id)+"/publish", url.Values{"on": {"1"}})
	m := confirmField.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusConflict || m == nil || !strings.Contains(w.Body.String(), "Lương") || !strings.Contains(w.Body.String(), `href="`+siteID(id)+`"`) || !strings.Contains(w.Body.String(), "trang web") {
		t.Fatalf("publishing the site = %d %s", w.Code, w.Body)
	}
	if w := anon(e.srv, "/s/so-tay/"); w.Code != http.StatusNotFound {
		t.Fatalf("published before the answer: %d", w.Code)
	}
	if w := owner.form(siteID(id)+"/publish", url.Values{"on": {"1"}, "confirm": {m[1]}}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmed publish = %d %s", w.Code, w.Body)
	}
	if w := owner.form(siteID(id), url.Values{"title": {"Sổ tay mới"}, "slug": {"so-tay"}, "nav": {nav}}); w.Code != http.StatusSeeOther {
		t.Fatalf("saving a published site again = %d %s", w.Code, w.Body)
	}

	set("on=1&confirm=" + second[1])
	if _, err := e.db.Exec(`UPDATE page_links SET expires_at = 1 WHERE page_id = ?`, dash); err != nil {
		t.Fatal(err)
	}
	options := func(form string) string {
		return owner.do(http.MethodPost, "/a/"+dash+"/public/options", strings.NewReader(form), "application/x-www-form-urlencoded", true, "HX-Request", "true").Body.String()
	}
	expired := func() bool {
		o, err := e.ps.PublicLinkOptions(ctx, owner.user, dash)
		return err != nil || !o.ExpiresAt.IsZero()
	}
	body = options("expires=&guests=1")
	m = confirmField.FindStringSubmatch(body)
	if m == nil || !expired() || !strings.Contains(body, "Lương") || !strings.Contains(body, `name="guests" value="1"`) {
		t.Fatalf("extending an expired link = %s", body)
	}
	if body = options("expires=&guests=1&confirm=" + m[1]); expired() || confirmField.MatchString(body) {
		t.Fatalf("confirmed extension = %s", body)
	}

	owner.form("/a/"+dash+"/delete", url.Values{})
	w = owner.form("/a/"+dash+"/restore", url.Values{})
	m = confirmField.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusConflict || m == nil || !strings.Contains(w.Body.String(), "Lương") || !strings.Contains(w.Body.String(), "Khôi phục") {
		t.Fatalf("restoring into a published site = %d %s", w.Code, w.Body)
	}
	if w := owner.form("/a/"+dash+"/restore", url.Values{"confirm": {m[1]}}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirmed restore = %d %s", w.Code, w.Body)
	}

	sid := e.addSnapshot(t, dash, `[{"coll":"settings","id":"main","data":{"public":1},"seq":1},{"coll":"cards","id":"c1","data":{"type":"kpi","x":0,"y":0,"w":3,"h":2,"by":`+
		fmt.Sprint(owner.user.ID)+`,"source":{"page":"`+fund+`","kind":"sheet","range":"A1","agg":"sum"}},"seq":1}]`)
	write(live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":0}`)})
	back := func(form string) string {
		return owner.do(http.MethodPost, fmt.Sprintf("/a/%s/history/%d/restore", dash, sid), strings.NewReader(form), "application/x-www-form-urlencoded", true, "HX-Request", "true").Body.String()
	}
	body = back("")
	m = confirmField.FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "Sổ &lt;quỹ&gt;") || !strings.Contains(body, `hx-target="#history-body"`) || !strings.Contains(body, `hx-get="/a/`+dash+`/history"`) || strings.Contains(body, "share") {
		t.Fatalf("restoring a snapshot that shows data = %s", body)
	}
	if body = back("confirm=" + m[1]); confirmField.MatchString(body) || !strings.Contains(body, "Lịch sử") {
		t.Fatalf("confirmed snapshot = %s", body)
	}
}

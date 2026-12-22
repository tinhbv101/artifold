package web

import (
	"context"
	"encoding/json"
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
}

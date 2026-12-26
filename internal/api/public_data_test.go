package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestTurningDashboardDataPublicAnswersWithTheTitles(t *testing.T) {
	var srv *live.Server
	e := newEnvWith(t, nil, func(d *Deps) { srv = d.Live })
	ctx := context.Background()
	alice := e.signIn("alice@x.com")
	u := auth.User{ID: alice.id}
	page := func(title, kind string) string {
		p, err := e.ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/` + kind + `@1.js"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	fund, dash := page("Sổ quỹ", "sheet"), page("Báo cáo", "dashboard")
	card, err := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: fund, Kind: sheet.Kind.Name, Range: "A1", Agg: "sum"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Update(ctx, u.ID, dash, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "cards", ID: "c1", Data: card}, {Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	link := "/api/v1/pages/" + dash + "/public-link"
	ask := func(what, method, path string, body any) string {
		t.Helper()
		got := decode[map[string]string](t, alice.do(method, path, body), http.StatusConflict)
		if len(got) != 2 || !strings.Contains(got["error"], "“Sổ quỹ”") || got["confirm"] == "" {
			t.Fatalf("%s = %v; older apps read only text values", what, got)
		}
		return got["confirm"]
	}
	confirm := ask("link without a body", http.MethodPut, link, nil)
	if o, err := e.ps.PublicLinkOptions(ctx, u, dash); err != nil || o.Token != "" {
		t.Fatalf("the link is on before the answer: %+v %v", o, err)
	}
	ask("link with another confirm", http.MethodPut, link, map[string]string{"confirm": "nope"})
	decode[errBody](t, alice.raw(http.MethodPut, link, strings.NewReader("{"), "application/json"), http.StatusBadRequest)
	decode[struct{}](t, alice.do(http.MethodPut, link, map[string]string{"confirm": confirm}), http.StatusOK)
	decode[struct{}](t, alice.do(http.MethodPut, link, nil), http.StatusOK)

	site := map[string]any{"slug": "so-tay", "title": "Sổ tay", "published": true, "nav": []map[string]any{{"page_id": dash}}}
	site["confirm"] = ask("a new published site", http.MethodPost, "/api/v1/sites", site)
	s := decode[siteBody](t, alice.do(http.MethodPost, "/api/v1/sites", site), http.StatusCreated)
	path := "/api/v1/sites/" + strconv.FormatInt(s.ID, 10)
	decode[siteBody](t, alice.do(http.MethodPatch, path, map[string]any{"published": false}), http.StatusOK)
	again := ask("publishing again", http.MethodPatch, path, map[string]any{"published": true})
	if got := decode[siteBody](t, alice.do(http.MethodPatch, path, map[string]any{"published": true, "confirm": again}), http.StatusOK); !got.Published {
		t.Errorf("confirmed publish = %+v", got)
	}

	past := time.Now().Add(-time.Hour).Unix()
	if _, err := e.db.Exec(`UPDATE page_links SET expires_at = ? WHERE page_id = ?`, past, dash); err != nil {
		t.Fatal(err)
	}
	decode[struct{}](t, alice.do(http.MethodPut, link, nil), http.StatusOK)
	decode[errBody](t, alice.do(http.MethodPatch, link, map[string]any{"expires": "2001-01-01"}), http.StatusBadRequest)
	forever := map[string]any{"expires": ""}
	forever["confirm"] = ask("extending an expired link", http.MethodPatch, link, forever)
	decode[struct{}](t, alice.do(http.MethodPatch, link, forever), http.StatusOK)
	decode[struct{}](t, alice.do(http.MethodPatch, link, map[string]any{"expires": time.Now().AddDate(1, 0, 0).Format("2006-01-02")}), http.StatusOK)

	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+dash, nil), http.StatusNoContent)
	restore := "/api/v1/pages/" + dash + "/restore"
	yes := ask("restoring a page of a published site", http.MethodPost, restore, nil)
	decode[struct{}](t, alice.do(http.MethodPost, restore, map[string]string{"confirm": yes}), http.StatusOK)
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+dash, nil), http.StatusNoContent)
	decode[siteBody](t, alice.do(http.MethodPatch, path, map[string]any{"published": false}), http.StatusOK)
	decode[struct{}](t, alice.do(http.MethodPost, restore, nil), http.StatusOK)
}

func TestRestoringASnapshotThatShowsDataAsks(t *testing.T) {
	var srv *live.Server
	e := newEnvWith(t, nil, func(d *Deps) { srv = d.Live })
	ctx := context.Background()
	alice := e.signIn("alice@x.com")
	u := auth.User{ID: alice.id}
	page := func(title, kind string) string {
		p, err := e.ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/` + kind + `@1.js"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	fund, dash := page("Sổ quỹ", "sheet"), page("Báo cáo", "dashboard")
	write := func(ops ...live.Op) {
		t.Helper()
		if _, err := srv.Update(ctx, u.ID, dash, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
			t.Fatal(err)
		}
	}
	show := func(v string) live.Op {
		return live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":` + v + `}`)}
	}
	write(live.Op{Op: "set", Coll: "cards", ID: "c1", Data: json.RawMessage(`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"` + fund + `","kind":"sheet","range":"A1","agg":"sum"}}`)}, show("1"))
	write(show("0"))
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+dash+"/public-link", nil), http.StatusOK)
	base := "/api/v1/pages/" + dash + "/history"
	h := decode[struct {
		Snapshots []live.Snapshot `json:"snapshots"`
	}](t, alice.do(http.MethodGet, base, nil), http.StatusOK)
	if len(h.Snapshots) == 0 {
		t.Fatal("no snapshot")
	}
	restore := base + "/" + strconv.FormatInt(h.Snapshots[0].ID, 10) + "/restore"
	got := decode[map[string]string](t, alice.do(http.MethodPost, restore, nil), http.StatusConflict)
	if !strings.Contains(got["error"], "“Sổ quỹ”") || got["confirm"] == "" {
		t.Fatalf("restore = %v", got)
	}
	decode[struct{}](t, alice.do(http.MethodPost, restore, map[string]string{"confirm": got["confirm"]}), http.StatusOK)
	bob := e.signIn("bob@x.com")
	if err := e.ps.SetShare(ctx, u, dash, "bob@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	decode[errBody](t, bob.do(http.MethodPost, base+"/999999/restore", nil), http.StatusNotFound)
}

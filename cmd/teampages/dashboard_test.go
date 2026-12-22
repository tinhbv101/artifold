package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func TestDashboardRefreshesWhenASourceChanges(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	if err := a.store.AddAllowed(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	owner, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	src, err := a.pages.Create(ctx, owner, "Số", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/sheet@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	dash, err := a.pages.Create(ctx, owner, "Bảng", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/dashboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	card, _ := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: src.ID, Kind: "sheet", Range: "A1:A3", Agg: "sum"}})
	if _, err := a.liveSrv.Update(ctx, owner.ID, dash.ID, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "cards", ID: "c1", Data: card}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	tok := content.Sign(cfg.SigningKey, content.Token{PageID: dash.ID, Version: 1, Exp: time.Now().Add(time.Minute), UserID: owner.ID, Shell: true})
	rec := httptest.NewRecorder()
	a.liveSrv.ServeLive(rec, httptest.NewRequest("GET", "/t/"+tok+"/_live/computed", nil), tok, "computed")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"c1":{`) {
		t.Fatalf("computed = %d %s", rec.Code, rec.Body)
	}
	c := live.NewClient(live.Author{ID: owner.ID}, true, false)
	defer a.hub.Subscribe(dash.ID, c)()
	if _, err := a.liveSrv.Update(ctx, owner.ID, src.ID, sheet.Kind.Name, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), []sheet.A1Op{{Set: "A1", Input: 5}}, func() string { return "x1" })
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.Events():
		if ev.Name != "computed" {
			t.Fatalf("event %q", ev.Name)
		}
	case <-time.After(dashboard.RefreshEvery + 3*time.Second):
		t.Fatal("no refresh signal after the source changed")
	}
}

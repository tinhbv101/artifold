package main

import (
	"context"
	"encoding/json"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestDocBlockLocatorFindsTheExcerptsBlock(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "Sổ tay của nhóm", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/doc@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.liveSrv.EditAsSystem(ctx, p.ID, "doc", 10, func(int64, []live.Record) ([]live.Op, error) {
		block := func(at, text string) json.RawMessage {
			b, _ := json.Marshal(map[string]any{"at": at, "type": "paragraph", "runs": []map[string]string{{"t": text}}})
			return b
		}
		return []live.Op{{Op: "set", Coll: "blocks", ID: "b1", Data: block("a0", "Sổ tay của nhóm")}, {Op: "set", Coll: "blocks", ID: "b2", Data: block("a1", "Con mèo tên Mướp ngủ cả ngày.")}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	locate := docBlockLocator(a.pages, a.live)
	if id, ok := locate(ctx, p.ID, "Sổ tay của nhóm\nCon mèo tên Mướp ngủ cả ngày."); !ok || id != "b2" {
		t.Fatalf("locate = %q %v", id, ok)
	}
	if _, ok := locate(ctx, p.ID, "không có trong trang"); ok {
		t.Fatal("located text that is not on the page")
	}
}

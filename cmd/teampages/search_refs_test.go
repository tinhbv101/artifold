package main

import (
	"context"
	"encoding/json"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestSearchRenderStoresPageRefs(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	render := searchRender(a.pages, a.live, a.liveSrv.Kind)
	target, err := a.pages.Create(ctx, owner, "Đích", []pages.File{{Path: "index.html", Data: []byte("<p>đích</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := a.pages.Create(ctx, owner, "Plain", []pages.File{{Path: "index.html", Data: []byte(`<a href="/a/` + target.ID + `">x</a>`)}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := a.pages.Create(ctx, owner, "Board", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	el := live.Op{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"embed","x":0,"y":0,"w":400,"h":300,"page":"` + target.ID + `"}`)}
	if _, err := a.liveSrv.Write(ctx, owner.ID, b.ID, []live.Op{el}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{plain.ID, b.ID} {
		if _, _, _, err := render(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.pages.Backlinks(ctx, owner, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("backlinks = %d pages, want plain and board", len(got))
	}
}

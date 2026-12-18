package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestSearchRenderIncludesComments(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	render := searchRender(a.pages, a.live, a.liveSrv.Kind)

	plain, err := a.pages.Create(ctx, owner, "Plain", []pages.File{{Path: "index.html", Data: []byte("<p>body text</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.AddComment(ctx, owner, plain.ID, "remark about walrus"); err != nil {
		t.Fatal(err)
	}
	if _, body, _, err := render(ctx, plain.ID); err != nil || body != "body text remark about walrus" {
		t.Errorf("plain body = %q, %v", body, err)
	}

	b, err := a.pages.Create(ctx, owner, "Board", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	ops := []live.Op{
		{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"sticky"}`)},
		{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"x":1,"y":1,"text":"thread about okapi"}`)},
		{Op: "set", Coll: "comments", ID: "c2", Data: json.RawMessage(`{"parent":"c1","text":"reply about ibex"}`)},
		{Op: "set", Coll: "comments", ID: "c3", Data: json.RawMessage(`{"x":2,"y":2,"text":"removed lemur"}`)},
	}
	if _, err := a.liveSrv.Write(ctx, owner.ID, b.ID, ops); err != nil {
		t.Fatal(err)
	}
	if _, err := a.liveSrv.Write(ctx, owner.ID, b.ID, []live.Op{{Op: "patch", Coll: "comments", ID: "c3", Fields: map[string]json.RawMessage{"gone": json.RawMessage(`1`)}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.AddComment(ctx, owner, b.ID, "page note about tapir"); err != nil {
		t.Fatal(err)
	}
	_, body, _, err := render(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sticky", "okapi", "ibex", "tapir"} {
		if !strings.Contains(body, want) {
			t.Errorf("board body %q lacks %q", body, want)
		}
	}
	if strings.Contains(body, "lemur") {
		t.Errorf("board body %q has a removed comment", body)
	}
}

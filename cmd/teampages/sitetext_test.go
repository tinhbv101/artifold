package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestSiteTextIsPublicOnly(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	text := siteText(a.pages, a.live, a.liveSrv.Kind)

	plain, err := a.pages.Create(ctx, owner, "Plain", []pages.File{{Path: "index.html", Data: []byte("<p>body walrus</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.AddComment(ctx, owner, plain.ID, "remark about narwhal"); err != nil {
		t.Fatal(err)
	}
	b, err := a.pages.Create(ctx, owner, "Board", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	ops := []live.Op{
		{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"sticky okapi"}`)},
		{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"x":1,"y":1,"text":"thread about ibex"}`)},
	}
	if _, err := a.liveSrv.Write(ctx, owner.ID, b.ID, ops); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		e         pages.SiteEntry
		want, not string
	}{
		{pages.SiteEntry{PageID: plain.ID, Version: 1}, "walrus", "narwhal"},
		{pages.SiteEntry{PageID: b.ID, Version: 1, LiveKind: "board"}, "okapi", "ibex"},
	} {
		got, err := text(ctx, c.e)
		if err != nil || !strings.Contains(got, c.want) || strings.Contains(got, c.not) || strings.Contains(got, "owner@example.com") {
			t.Errorf("%s: text = %q, %v", c.e.LiveKind, got, err)
		}
	}
}

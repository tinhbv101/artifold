package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSearchWiring(t *testing.T) {
	a, _ := newTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner := mustUser(t, a, "owner@example.com")
	// Created before the worker starts, so only the backfill can index it.
	early, err := a.pages.Create(ctx, owner, "Early", []pages.File{{Path: "index.html", Data: []byte("<p>backfilled walrus</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	wait := startSearch(ctx, a)
	hits := func(q string) []pages.Page {
		ps, err := a.pages.List(ctx, owner, pages.ListFilter{Tab: pages.TabMine, Query: q})
		if err != nil {
			t.Fatal(err)
		}
		return ps
	}
	waitFor(t, "backfill", func() bool { return len(hits("walrus")) == 1 })

	p, err := a.pages.Create(ctx, owner, "Plain", []pages.File{{Path: "index.html", Data: []byte("<p>the narwhal memo</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "new page", func() bool { ps := hits("narwhal"); return len(ps) == 1 && ps[0].Snippet != "" })

	// "bao cao" reaches the new title only through the index, not the title substring check.
	if err := a.pages.Rename(ctx, owner, early.ID, "Báo cáo"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "rename", func() bool { return len(hits("bao cao")) == 1 })

	if err := a.pages.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.PurgeTrash(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "purge", func() bool { ok, err := a.pages.SearchIndex().Has(ctx, p.ID); return err == nil && !ok })

	cancel()
	stopped := make(chan struct{})
	go func() { wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("search worker did not stop")
	}
}

func TestSearchStartupDropsOrphans(t *testing.T) {
	a, _ := newTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	if err := a.pages.SearchIndex().Put(ctx, "purged-before-restart", "t", "stale text"); err != nil {
		t.Fatal(err)
	}
	wait := startSearch(ctx, a)
	waitFor(t, "orphan cleanup", func() bool {
		ok, err := a.pages.SearchIndex().Has(ctx, "purged-before-restart")
		return err == nil && !ok
	})
	cancel()
	wait()
}

// A live page nobody has opened yet is indexed from its seed file, without seeding the store.
func TestSearchRenderUnseededLive(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	seed := `{"elements":{"e1":{"type":"text","x":0,"y":0,"text":"seeded okapi note"}}}`
	b, err := a.pages.Create(ctx, owner, "Board", []pages.File{
		{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)},
		{Path: "board.json", Data: []byte(seed)},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, body, found, err := searchRender(a.pages, a.live, a.liveSrv.Kind)(ctx, b.ID)
	if err != nil || !found || body != "seeded okapi note" {
		t.Fatalf("render = %q %v %v", body, found, err)
	}
	if seq, err := a.live.Seq(ctx, b.ID); err != nil || seq != 0 {
		t.Errorf("store seq = %d, %v; render must not seed", seq, err)
	}
}

func TestSearchRenderLive(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	b, err := a.pages.Create(ctx, owner, "Board", []pages.File{{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script><p>shell</p>`)}})
	if err != nil {
		t.Fatal(err)
	}
	el := live.Op{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"sticky ibex note"}`)}
	if _, err := a.liveSrv.Write(ctx, owner.ID, b.ID, []live.Op{el}); err != nil {
		t.Fatal(err)
	}
	title, body, found, err := searchRender(a.pages, a.live, a.liveSrv.Kind)(ctx, b.ID)
	if err != nil || !found || title != "Board" || body != "sticky ibex note" {
		t.Fatalf("render = %q %q %v %v", title, body, found, err)
	}
	if _, _, found, err := searchRender(a.pages, a.live, a.liveSrv.Kind)(ctx, "missing"); err != nil || found {
		t.Errorf("missing page: found %v, %v", found, err)
	}
}

func mustUser(t *testing.T, a app, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := a.store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := a.store.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

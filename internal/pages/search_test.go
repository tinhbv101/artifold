package pages

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

// index stands in for the background indexer: it puts the page's title and body.
func (e *env) index(t *testing.T, id, body string) {
	t.Helper()
	ctx := context.Background()
	doc, err := e.svc.IndexDoc(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SearchIndex().Put(ctx, id, doc.Title, body); err != nil {
		t.Fatal(err)
	}
}

func find(t *testing.T, e *env, u auth.User, tab Tab, q string) []Page {
	t.Helper()
	ps, err := e.svc.List(context.Background(), u, ListFilter{Tab: tab, Query: q})
	if err != nil {
		t.Fatalf("List %s %q: %v", tab, q, err)
	}
	return ps
}

func TestOnIndexFires(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	var got []string
	e.svc.OnIndex(func(id string) { got = append(got, id) })

	p := e.create(t, owner, "plain")
	b, err := e.svc.Create(ctx, owner, "board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("stale"), nil); err == nil {
		t.Fatal("stale NewVersion: want conflict")
	}
	if err := e.svc.Rename(ctx, owner, b.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.PurgeTrash(ctx, e.clock.now()); err != nil {
		t.Fatal(err)
	}
	want := []string{p.ID, b.ID, p.ID, b.ID, p.ID}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestIndexDoc(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	p, err := e.svc.Create(ctx, owner, "Docs", []File{
		{Path: "index.html", Data: []byte("<p>Hello <b>world</b></p><script>var hidden = 1</script>")},
		{Path: "notes.md", Data: []byte("markdown *notes*")},
		{Path: "sub/page.htm", Data: []byte("<h1>Sub &amp; page</h1>")},
		{Path: "style.css", Data: []byte("body{color:cssonly}")},
		{Path: "blob.bin", Data: []byte("binaryonly")},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := e.svc.IndexDoc(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Docs" || doc.LiveKind != "" {
		t.Errorf("doc = %+v", doc)
	}
	for _, w := range []string{"Hello world", "markdown *notes*", "Sub & page"} {
		if !strings.Contains(doc.Body, w) {
			t.Errorf("body %q lacks %q", doc.Body, w)
		}
	}
	for _, w := range []string{"hidden", "cssonly", "binaryonly"} {
		if strings.Contains(doc.Body, w) {
			t.Errorf("body %q has %q", doc.Body, w)
		}
	}

	b, err := e.svc.Create(ctx, owner, "Board", []File{{Path: "index.html", Data: []byte(boardShell + "<p>shell text</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if doc, err := e.svc.IndexDoc(ctx, b.ID); err != nil || doc.LiveKind != "board" || doc.Body != "" {
		t.Errorf("live doc = %+v, %v; want kind board and no shell text", doc, err)
	}

	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.IndexDoc(ctx, p.ID); err != nil {
		t.Errorf("trashed page: %v; trash stays searchable", err)
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.PurgeTrash(ctx, e.clock.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.IndexDoc(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("purged page: %v, want ErrNotFound", err)
	}
}

func TestIndexDocCapsBody(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	big := strings.Repeat("word ", 50_000) // 250 KB per file
	p, err := e.svc.Create(ctx, owner, "Big", []File{
		{Path: "index.html", Data: []byte(big)}, {Path: "a.txt", Data: []byte(big)}, {Path: "b.md", Data: []byte(big)},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := e.svc.IndexDoc(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Body) > 200<<10 {
		t.Errorf("body is %d bytes, want <= 200 KB", len(doc.Body))
	}
}

func TestUnindexedPageIDs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	done, todo, trashed := e.create(t, owner, "done"), e.create(t, owner, "todo"), e.create(t, owner, "trashed")
	e.index(t, done.ID, "x")
	if err := e.svc.Delete(ctx, owner, trashed.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.UnindexedPageIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{todo.ID, trashed.ID}
	slices.Sort(want)
	slices.Sort(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Review Focus #2: a page shared with A must not reach B, in any tab, by title or by content.
func TestSearchRespectsAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a, b := e.user(t, "owner@example.test"), e.user(t, "a@example.test"), e.user(t, "b@example.test")
	p := e.create(t, owner, "Kế hoạch")
	e.index(t, p.ID, "the zebra password is hidden here")
	if err := e.svc.SetShare(ctx, owner, p.ID, a.Email, RoleView); err != nil {
		t.Fatal(err)
	}
	got := find(t, e, a, TabShared, "zebra")
	if len(got) != 1 || got[0].ID != p.ID || !strings.Contains(got[0].Snippet, "zebra") {
		t.Fatalf("A: %+v", got)
	}
	for _, tab := range []Tab{TabMine, TabShared, TabTeam, TabTrash} {
		for _, q := range []string{"zebra", "kế", "hoach"} {
			if got := find(t, e, b, tab, q); len(got) != 0 {
				t.Errorf("B %s %q: %+v", tab, q, got)
			}
		}
	}
}

func TestSearchRanksTitleFirstWithSnippet(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@example.test")
	body := e.create(t, owner, "Notes")
	e.index(t, body.ID, "we discussed the khám buồng schedule")
	title := e.create(t, owner, "Khám buồng guide")
	e.index(t, title.ID, "nothing else")
	e.create(t, owner, "Unrelated")
	unindexed := e.create(t, owner, "Lịch khám mới") // not yet indexed: still found by title substring
	got := find(t, e, owner, TabMine, "khám")
	if ids := []string{got[0].ID, got[1].ID, got[2].ID}; len(got) != 3 || ids[2] != body.ID ||
		!slices.Contains(ids, title.ID) || !slices.Contains(ids, unindexed.ID) {
		t.Fatalf("order = %+v", got)
	}
	hit := got[2]
	if hit.Snippet != "we discussed the khám buồng schedule" || !reflect.DeepEqual(hit.SnippetMatch, []int{17, 22}) {
		t.Errorf("snippet = %q %v", hit.Snippet, hit.SnippetMatch)
	}
	if s := hit.Snippet[hit.SnippetMatch[0]:hit.SnippetMatch[1]]; s != "khám" {
		t.Errorf("match = %q", s)
	}
	if got := find(t, e, owner, TabMine, "kham buong"); len(got) != 2 {
		t.Errorf("diacritic-free query: %d results", len(got))
	}
}

// Review Focus #3: trashed pages stay searchable in Trash, and only there.
func TestSearchTrash(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	p := e.create(t, owner, "Old")
	e.index(t, p.ID, "quarterly figures")
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := find(t, e, owner, TabTrash, "quarterly"); len(got) != 1 || got[0].ID != p.ID {
		t.Fatalf("trash: %+v", got)
	}
	if got := find(t, e, owner, TabMine, "quarterly"); len(got) != 0 {
		t.Fatalf("mine shows a trashed page: %+v", got)
	}
}

func TestPurgeDeletesIndexRow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	p, kept := e.create(t, owner, "gone"), e.create(t, owner, "kept")
	e.index(t, p.ID, "purged words")
	e.index(t, kept.ID, "kept words")
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)
	if _, err := e.svc.PurgeTrash(ctx, e.clock.now()); err != nil {
		t.Fatal(err)
	}
	ix := e.svc.SearchIndex()
	if ok, err := ix.Has(ctx, p.ID); err != nil || ok {
		t.Errorf("purged row: has %v, %v", ok, err)
	}
	if ok, err := ix.Has(ctx, kept.ID); err != nil || !ok {
		t.Errorf("kept row: has %v, %v", ok, err)
	}
}

func TestDeleteOrphanIndexRows(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	p := e.create(t, owner, "live")
	e.index(t, p.ID, "x")
	if err := e.svc.SearchIndex().Put(ctx, "orphan", "t", "leftover text"); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.DeleteOrphanIndexRows(ctx)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v; want 1", n, err)
	}
	if ok, _ := e.svc.SearchIndex().Has(ctx, "orphan"); ok {
		t.Error("orphan row kept")
	}
	if ok, _ := e.svc.SearchIndex().Has(ctx, p.ID); !ok {
		t.Error("live page row deleted")
	}
}

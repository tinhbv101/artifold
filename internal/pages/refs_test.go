package pages

import (
	"context"
	"reflect"
	"slices"
	"testing"
)

const (
	refA = "0a1b2c3d-0000-4000-8000-000000000001"
	refB = "0a1b2c3d-0000-4000-8000-000000000002"
)

func TestRefIDs(t *testing.T) {
	got := RefIDs(`<a href="https://app.example.test/a/` + refB + `">B</a> /a/` + refA + `/audit ` +
		`/a/` + refB + ` /a/not-an-id /a/` + refA + `x`)
	if want := []string{refA, refB}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RefIDs = %v, want %v", got, want)
	}
	if got := RefIDs("no links"); len(got) != 0 {
		t.Fatalf("RefIDs(no links) = %v", got)
	}
}

func TestIndexDocRefs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	p, err := e.svc.Create(ctx, owner, "Links", []File{
		{Path: "index.html", Data: []byte(`<p><a href="https://app.example.test/a/` + refA + `">A</a></p>`)},
		{Path: "notes.md", Data: []byte("see /a/" + refB)},
		{Path: "style.css", Data: []byte("/a/0a1b2c3d-0000-4000-8000-0000000000ff")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, owner, p.ID, "xem /a/0a1b2c3d-0000-4000-8000-000000000003"); err != nil {
		t.Fatal(err)
	}
	doc, err := e.svc.IndexDoc(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{refA, refB, "0a1b2c3d-0000-4000-8000-000000000003"}
	if !reflect.DeepEqual(doc.Refs, want) {
		t.Fatalf("Refs = %v, want %v", doc.Refs, want)
	}
}

func TestBacklinksShowOnlyViewablePages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	viewer := e.user(t, "viewer@example.test")
	stranger := e.user(t, "stranger@example.test")
	target := e.create(t, owner, "Đích")
	shared := e.create(t, owner, "Chia sẻ")
	private := e.create(t, stranger, "Riêng")
	trashed := e.create(t, owner, "Đã xoá")
	for _, p := range []Page{target, shared, trashed} {
		if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []Page{shared, private, trashed, target} {
		if err := e.svc.SetRefs(ctx, from.ID, []string{target.ID, refA}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Delete(ctx, owner, trashed.ID); err != nil {
		t.Fatal(err)
	}
	ids := func(ps []Page) []string {
		out := []string{}
		for _, p := range ps {
			out = append(out, p.ID)
		}
		slices.Sort(out)
		return out
	}
	got, err := e.svc.Backlinks(ctx, viewer, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{shared.ID}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("viewer backlinks = %v, want %v", ids(got), want)
	}
	got, err = e.svc.Backlinks(ctx, stranger, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{private.ID}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("stranger backlinks = %v, want %v", ids(got), want)
	}
	if err := e.svc.SetRefs(ctx, shared.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Backlinks(ctx, viewer, target.ID); len(got) != 0 {
		t.Fatalf("after clearing refs = %v", ids(got))
	}
}

func TestPublicEmbedTitles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	from := e.create(t, owner, "Nguồn")
	open := e.create(t, owner, "Công khai")
	closed := e.create(t, owner, "Kín")
	unlinked := e.create(t, owner, "Không liên kết")
	for _, p := range []Page{open, unlinked} {
		if _, err := e.svc.EnablePublicLink(ctx, owner, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	stranger := e.user(t, "stranger@example.test")
	theirs := e.create(t, stranger, "Của người khác")
	if _, err := e.svc.EnablePublicLink(ctx, stranger, theirs.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetRefs(ctx, from.ID, []string{open.ID, closed.ID, theirs.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.PublicEmbedTitles(ctx, from.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{open.ID: "Công khai"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("PublicEmbedTitles = %v, want %v", got, want)
	}
}

package content

import (
	"context"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestContentTokensOfAWaitingLink(t *testing.T) {
	f := newAttFixture(t)
	ctx := context.Background()
	if err := f.ps.SetAttachmentsPublic(ctx, f.owner, f.page.ID, true); err != nil {
		t.Fatal(err)
	}
	before := f.linkGen
	set := func(up pages.LinkUpdate) int64 {
		t.Helper()
		if err := f.ps.SetPublicLinkOptions(ctx, f.owner, f.page.ID, up); err != nil {
			t.Fatal(err)
		}
		gen, err := f.ps.PublicLinkGen(ctx, f.page.ID)
		if err != nil {
			t.Fatal(err)
		}
		return gen
	}
	waiting := set(pages.LinkUpdate{OpensAt: time.Now().Add(time.Hour)})
	thumb := func(gen int64) string { return "/t/" + f.public(gen) + "/_thumb.jpg" }
	paths := func(gen int64) map[string]string {
		return map[string]string{
			"frame": "/t/" + f.public(gen) + "/index.html", "attachment": attPath(f.public(gen), f.pdf.ID, ""),
			"attachment viewer": attPath(f.public(gen), f.pdf.ID, "/view"),
		}
	}
	for _, gen := range []int64{before, waiting} {
		for name, path := range paths(gen) {
			if rec := serve(f.h, "GET", path); rec.Code != 403 {
				t.Errorf("%s of a waiting link = %d", name, rec.Code)
			}
		}
		if rec := serve(f.h, "GET", thumb(gen)); rec.Code != 403 {
			t.Errorf("thumbnail of a waiting link = %d", rec.Code)
		}
	}
	for name, path := range paths(f.siteGen) {
		if rec := serve(f.h, "GET", path); rec.Code != 200 {
			t.Errorf("%s on the site = %d", name, rec.Code)
		}
	}
	open := set(pages.LinkUpdate{})
	for name, path := range paths(open) {
		rec := serve(f.h, "GET", path)
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "private, no-cache" {
			t.Errorf("%s of the open link = %d %q", name, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	if rec := serve(f.h, "GET", attPath(f.member(f.owner.ID), f.pdf.ID, "")); rec.Header().Get("Cache-Control") != "private, max-age=300" {
		t.Errorf("a member's copy = %q", rec.Header().Get("Cache-Control"))
	}
}

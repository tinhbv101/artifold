package pages

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

func ptr[T any](v T) *T { return &v }

func navOf(ids ...string) *[]SiteNav {
	nav := make([]SiteNav, len(ids))
	for i, id := range ids {
		nav[i] = SiteNav{PageID: id}
	}
	return &nav
}

func newSite(t *testing.T, e *env, owner auth.User, slug string, nav *[]SiteNav, published bool) Site {
	t.Helper()
	s, err := e.svc.WriteSite(context.Background(), owner, 0, SitePatch{Slug: ptr(slug), Title: ptr("Sổ tay"), Nav: nav, Published: ptr(published)})
	if err != nil {
		t.Fatalf("WriteSite: %v", err)
	}
	return s
}

func TestSiteSlugValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	for _, slug := range []string{"", "ab", "Abc", "a_b", "có-dấu", strings.Repeat("a", 41), "a b"} {
		if _, err := e.svc.WriteSite(ctx, owner, 0, SitePatch{Slug: ptr(slug), Title: ptr("T")}); !errors.Is(err, ErrInvalid) {
			t.Errorf("slug %q: err = %v", slug, err)
		}
	}
	for _, slug := range []string{"abc", "so-tay-2026", strings.Repeat("z", 40)} {
		if _, err := e.svc.WriteSite(ctx, owner, 0, SitePatch{Slug: ptr(slug), Title: ptr("T")}); err != nil {
			t.Errorf("slug %q: %v", slug, err)
		}
	}
	other := e.user(t, "other@x.com")
	if _, err := e.svc.WriteSite(ctx, other, 0, SitePatch{Slug: ptr("abc"), Title: ptr("T")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("taken slug: err = %v", err)
	}
	if _, err := e.svc.WriteSite(ctx, owner, 0, SitePatch{Slug: ptr("no-title")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing title: err = %v", err)
	}
}

func TestSiteOwnerOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	mine := e.create(t, owner, "Mine")
	theirs := e.create(t, other, "Theirs")
	if err := e.svc.SetShare(ctx, other, theirs.ID, owner.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	s := newSite(t, e, owner, "handbook", navOf(mine.ID), false)

	if _, err := e.svc.GetSite(ctx, other, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetSite by other = %v", err)
	}
	if _, err := e.svc.WriteSite(ctx, other, s.ID, SitePatch{Title: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("WriteSite by other = %v", err)
	}
	if err := e.svc.DeleteSite(ctx, other, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteSite by other = %v", err)
	}
	if list, err := e.svc.Sites(ctx, other); err != nil || len(list) != 0 {
		t.Errorf("Sites(other) = %v, %v", list, err)
	}
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf(mine.ID, theirs.ID)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("add an edit-shared page = %v", err)
	}
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf("missing")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("add a missing page = %v", err)
	}
	trashed := e.create(t, owner, "Trashed")
	if err := e.svc.Delete(ctx, owner, trashed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf(trashed.ID)}); !errors.Is(err, ErrInvalid) {
		t.Errorf("add a trashed page = %v", err)
	}
	got, err := e.svc.GetSite(ctx, owner, s.ID)
	if err != nil || len(got.Nav) != 1 || got.Nav[0].PageID != mine.ID || got.Nav[0].Title != "Mine" {
		t.Fatalf("GetSite = %+v, %v", got, err)
	}
	if err := e.svc.DeleteSite(ctx, owner, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.GetSite(ctx, owner, s.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted site = %v", err)
	}
}

func TestSiteNavShape(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	a, b, c := e.create(t, owner, "A"), e.create(t, owner, "B"), e.create(t, owner, "C")
	s := newSite(t, e, owner, "shape", nil, false)
	bad := []SitePatch{
		{Nav: &[]SiteNav{{PageID: a.ID, Children: []SiteNav{{PageID: b.ID, Children: []SiteNav{{PageID: c.ID}}}}}}},
		{Nav: navOf(a.ID, a.ID)},
		{Nav: &[]SiteNav{{PageID: a.ID, Slug: "x"}, {PageID: b.ID, Slug: "x"}}},
		{Nav: &[]SiteNav{{PageID: a.ID, Slug: "Bad Slug"}}},
		{Nav: &[]SiteNav{{PageID: a.ID, Label: strings.Repeat("l", 101)}}},
		{Nav: navOf(a.ID), Home: ptr(b.ID)},
		{Theme: ptr("neon")},
		{Accent: ptr("#ff0000")},
		{Title: ptr(" ")},
	}
	for i, p := range bad {
		if _, err := e.svc.WriteSite(ctx, owner, s.ID, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
	nav := []SiteNav{{PageID: a.ID, Label: "Bắt đầu", Slug: "bat-dau", Children: []SiteNav{{PageID: c.ID}}}, {PageID: b.ID}}
	got, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: &nav, Home: ptr(b.ID), Theme: ptr("dark"), Accent: ptr("blue")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Home != b.ID || got.Theme != "dark" || got.Accent != "blue" || len(got.Nav) != 2 ||
		got.Nav[0].Name() != "Bắt đầu" || got.Nav[0].Slug != "bat-dau" || len(got.Nav[0].Children) != 1 ||
		got.Nav[0].Children[0].PageID != c.ID || got.Nav[1].Name() != "B" {
		t.Fatalf("site = %+v", got)
	}
	if got, _ := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf(c.ID, a.ID)}); got.Home != c.ID {
		t.Errorf("home left the nav: home = %q, want first page", got.Home)
	}
	if e, ok := got.Entry("bat-dau"); !ok || e.PageID != a.ID {
		t.Errorf("Entry by slug = %+v, %v", e, ok)
	}
	if e, ok := got.Entry(c.ID); !ok || e.PageID != c.ID {
		t.Errorf("Entry by id = %+v, %v", e, ok)
	}
}

func TestSitePublicGrantAndRevocation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	plain := e.create(t, owner, "Plain")
	board, err := e.svc.Create(ctx, owner, "Board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	outside := e.create(t, owner, "Outside")
	var changed []string
	e.svc.OnAccessChange(func(id string) { changed = append(changed, id) })

	s := newSite(t, e, owner, "docs", navOf(plain.ID, board.ID), false)
	if _, err := e.svc.PublishedSite(ctx, "docs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unpublished site served: %v", err)
	}
	if err := e.svc.PublicGenValid(ctx, plain.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("unpublished grant = %v", err)
	}

	s, err = e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Published: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := e.svc.PublishedSite(ctx, "docs")
	if err != nil || len(pub.Nav) != 2 || pub.Gen != s.Gen || pub.Gen == 0 {
		t.Fatalf("PublishedSite = %+v, %v", pub, err)
	}
	if err := e.svc.PublicGenValid(ctx, plain.ID, s.Gen); err != nil {
		t.Errorf("published grant = %v", err)
	}
	if k, err := e.svc.PublicLiveKind(ctx, board.ID, s.Gen); err != nil || k != "board" {
		t.Errorf("live through site = %q, %v", k, err)
	}
	if err := e.svc.PublicGenValid(ctx, outside.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("page outside the site = %v", err)
	}
	if _, err := e.svc.PublicGuestLive(ctx, board.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("guest comments through a site = %v", err)
	}
	if _, err := e.svc.PublicLinkGen(ctx, plain.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("site made a public link: %v", err)
	}

	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf(plain.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicLiveKind(ctx, board.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed page still live: %v", err)
	}
	if !slices.Contains(changed, board.ID) {
		t.Errorf("removal did not signal access change: %v", changed)
	}

	changed = nil
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Published: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.PublicGenValid(ctx, plain.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("unpublished grant = %v", err)
	}
	if !slices.Contains(changed, plain.ID) {
		t.Errorf("unpublish did not signal access change: %v", changed)
	}
	again, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Published: ptr(true)})
	if err != nil || again.Gen == s.Gen {
		t.Fatalf("republish gen = %d (old %d), %v", again.Gen, s.Gen, err)
	}
	if err := e.svc.PublicGenValid(ctx, plain.ID, s.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("old gen after republish = %v", err)
	}
	if err := e.svc.Delete(ctx, owner, plain.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.PublicGenValid(ctx, plain.ID, again.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed page through site = %v", err)
	}
	if pub, err := e.svc.PublishedSite(ctx, "docs"); err != nil || len(pub.Nav) != 0 {
		t.Errorf("trashed page listed: %+v, %v", pub, err)
	}
}

func TestSiteAudit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	a, b := e.create(t, owner, "A"), e.create(t, owner, "B")
	type entry struct{ action, page string }
	var got []entry
	e.svc.OnAudit(func(_ context.Context, _ int64, action, pageID string, details map[string]any) {
		if strings.HasPrefix(action, "site_") {
			if details["site"] != "audit" {
				t.Errorf("%s details = %v", action, details)
			}
			got = append(got, entry{action, pageID})
		}
	})
	s := newSite(t, e, owner, "audit", navOf(a.ID), true)
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Nav: navOf(b.ID)}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Published: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	want := []entry{{"site_add", a.ID}, {"site_publish", ""}, {"site_add", b.ID}, {"site_remove", a.ID}, {"site_unpublish", ""}}
	if !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestSiteSearch(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	in, err := e.svc.Create(ctx, owner, "Quy trình", []File{{Path: "index.html", Data: []byte("<p>Hướng dẫn khám sức khoẻ định kỳ</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.Create(ctx, owner, "Bí mật", []File{{Path: "index.html", Data: []byte("<p>khám bí mật</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, owner, in.ID, "zebracomment"); err != nil {
		t.Fatal(err)
	}
	s := newSite(t, e, owner, "search", navOf(in.ID), true)
	pub, err := e.svc.PublishedSite(ctx, s.Slug)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := e.svc.SearchSite(ctx, pub, "kham", nil)
	if err != nil || len(hits) != 1 || hits[0].PageID != in.ID || !strings.Contains(hits[0].Snippet, "khám") {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
	if hits, _ := e.svc.SearchSite(ctx, pub, "bí mật", nil); len(hits) != 0 {
		t.Errorf("page outside the site found: %+v", hits)
	}
	if hits, _ := e.svc.SearchSite(ctx, pub, "zebracomment", nil); len(hits) != 0 {
		t.Errorf("comment text found: %+v", hits)
	}
	if hits, _ := e.svc.SearchSite(ctx, pub, "QUY", nil); len(hits) != 1 {
		t.Errorf("title match = %+v", hits)
	}
	_ = out
	live := func(_ context.Context, en SiteEntry) (string, error) {
		return "văn bản trực tiếp " + en.PageID, nil
	}
	if hits, _ := e.svc.SearchSite(ctx, pub, "truc tiep", live); len(hits) != 1 {
		t.Errorf("custom text func = %+v", hits)
	}
}

func TestSitePurgedParentKeepsChildren(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	a, b := e.create(t, owner, "A"), e.create(t, owner, "B")
	nav := []SiteNav{{PageID: a.ID, Children: []SiteNav{{PageID: b.ID}}}}
	s := newSite(t, e, owner, "purge", &nav, true)
	if err := e.svc.Delete(ctx, owner, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeTrash(ctx, e.clock.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	pub, err := e.svc.PublishedSite(ctx, "purge")
	if err != nil || len(pub.Nav) != 1 || pub.Nav[0].PageID != b.ID {
		t.Fatalf("after purge = %+v, %v", pub, err)
	}
	if err := e.svc.PublicGenValid(ctx, b.ID, s.Gen); err != nil {
		t.Errorf("child lost its grant: %v", err)
	}
}

func TestSiteOldSlugsStayWithTheirOwner(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	s := newSite(t, e, owner, "so-tay", nil, true)
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Slug: ptr("so-tay-moi")}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.WriteSite(ctx, other, 0, SitePatch{Slug: ptr("so-tay"), Title: ptr("T")}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another member took a renamed site's old slug: %v", err)
	}
	if got, ok, err := e.svc.RenamedSite(ctx, "so-tay"); err != nil || !ok || got != "so-tay-moi" {
		t.Fatalf("old slug resolves to %q %v %v", got, ok, err)
	}
	if err := e.svc.DeleteSite(ctx, owner, s.ID); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"so-tay", "so-tay-moi"} {
		if _, err := e.svc.WriteSite(ctx, other, 0, SitePatch{Slug: ptr(slug), Title: ptr("T")}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("another member took deleted site's slug %q: %v", slug, err)
		}
	}
	if _, ok, _ := e.svc.RenamedSite(ctx, "so-tay"); ok {
		t.Fatal("a deleted site still resolves")
	}
	if _, err := e.svc.WriteSite(ctx, owner, 0, SitePatch{Slug: ptr("so-tay"), Title: ptr("T")}); err != nil {
		t.Fatalf("the owner reclaims their old slug: %v", err)
	}
}

func TestSiteHostsPinSiteIDs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	s := newSite(t, e, owner, "so-tay", nil, true)
	ids, err := e.svc.MapSiteHosts(ctx, map[string]string{"docs.example.test": "so-tay", "late.example.test": "chua-co"})
	if err != nil {
		t.Fatal(err)
	}
	if ids["docs.example.test"] != s.ID || ids["late.example.test"] != 0 {
		t.Fatalf("ids = %v", ids)
	}
	if _, err := e.svc.WriteSite(ctx, owner, s.ID, SitePatch{Slug: ptr("doi-ten")}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.PublishedSiteByID(ctx, ids["docs.example.test"]); err != nil || got.ID != s.ID {
		t.Fatalf("pinned site after rename: %v %v", got.ID, err)
	}
	for _, u := range []auth.User{other, owner} {
		if _, err := e.svc.WriteSite(ctx, u, 0, SitePatch{Slug: ptr("chua-co"), Title: ptr("T")}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("an unresolved mapped slug was claimed: %v", err)
		}
	}
	if _, err := e.svc.PublishedSiteByID(ctx, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unresolved host: %v", err)
	}
}

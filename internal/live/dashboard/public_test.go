package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/pages"
)

func (e *env) named(t *testing.T, id, title string) string {
	t.Helper()
	owner, _, err := e.ps.OwnerVersion(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.ownerUser(owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.Rename(context.Background(), u, id, title); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) database(t *testing.T, u auth.User, title string, ops ...live.Op) string {
	t.Helper()
	id := e.named(t, e.page(t, u, `<script src="_rt/db@1.js"></script>`, nil), title)
	if len(ops) == 0 {
		return id
	}
	if _, err := e.srv.Update(context.Background(), u.ID, id, livedb.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
		t.Fatal(err)
	}
	return id
}

func setRec(coll, id, data string) live.Op {
	return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func (e *env) bind(t *testing.T, u auth.User, id, typ string, s Source) {
	t.Helper()
	s.Kind = livedb.Kind.Name
	data, err := json.Marshal(Card{Type: typ, W: 3, H: 2, Source: &s})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.write(t, u, live.Op{Op: "set", Coll: "cards", ID: id, Data: data}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) exposedPages(t *testing.T) []MetaItem {
	t.Helper()
	p, err := e.ps.Get(context.Background(), e.owner, e.dash)
	if err != nil {
		t.Fatal(err)
	}
	got, err := exposed(context.Background(), e.srv, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *env) exposedNames(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, m := range e.exposedPages(t) {
		names = append(names, m.Name)
	}
	slices.Sort(names)
	return names
}

func TestExposedNamesLinkedDatabasesTheCardShows(t *testing.T) {
	e := newEnv(t)
	people, costs, theirs := e.database(t, e.owner, "Nhân sự"), e.database(t, e.owner, "Chi phí"), e.database(t, e.editor, "Riêng của E")
	e.share(t, theirs, e.owner, pages.RoleView)
	src := e.database(t, e.owner, "Dự án",
		setRec("props", "num", `{"at":"a0","name":"Số","type":"number"}`),
		setRec("props", "who", `{"at":"a1","name":"Người","type":"relation","target":"`+people+`"}`),
		setRec("props", "cost", `{"at":"a2","name":"Khoản","type":"relation","target":"`+costs+`"}`),
		setRec("props", "sum", `{"at":"a3","name":"Tổng","type":"rollup","rollup":{"rel":"cost","prop":"x","fn":"sum"}}`),
		setRec("props", "hid", `{"at":"a4","name":"Ẩn","type":"relation","target":"`+theirs+`"}`),
		setRec("views", "plain", `{"at":"a0","name":"Gọn","type":"table","props":["num"]}`),
		setRec("views", "whoview", `{"at":"a1","name":"Người","type":"table","props":["who"]}`),
	)
	if err := errors.Join(e.ps.RemoveShare(context.Background(), e.editor, theirs, e.owner.Email), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, typ string
		src       Source
		want      []string
	}{
		{"a count shows no linked value", "kpi", Source{Agg: "count"}, []string{"Dự án"}},
		{"a rollup total", "kpi", Source{Agg: "sum", Col: "sum"}, []string{"Chi phí", "Dự án"}},
		{"a chart of its number columns", "chart", Source{Chart: "bar"}, []string{"Chi phí", "Dự án"}},
		{"a chart of chosen columns", "chart", Source{Chart: "bar", Series: []string{"num"}}, []string{"Dự án"}},
		{"a chart labelled by a relation", "chart", Source{Chart: "bar", Label: "who", Series: []string{"num"}}, []string{"Dự án", "Nhân sự"}},
		{"a table of every column", "table", Source{}, []string{"Chi phí", "Dự án", "Nhân sự"}},
		{"a view without linked columns", "table", Source{View: "plain"}, []string{"Dự án"}},
		{"a view with one", "table", Source{View: "whoview"}, []string{"Dự án", "Nhân sự"}},
	} {
		c.src.Page = src
		e.bind(t, e.owner, "c1", c.typ, c.src)
		if got := e.exposedNames(t); !slices.Equal(got, c.want) {
			t.Errorf("%s: exposed %v, want %v", c.name, got, c.want)
		}
	}
	e.bind(t, e.owner, "c1", "kpi", Source{Page: src, Agg: "count"})
	e.bind(t, e.owner, "c2", "table", Source{Page: src, View: "whoview"})
	if got, want := e.exposedNames(t), []string{"Dự án", "Nhân sự"}; !slices.Equal(got, want) {
		t.Errorf("a second card on the same source: exposed %v, want %v", got, want)
	}
	if got := e.compute(t, e.owner.ID, false).Cards["c2"].Linked; !slices.Equal(got, []string{"Nhân sự"}) {
		t.Errorf("the owner's card names linked pages %v", got)
	}
	if got := e.compute(t, e.owner.ID, true).Cards["c2"].Linked; got != nil {
		t.Errorf("a public viewer learns linked pages %v", got)
	}
}

func wantAsk(t *testing.T, what string, err error, titles ...string) *PublicDataError {
	t.Helper()
	var ask *PublicDataError
	if !errors.As(err, &ask) || !slices.Equal(ask.Titles, titles) || ask.Hash == "" {
		t.Fatalf("%s = %v, want a question about %v", what, err, titles)
	}
	return ask
}

func TestConfirmLinkAsksOnceForExactlyTheseSources(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund, other := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ"), e.named(t, e.sheet(t, e.owner, 2), "Lương")
	if err := e.card(t, e.owner, "c1", fund); err != nil {
		t.Fatal(err)
	}
	link := func(u auth.User, confirm string) error {
		t.Helper()
		before, err := e.ps.PublicLinkOptions(ctx, e.owner, e.dash)
		if err != nil {
			t.Fatal(err)
		}
		o, err := EnableLink(ctx, e.srv, e.ps, u, e.dash, pages.LinkPatch{}, confirm)
		after, readErr := e.ps.PublicLinkOptions(ctx, e.owner, e.dash)
		if readErr != nil || (err == nil) != (o.Token != "") || err == nil && after.Token != o.Token || err != nil && after.Token != before.Token {
			t.Fatalf("link = %+v, stored %+v, %v %v", o, after, err, readErr)
		}
		return err
	}
	off := func() {
		t.Helper()
		if err := e.ps.DisablePublicLink(ctx, e.owner, e.dash); err != nil {
			t.Fatal(err)
		}
	}
	if err := link(e.owner, ""); err != nil {
		t.Fatalf("with public data off = %v", err)
	}
	off()
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	if err := link(e.editor, ""); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("an editor asking = %v", err)
	}
	first := wantAsk(t, "public data on", link(e.owner, ""), "Sổ quỹ")
	if err := link(e.owner, first.Hash); err != nil {
		t.Fatalf("confirmed = %v", err)
	}
	off()
	if err := e.card(t, e.owner, "c2", other); err != nil {
		t.Fatal(err)
	}
	wantAsk(t, "a source added after the question", link(e.owner, first.Hash), "Lương", "Sổ quỹ")
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	if err := link(e.owner, ""); err != nil {
		t.Errorf("the link is already on = %v", err)
	}
}

func TestNoQuestionWhenTheSourceIsNoLongerReadable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ")
	e.share(t, fund, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.editor, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	_, asked := EnableLink(ctx, e.srv, e.ps, e.owner, e.dash, pages.LinkPatch{}, "")
	wantAsk(t, "while the editor can view it", asked, "Sổ quỹ")
	if err := e.ps.RemoveShare(ctx, e.owner, fund, e.editor.Email); err != nil {
		t.Fatal(err)
	}
	if _, err := EnableLink(ctx, e.srv, e.ps, e.owner, e.dash, pages.LinkPatch{}, ""); err != nil {
		t.Errorf("nothing would show = %v", err)
	}
}

func TestPublicDataQuestionCountsPagesTheAskerCannotSee(t *testing.T) {
	e := newEnv(t)
	seen, unseen := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ"), e.named(t, e.sheet(t, e.owner, 2), "Lương")
	e.share(t, seen, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.owner, "c1", seen), e.card(t, e.owner, "c2", unseen), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	ask := wantAsk(t, "asked by an editor", confirmPublic(context.Background(), e.srv, e.ps, e.editor, "", PublicDataError{}, e.dash), "Sổ quỹ")
	if ask.Others != 1 {
		t.Errorf("others = %d", ask.Others)
	}
	if own := wantAsk(t, "asked by the owner", confirmPublic(context.Background(), e.srv, e.ps, e.owner, "", PublicDataError{}, e.dash), "Lương", "Sổ quỹ"); own.Hash != ask.Hash || own.Others != 0 {
		t.Errorf("owner's question = %+v, editor's = %+v", own, ask)
	}
}

func TestConfirmSiteAsksAboutPagesItOpens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ")
	if err := errors.Join(e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	plain, theirs := e.page(t, e.owner, "x", nil), e.page(t, e.editor, "y", nil)
	slug, title, on, off := "so-tay", "Sổ tay", true, false
	nav := func(ids ...string) *[]pages.SiteNav {
		var out []pages.SiteNav
		for _, id := range ids {
			out = append(out, pages.SiteNav{PageID: id})
		}
		return &out
	}
	ask := func(id int64, p pages.SitePatch, confirm string) error {
		return ConfirmSite(ctx, e.srv, e.ps, e.owner, id, p, confirm)
	}
	create := pages.SitePatch{Slug: &slug, Title: &title, Nav: nav(plain, e.dash)}
	if err := ask(0, create, ""); err != nil {
		t.Fatalf("a draft = %v", err)
	}
	create.Published = &on
	q := wantAsk(t, "created published", ask(0, create, ""), "Sổ quỹ")
	if !q.Site {
		t.Error("the question does not say it is about a site")
	}
	if err := ask(0, create, q.Hash); err != nil {
		t.Fatalf("confirmed = %v", err)
	}
	if err := ask(0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: nav(theirs, "missing")}, ""); err != nil {
		t.Errorf("pages the caller may not add are left to WriteSite, got %v", err)
	}
	st, err := e.ps.WriteSite(ctx, e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: nav(plain)})
	if err != nil {
		t.Fatal(err)
	}
	wantAsk(t, "added to a published site", ask(st.ID, pages.SitePatch{Nav: nav(plain, e.dash)}, ""), "Sổ quỹ")
	if _, err := e.ps.WriteSite(ctx, e.owner, st.ID, pages.SitePatch{Nav: nav(plain, e.dash)}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(ask(st.ID, pages.SitePatch{Title: &title, Nav: nav(e.dash)}, ""), ask(st.ID, pages.SitePatch{Published: &off}, "")); err != nil {
		t.Errorf("nothing new becomes public = %v", err)
	}
	if err := ConfirmSite(ctx, e.srv, e.ps, e.editor, st.ID, pages.SitePatch{Published: &on}, ""); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("another member's site = %v", err)
	}
}

func TestTakeoverNamesTheLinkedDatabasesTheReaderWouldShow(t *testing.T) {
	e := newEnv(t)
	people, costs := e.database(t, e.owner, "Nhân sự"), e.database(t, e.owner, "Chi phí")
	src := e.database(t, e.owner, "Dự án",
		setRec("props", "who", `{"at":"a1","name":"Người","type":"relation","target":"`+people+`"}`),
		setRec("props", "cost", `{"at":"a2","name":"Khoản","type":"relation","target":"`+costs+`"}`),
	)
	e.share(t, src, e.editor, pages.RoleView)
	e.bind(t, e.editor, "c1", "table", Source{Page: src})
	e.share(t, src, e.viewer, pages.RoleView)
	e.share(t, people, e.viewer, pages.RoleView)
	e.unshare(t, src, e.editor)
	linked := func(u auth.User, public bool) []string {
		r := e.compute(t, u.ID, public).Cards["c1"]
		if r.Rebind == public || !r.Denied {
			t.Fatalf("the card of a former reader = %+v", r)
		}
		slices.Sort(r.Linked)
		return r.Linked
	}
	if got := linked(e.owner, false); got != nil {
		t.Errorf("with public data off nothing is asked, got %v", got)
	}
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	if got := linked(e.owner, false); !slices.Equal(got, []string{"Chi phí", "Nhân sự"}) {
		t.Errorf("the owner's takeover names %v", got)
	}
	if got := linked(e.viewer, false); !slices.Equal(got, []string{"Nhân sự"}) {
		t.Errorf("a reader without access to one database is told %v", got)
	}
	if got := linked(e.owner, true); got != nil {
		t.Errorf("a public viewer learns %v", got)
	}
	if r := e.compute(t, e.editor.ID, false).Cards["c1"]; r.Linked != nil {
		t.Errorf("the former reader learns %v", r.Linked)
	}
}

func TestRestoreAsksOnceForDataAndAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund, parent := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ"), e.page(t, e.owner, "x", nil)
	slug, title, on, off := "so-tay", "Sổ tay", true, false
	st, err := e.ps.WriteSite(ctx, e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &[]pages.SiteNav{{PageID: e.dash}}})
	if err := errors.Join(err, e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1), e.ps.SetParent(ctx, e.owner, e.dash, parent, -1, ""),
		e.ps.SetInherit(ctx, e.owner, e.dash, true, "")); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, e.dash, e.viewer)
	restore := func(u auth.User, confirm string) error { return Restore(ctx, e.srv, e.ps, u, e.dash, confirm) }
	trash := func() {
		t.Helper()
		if err := e.ps.Delete(ctx, e.owner, e.dash); err != nil {
			t.Fatal(err)
		}
	}
	trashed := func() bool {
		p, err := e.ps.Get(ctx, e.owner, e.dash)
		return err == nil && p.DeletedAt != nil
	}
	if err := restore(e.owner, ""); err != nil {
		t.Errorf("a page that is not in the trash = %v", err)
	}
	trash()
	data := wantAsk(t, "data only", restore(e.owner, ""), "Sổ quỹ")
	if data.Audience != nil || !data.Restore || !trashed() {
		t.Fatalf("question = %+v, trashed %v", data, trashed())
	}
	if err := restore(e.editor, data.Hash); !errors.Is(err, pages.ErrForbidden) && !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("an editor restoring = %v", err)
	}
	if err := e.ps.SetTeamAccess(ctx, e.owner, parent, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	both := wantAsk(t, "confirmed before more people gained access", restore(e.owner, data.Hash), "Sổ quỹ")
	if both.Audience == nil || both.Audience.Users == 0 || both.Hash == data.Hash || !trashed() {
		t.Fatalf("joined question = %+v, trashed %v", both, trashed())
	}
	wantAsk(t, "confirming the access alone", restore(e.owner, both.Audience.Hash), "Sổ quỹ")
	if err := restore(e.owner, both.Hash); err != nil || trashed() {
		t.Fatalf("one confirm for both = %v, trashed %v", err, trashed())
	}
	trash()
	if _, err := e.ps.WriteSite(ctx, e.owner, st.ID, pages.SitePatch{Published: &off}); err != nil {
		t.Fatal(err)
	}
	var grows *pages.AudienceError
	if err := restore(e.owner, ""); !errors.As(err, &grows) {
		t.Fatalf("without a published site = %v, want the access question", err)
	}
	if err := restore(e.owner, grows.Hash); err != nil || trashed() {
		t.Errorf("confirmed access = %v", err)
	}
}

func TestRestoreShowsNamesTheDataOfSeveralDashboards(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ")
	other := e.page(t, e.owner, "Ngoài trang web", nil)
	slug, title, on := "so-tay", "Sổ tay", true
	_, err := e.ps.WriteSite(ctx, e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &[]pages.SiteNav{{PageID: e.dash}}})
	if err := errors.Join(err, e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	ids := []string{e.dash, other, "khong-co"}
	if ask, err := RestoreShows(ctx, e.srv, e.ps, e.owner, nil, ids...); ask != nil || err != nil {
		t.Fatalf("nothing is in the trash, got %+v, %v", ask, err)
	}
	if err := errors.Join(e.ps.Delete(ctx, e.owner, e.dash), e.ps.Delete(ctx, e.owner, other)); err != nil {
		t.Fatal(err)
	}
	ask, err := RestoreShows(ctx, e.srv, e.ps, e.owner, nil, ids...)
	if err != nil || ask == nil || !slices.Equal(ask.Titles, []string{"Sổ quỹ"}) {
		t.Fatalf("question = %+v, %v", ask, err)
	}
	if got, err := RestoreShows(ctx, e.srv, e.ps, e.viewer, nil, ids...); got != nil || err != nil {
		t.Errorf("someone else learns %+v, %v", got, err)
	}
	var none *PublicDataError
	if !ask.Covers(ask) || !ask.Covers(nil) || none.Covers(ask) || !none.Covers(nil) {
		t.Error("Covers does not compare the sources")
	}
}

func TestConfirmChangeComparesWhatVisitorsSee(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund, pay := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ"), e.named(t, e.sheet(t, e.editor, 2), "Lương")
	if err := errors.Join(e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	change := func(u auth.User, id, page string, by int64) error {
		return ConfirmChange(ctx, e.srv, e.ps, u, e.dash, "", func(_ pages.Page, now []live.Record) (*Dashboard, error) {
			d := Load(now)
			d.Cards = append(d.Cards, Card{ID: id, Type: "kpi", By: by, Source: &Source{Page: page, Kind: "sheet", Range: "A1", Agg: "sum"}})
			return d, nil
		})
	}
	other := e.named(t, e.sheet(t, e.owner, 3), "Thu chi")
	if err := change(e.owner, "c2", other, e.owner.ID); err != nil {
		t.Fatalf("a page nobody outside can open = %v", err)
	}
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetPublicLinkOptions(ctx, e.owner, e.dash, pages.LinkUpdate{OpensAt: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	wantAsk(t, "a link that opens by itself tomorrow", change(e.owner, "c2", other, e.owner.ID), "Thu chi")
	now, later := "", time.Now().Add(48*time.Hour).Format(time.RFC3339)
	wantAsk(t, "opening it now", ConfirmLinkTimes(ctx, e.srv, e.ps, e.owner, e.dash, nil, &now, ""), "Sổ quỹ")
	if err := ConfirmLinkTimes(ctx, e.srv, e.ps, e.owner, e.dash, nil, &later, ""); err != nil {
		t.Errorf("opening it later = %v", err)
	}
	if _, err := e.db.Exec(`UPDATE page_links SET opens_at = NULL, expires_at = 1 WHERE page_id = ?`, e.dash); err != nil {
		t.Fatal(err)
	}
	wantAsk(t, "an expired link its owner may be extending", change(e.owner, "c2", other, e.owner.ID), "Thu chi")
	if err := e.ps.DisablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	slug, title, on := "so-tay", "Sổ tay", true
	if _, err := e.ps.WriteSite(ctx, e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &[]pages.SiteNav{{PageID: e.dash}}}); err != nil {
		t.Fatal(err)
	}
	wantAsk(t, "on a published site", change(e.owner, "c2", other, e.owner.ID), "Thu chi")
	if err := change(e.editor, "c2", pay, e.editor.ID); err != nil {
		t.Errorf("a source the owner cannot view shows nothing = %v", err)
	}
	if err := change(e.viewer, "c2", other, e.owner.ID); err != nil {
		t.Errorf("a viewer is left to the write itself = %v", err)
	}
	if err := change(e.owner, "c2", fund, e.owner.ID); err != nil {
		t.Errorf("a source already shown = %v", err)
	}
	e.share(t, fund, e.editor, pages.RoleView)
	if err := e.card(t, e.editor, "c3", fund); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, fund, e.editor)
	if err := e.write(t, e.owner, live.Op{Op: "delete", Coll: "cards", ID: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmChange(ctx, e.srv, e.ps, e.owner, e.dash, "", func(_ pages.Page, now []live.Record) (*Dashboard, error) {
		d := Load(now)
		for i := range d.Cards {
			d.Cards[i].By, d.Cards[i].Title = e.owner.ID, "Mới"
		}
		return d, nil
	}); err != nil {
		t.Errorf("a card that keeps its source keeps its binder and shows nothing new = %v", err)
	}
}

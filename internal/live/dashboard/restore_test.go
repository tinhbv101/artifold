package dashboard

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func (e *env) publish(t *testing.T, ids ...string) int64 {
	t.Helper()
	slug, title, on := "so-tay", "Sổ tay", true
	var nav []pages.SiteNav
	for _, id := range ids {
		nav = append(nav, pages.SiteNav{PageID: id})
	}
	st, err := e.ps.WriteSite(context.Background(), e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &nav})
	if err != nil {
		t.Fatal(err)
	}
	return st.ID
}

func (e *env) trash(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		owner, _, err := e.ps.OwnerVersion(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		u, err := e.ownerUser(owner)
		if err := errors.Join(err, e.ps.Delete(context.Background(), u, id)); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) shows(t *testing.T, ids ...string) *PublicDataError {
	t.Helper()
	gains, err := e.ps.PreviewRestore(context.Background(), e.owner, ids)
	if err != nil {
		t.Fatal(err)
	}
	ask, err := RestoreShows(context.Background(), e.srv, e.ps, e.owner, gains, ids...)
	if err != nil {
		t.Fatal(err)
	}
	return ask
}

func TestRestoringASourceAsksWhenAPublicDashboardShowsItAgain(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ")
	e.named(t, e.dash, "Tổng quan")
	if err := errors.Join(e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	e.trash(t, fund)
	if ask := e.shows(t, fund); ask != nil {
		t.Fatalf("no visitor can open the dashboard, asked %+v", ask)
	}
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	restore := func(confirm string) error { return Restore(ctx, e.srv, e.ps, e.owner, fund, confirm) }
	ask := wantAsk(t, "public by link", restore(""), "Sổ quỹ")
	if !ask.Restore || !slices.Equal(ask.Boards, []string{"Tổng quan"}) || len(ask.Pages) != 0 {
		t.Errorf("question = %+v", ask)
	}
	if text := ask.RestoreText("vi"); !strings.Contains(text, "“Tổng quan”") || !strings.Contains(text, "“Sổ quỹ”") {
		t.Errorf("text = %q", text)
	}
	if err := e.setPublic(e.owner, 0); err != nil {
		t.Fatal(err)
	}
	if ask := e.shows(t, fund); ask != nil {
		t.Errorf("public data is off, asked %+v", ask)
	}
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	if err := restore(ask.Hash); err != nil {
		t.Fatalf("confirmed = %v", err)
	}
	if got := e.exposedNames(t); !slices.Equal(got, []string{"Sổ quỹ"}) {
		t.Errorf("after the restore visitors see %v", got)
	}
}

func TestRestoringASourceOfSomeoneElsesDashboard(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	theirs := e.named(t, e.sheet(t, e.editor, 1), "Của E")
	e.share(t, theirs, e.owner, pages.RoleView)
	if err := errors.Join(e.card(t, e.owner, "c1", theirs), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, e.dash, e.editor)
	e.trash(t, theirs)
	ask := wantAsk(t, "the sheet's owner", Restore(ctx, e.srv, e.ps, e.editor, theirs, ""), "Của E")
	if len(ask.Boards) != 0 || ask.OtherBoards != 1 {
		t.Errorf("a dashboard the asker cannot open: %+v", ask)
	}
	if err := e.ps.RemoveShare(ctx, e.editor, theirs, e.owner.Email); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, e.srv, e.ps, e.editor, theirs, ""); err != nil {
		t.Errorf("the dashboard's owner may no longer read it = %v", err)
	}
}

func TestRestoringADatabaseLinkedFromTheSource(t *testing.T) {
	e := newEnv(t)
	people := e.database(t, e.owner, "Nhân sự")
	src := e.database(t, e.owner, "Dự án", setRec("props", "who", `{"at":"a1","name":"Người","type":"relation","target":"`+people+`"}`))
	e.bind(t, e.owner, "c1", "table", Source{Page: src})
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	e.publish(t, e.dash)
	e.trash(t, people)
	if ask := e.shows(t, people); ask == nil || !slices.Equal(ask.Titles, []string{"Nhân sự"}) {
		t.Errorf("the linked database = %+v", ask)
	}
	e.trash(t, src)
	if ask := e.shows(t, people); ask != nil {
		t.Errorf("its source is still in the trash, asked %+v", ask)
	}
	both := e.shows(t, src, people)
	if both == nil || !slices.Equal(both.Titles, []string{"Dự án", "Nhân sự"}) {
		t.Fatalf("both = %+v", both)
	}
	if one := e.shows(t, src); one == nil || !slices.Equal(one.Titles, []string{"Dự án"}) || !both.Covers(one) {
		t.Errorf("the source alone = %+v", one)
	}
}

func TestRestoringAPageOfAPublishedSiteAsks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	plain, other := e.named(t, e.page(t, e.owner, "x", nil), "Giới thiệu"), e.page(t, e.owner, "y", nil)
	site := e.publish(t, plain, e.dash)
	e.named(t, e.dash, "Tổng quan")
	e.trash(t, plain, other, e.dash)
	if ask := e.shows(t, other); ask != nil {
		t.Errorf("a page outside the site: %+v", ask)
	}
	all := e.shows(t, plain, other, e.dash)
	if all == nil || !slices.Equal(all.Pages, []string{"Giới thiệu", "Tổng quan"}) || len(all.Titles) != 0 {
		t.Fatalf("question = %+v", all)
	}
	if text := all.RestoreText("vi"); !strings.Contains(text, "“Giới thiệu”") || strings.Contains(text, "ố liệu") {
		t.Errorf("text = %q", text)
	}
	restore := func(confirm string) error { return Restore(ctx, e.srv, e.ps, e.owner, plain, confirm) }
	ask := wantAsk(t, "a page of the site", restore(""))
	if !all.Covers(ask) || ask.Covers(all) {
		t.Error("Covers does not compare the pages")
	}
	if err := restore(ask.Hash); err != nil {
		t.Fatalf("confirmed = %v", err)
	}
	e.trash(t, plain)
	off := false
	if _, err := e.ps.WriteSite(ctx, e.owner, site, pages.SitePatch{Published: &off}); err != nil {
		t.Fatal(err)
	}
	if err := restore(""); err != nil {
		t.Errorf("the site is off = %v", err)
	}
}

func TestRestoringADashboardWithItsSource(t *testing.T) {
	e := newEnv(t)
	fund := e.named(t, e.sheet(t, e.owner, 1), "Sổ quỹ")
	if err := errors.Join(e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	e.publish(t, e.dash)
	e.trash(t, fund, e.dash)
	if ask := e.shows(t, fund, e.dash); ask == nil || !slices.Equal(ask.Titles, []string{"Sổ quỹ"}) || len(ask.Pages) != 0 {
		t.Errorf("both come back in one go: %+v", ask)
	}
}

func TestRestoringAParentOfASheetWhoseOwnerHasLeft(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	parent, fund := e.page(t, e.owner, "x", nil), e.named(t, e.sheet(t, e.editor, 1), "Sổ quỹ")
	e.share(t, parent, e.editor, pages.RoleEdit)
	if err := e.ps.SetParent(ctx, e.editor, fund, parent, -1, ""); err != nil {
		t.Fatal(err)
	}
	var grows *pages.AudienceError
	if err := e.ps.SetInherit(ctx, e.editor, fund, true, ""); !errors.As(err, &grows) {
		t.Fatalf("inheriting = %v", err)
	}
	if err := errors.Join(e.ps.SetInherit(ctx, e.editor, fund, true, grows.Hash), e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = ?`, e.editor.Email); err != nil {
		t.Fatal(err)
	}
	if got := e.exposedNames(t); !slices.Equal(got, []string{"Sổ quỹ"}) {
		t.Fatalf("visitors see %v", got)
	}
	e.trash(t, parent)
	if ask := e.shows(t, parent); ask == nil || !slices.Equal(ask.Titles, []string{"Sổ quỹ"}) && ask.Others != 1 {
		t.Errorf("question = %+v", ask)
	}
}

func TestRestoringAParentThatGivesTheDashboardItsData(t *testing.T) {
	for _, c := range []struct {
		name  string
		trash func(parent, sheet string) []string
	}{
		{"the parent alone", func(p, _ string) []string { return []string{p} }},
		{"the sheet first", func(p, s string) []string { return []string{s, p} }},
		{"the parent first", func(p, s string) []string { return []string{p, s} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			parent, fund := e.page(t, e.editor, "x", nil), e.named(t, e.sheet(t, e.editor, 1), "Sổ quỹ")
			if err := errors.Join(e.ps.SetParent(ctx, e.editor, fund, parent, -1, ""), e.ps.SetInherit(ctx, e.editor, fund, true, "")); err != nil {
				t.Fatal(err)
			}
			e.share(t, parent, e.owner, pages.RoleView)
			if err := errors.Join(e.card(t, e.owner, "c1", fund), e.setPublic(e.owner, 1)); err != nil {
				t.Fatal(err)
			}
			if _, err := e.ps.EnablePublicLink(ctx, e.owner, e.dash); err != nil {
				t.Fatal(err)
			}
			ids := c.trash(parent, fund)
			e.trash(t, ids...)
			if got := e.exposedNames(t); len(got) != 0 {
				t.Fatalf("still shown: %v", got)
			}
			gains, err := e.ps.PreviewRestore(ctx, e.editor, ids)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := RestoreShows(ctx, e.srv, e.ps, e.editor, gains, ids...)
			if err != nil || plan == nil || !slices.Equal(plan.Titles, []string{"Sổ quỹ"}) {
				t.Fatalf("plan = %+v, %v", plan, err)
			}
			asked := false
			for _, id := range ids {
				if err := RestoreIf(ctx, e.srv, e.ps, e.editor, id, func(shows *PublicDataError, _ *pages.AudienceError) error {
					asked = asked || shows != nil
					if !plan.Covers(shows) {
						return shows
					}
					return nil
				}); err != nil {
					t.Fatalf("restoring one by one = %v", err)
				}
			}
			if got := e.exposedNames(t); !asked || !slices.Equal(got, []string{"Sổ quỹ"}) {
				t.Errorf("asked %v, visitors see %v", asked, got)
			}
		})
	}
}

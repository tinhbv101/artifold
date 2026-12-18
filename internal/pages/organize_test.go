package pages

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
)

func filtered(t *testing.T, e *env, u auth.User, f ListFilter) []string {
	t.Helper()
	ps, err := e.svc.List(context.Background(), u, f)
	if err != nil {
		t.Fatalf("List %+v: %v", f, err)
	}
	return ids(ps)
}

func TestSetTagsPermissions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor, viewer, stranger := e.user(t, "o@x.com"), e.user(t, "e@x.com"), e.user(t, "v@x.com"), e.user(t, "s@x.com")
	p := e.create(t, owner, "Plan")
	if err := e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.SetTags(ctx, editor, p.ID, []string{" Q4 ", "#roadmap", "q4", ""})
	if err != nil || !reflect.DeepEqual(got, []string{"q4", "roadmap"}) {
		t.Fatalf("editor SetTags = %v, %v", got, err)
	}
	if _, err := e.svc.SetTags(ctx, viewer, p.ID, []string{"x"}); !errors.Is(err, ErrForbidden) {
		t.Errorf("viewer SetTags err = %v", err)
	}
	if _, err := e.svc.SetTags(ctx, stranger, p.ID, []string{"x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger SetTags err = %v", err)
	}
	if _, err := e.svc.SetTags(ctx, owner, p.ID, []string{"a,b"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("comma tag err = %v", err)
	}
	many := make([]string, maxTags+1)
	for i := range many {
		many[i] = string(rune('a' + i))
	}
	if _, err := e.svc.SetTags(ctx, owner, p.ID, many); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many tags err = %v", err)
	}
	g, err := e.svc.Get(ctx, viewer, p.ID)
	if err != nil || !reflect.DeepEqual(g.Tags, []string{"q4", "roadmap"}) {
		t.Fatalf("Get tags = %v, %v", g.Tags, err)
	}
	list, err := e.svc.List(ctx, viewer, ListFilter{Tab: TabShared})
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Tags, []string{"q4", "roadmap"}) {
		t.Fatalf("List tags = %+v, %v", list, err)
	}
}

func TestTeamTagsOnlyFromVisiblePages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	secret, open := e.create(t, a, "secret"), e.create(t, a, "open")
	if _, err := e.svc.SetTags(ctx, a, secret.ID, []string{"hidden", "shared"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetTags(ctx, a, open.ID, []string{"shared"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTeamAccess(ctx, a, open.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.TeamTags(ctx, b)
	if err != nil || !reflect.DeepEqual(got, []TagCount{{"shared", 1}}) {
		t.Errorf("b tags = %+v, %v", got, err)
	}
	got, err = e.svc.TeamTags(ctx, a)
	if err != nil || !reflect.DeepEqual(got, []TagCount{{"hidden", 1}, {"shared", 2}}) {
		t.Errorf("a tags = %+v, %v", got, err)
	}
}

func TestFolders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	top, err := e.svc.CreateFolder(ctx, a, " Dự án ", 0)
	if err != nil || top.Name != "Dự án" || top.ParentID != 0 {
		t.Fatalf("CreateFolder = %+v, %v", top, err)
	}
	child, err := e.svc.CreateFolder(ctx, b, "Q4", top.ID)
	if err != nil || child.ParentID != top.ID {
		t.Fatalf("child = %+v, %v", child, err)
	}
	if _, err := e.svc.CreateFolder(ctx, a, "deep", child.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("third level err = %v", err)
	}
	if _, err := e.svc.CreateFolder(ctx, a, "x", 999); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing parent err = %v", err)
	}
	if _, err := e.svc.CreateFolder(ctx, a, " ", 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank name err = %v", err)
	}
	fs, err := e.svc.Folders(ctx, b)
	if err != nil || len(fs) != 2 || fs[0].ID != top.ID || fs[1].ID != child.ID || fs[0].CanManage || !fs[1].CanManage {
		t.Fatalf("Folders = %+v, %v", fs, err)
	}
	if err := e.svc.RenameFolder(ctx, b, top.ID, "nope"); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-creator rename err = %v", err)
	}
	if err := e.svc.RenameFolder(ctx, a, top.ID, "Dự án mới"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteFolder(ctx, b, top.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-creator delete err = %v", err)
	}
	if err := e.svc.DeleteFolder(ctx, a, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing delete err = %v", err)
	}
}

func TestMoveToFolder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor := e.user(t, "o@x.com"), e.user(t, "e@x.com")
	top, err := e.svc.CreateFolder(ctx, owner, "Top", 0)
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.svc.CreateFolder(ctx, owner, "Child", top.ID)
	if err != nil {
		t.Fatal(err)
	}
	inTop, inChild, loose := e.create(t, owner, "a"), e.create(t, owner, "b"), e.create(t, owner, "c")
	if err := e.svc.SetShare(ctx, owner, inTop.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.MoveToFolder(ctx, editor, inTop.ID, top.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("editor move err = %v", err)
	}
	if err := e.svc.MoveToFolder(ctx, owner, inTop.ID, 999); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing folder err = %v", err)
	}
	if err := e.svc.MoveToFolder(ctx, owner, inTop.ID, top.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.MoveToFolder(ctx, owner, inChild.ID, child.ID); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.svc.Get(ctx, editor, inTop.ID); g.FolderID != top.ID {
		t.Errorf("FolderID = %d", g.FolderID)
	}
	got := filtered(t, e, owner, ListFilter{Tab: TabMine, Folder: top.ID})
	if !sameSet(got, []string{inTop.ID, inChild.ID}) {
		t.Errorf("top folder = %v", got)
	}
	if got := filtered(t, e, owner, ListFilter{Tab: TabMine, Folder: child.ID}); !reflect.DeepEqual(got, []string{inChild.ID}) {
		t.Errorf("child folder = %v", got)
	}
	if err := e.svc.DeleteFolder(ctx, owner, top.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{inTop.ID, inChild.ID, loose.ID} {
		if g, err := e.svc.Get(ctx, owner, id); err != nil || g.FolderID != 0 {
			t.Errorf("after folder delete %s folder = %d, %v", id, g.FolderID, err)
		}
	}
	if fs, _ := e.svc.Folders(ctx, owner); len(fs) != 0 {
		t.Errorf("folders after delete = %+v", fs)
	}
	if err := e.svc.MoveToFolder(ctx, owner, loose.ID, 0); err != nil {
		t.Errorf("move out err = %v", err)
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestListFilters(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	plain := e.create(t, a, "plain")
	e.clock.add(48 * time.Hour)
	board, err := e.svc.Create(ctx, b, "board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTeamAccess(ctx, b, board.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTeamAccess(ctx, a, plain.ID, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetTags(ctx, a, plain.ID, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	day := func(d time.Time) time.Time { return d.Truncate(24 * time.Hour) }
	cases := []struct {
		name string
		f    ListFilter
		want []string
	}{
		{"all", ListFilter{Tab: TabAll}, []string{board.ID, plain.ID}},
		{"kind board", ListFilter{Tab: TabAll, Kind: "board"}, []string{board.ID}},
		{"kind plain", ListFilter{Tab: TabAll, Kind: "plain"}, []string{plain.ID}},
		{"owner", ListFilter{Tab: TabAll, Owner: "B@x.com"}, []string{board.ID}},
		{"tag", ListFilter{Tab: TabAll, Tag: "OPS"}, []string{plain.ID}},
		{"from", ListFilter{Tab: TabAll, From: day(board.UpdatedAt)}, []string{board.ID}},
		{"to", ListFilter{Tab: TabAll, To: day(plain.UpdatedAt)}, []string{plain.ID}},
	}
	for _, c := range cases {
		if got := filtered(t, e, a, c.f); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %v, want %v", c.name, got, c.want)
		}
	}
	if _, err := e.svc.List(ctx, a, ListFilter{Tab: TabAll, Kind: "video"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad kind err = %v", err)
	}
}

func TestParseFilterRoundTrip(t *testing.T) {
	q := url.Values{"tab": {"team"}, "q": {"kế hoạch"}, "kind": {"sheet"}, "owner": {"A@x.com"}, "tag": {"ops"},
		"folder": {"3"}, "updated_from": {"2026-01-02"}, "updated_to": {"2026-02-03"}}
	f, err := ParseFilter(q)
	if err != nil {
		t.Fatal(err)
	}
	want := ListFilter{Tab: TabTeam, Query: "kế hoạch", Kind: "sheet", Owner: "a@x.com", Tag: "ops", Folder: 3,
		From: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("ParseFilter = %+v", f)
	}
	back, err := ParseFilter(f.Values())
	if err != nil || !reflect.DeepEqual(back, f) {
		t.Errorf("round trip = %+v, %v", back, err)
	}
	if f, err := ParseFilter(url.Values{}); err != nil || f.Tab != TabMine {
		t.Errorf("empty = %+v, %v", f, err)
	}
	for _, bad := range []url.Values{{"tab": {"x"}}, {"kind": {"x"}}, {"folder": {"-1"}}, {"updated_from": {"2026-13-01"}}} {
		if _, err := ParseFilter(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseFilter(%v) err = %v", bad, err)
		}
	}
}

func TestSavedViewsPerUser(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	v, err := e.svc.SaveView(ctx, a, " Sheets ", "kind=sheet&tab=all")
	if err != nil || v.Name != "Sheets" || v.Query != "kind=sheet&tab=all" {
		t.Fatalf("SaveView = %+v, %v", v, err)
	}
	again, err := e.svc.SaveView(ctx, a, "Sheets", "tab=team")
	if err != nil || again.ID != v.ID || again.Query != "tab=team" {
		t.Fatalf("overwrite = %+v, %v", again, err)
	}
	if _, err := e.svc.SaveView(ctx, a, "bad", "kind=video"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad filter err = %v", err)
	}
	if _, err := e.svc.SaveView(ctx, a, "", "tab=mine"); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank name err = %v", err)
	}
	if vs, err := e.svc.Views(ctx, b); err != nil || len(vs) != 0 {
		t.Errorf("b views = %+v, %v", vs, err)
	}
	if err := e.svc.DeleteView(ctx, b, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("b delete err = %v", err)
	}
	if vs, _ := e.svc.Views(ctx, a); len(vs) != 1 {
		t.Errorf("a views = %+v", vs)
	}
	if err := e.svc.DeleteView(ctx, a, v.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRecentPages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	mine, theirs := e.create(t, a, "mine"), e.create(t, b, "theirs")
	if err := e.svc.SetTeamAccess(ctx, b, theirs.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Visit(ctx, a, theirs.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if err := e.svc.Visit(ctx, a, mine.ID); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.Recent(ctx, a, 10)
	if err != nil || !reflect.DeepEqual(ids(r), []string{mine.ID, theirs.ID}) {
		t.Fatalf("Recent = %v, %v", ids(r), err)
	}
	if err := e.svc.SetTeamAccess(ctx, b, theirs.ID, RoleNone); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, a, mine.ID); err != nil {
		t.Fatal(err)
	}
	if r, err := e.svc.Recent(ctx, a, 10); err != nil || len(r) != 0 {
		t.Errorf("Recent after losing access = %v, %v", ids(r), err)
	}
	for i := range maxVisits + 5 {
		p := e.create(t, a, "p")
		e.clock.add(time.Second)
		if err := e.svc.Visit(ctx, a, p.ID); err != nil {
			t.Fatal(i, err)
		}
	}
	if r, _ := e.svc.Recent(ctx, a, 100); len(r) != maxVisits {
		t.Errorf("kept %d visits, want %d", len(r), maxVisits)
	}
}

func TestSearchCoversTagsOwnersAndComments(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a, b := e.user(t, "a@x.com"), e.user(t, "b@x.com")
	if _, err := e.users.UpsertUser(ctx, "b@x.com", "Bảo Ngọc", ""); err != nil {
		t.Fatal(err)
	}
	tagged, byB, commented := e.create(t, a, "one"), e.create(t, b, "two"), e.create(t, b, "three")
	for _, p := range []Page{byB, commented} {
		if err := e.svc.SetTeamAccess(ctx, b, p.ID, RoleView); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.SetTags(ctx, a, tagged.ID, []string{"marketing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, a, commented.ID, "cần xem lại ngân sách"); err != nil {
		t.Fatal(err)
	}
	doc, err := e.svc.IndexDoc(ctx, commented.ID)
	if err != nil || doc.Comments != "cần xem lại ngân sách" {
		t.Fatalf("IndexDoc comments = %q, %v", doc.Comments, err)
	}
	e.index(t, commented.ID, doc.Body+" "+doc.Comments)
	if got := ids(find(t, e, a, TabAll, "market")); !reflect.DeepEqual(got, []string{tagged.ID}) {
		t.Errorf("tag search = %v", got)
	}
	if got := ids(find(t, e, a, TabAll, "bảo ngọc")); !sameSet(got, []string{byB.ID, commented.ID}) {
		t.Errorf("owner search = %v", got)
	}
	if got := ids(find(t, e, a, TabAll, "ngan sach")); !reflect.DeepEqual(got, []string{commented.ID}) {
		t.Errorf("comment search = %v", got)
	}
	if err := e.svc.SetTeamAccess(ctx, b, commented.ID, RoleNone); err != nil {
		t.Fatal(err)
	}
	if got := find(t, e, a, TabAll, "ngân sách"); len(got) != 0 {
		t.Errorf("comment search after unshare = %v", ids(got))
	}
}

func TestCommentsReindex(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.user(t, "a@x.com")
	p := e.create(t, a, "p")
	var got []string
	e.svc.OnIndex(func(id string) { got = append(got, id) })
	c, err := e.svc.AddComment(ctx, a, p.ID, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteComment(ctx, a, p.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{p.ID, p.ID}) {
		t.Errorf("reindexed = %v", got)
	}
}

func TestTagsAndOwnerFoldDiacritics(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.user(t, "a@x.com")
	if _, err := e.users.UpsertUser(ctx, "a@x.com", "Bảo Ngọc", ""); err != nil {
		t.Fatal(err)
	}
	p := e.create(t, a, "one")
	var reindexed []string
	e.svc.OnIndex(func(id string) { reindexed = append(reindexed, id) })
	if _, err := e.svc.SetTags(ctx, a, p.ID, []string{"kế hoạch"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reindexed, []string{p.ID}) {
		t.Errorf("SetTags reindexed %v", reindexed)
	}
	doc, err := e.svc.IndexDoc(ctx, p.ID)
	if err != nil || doc.Meta != "Bảo Ngọc kế hoạch" {
		t.Fatalf("IndexDoc meta = %q, %v", doc.Meta, err)
	}
	e.index(t, p.ID, doc.Body+" "+doc.Meta)
	for _, q := range []string{"ke hoach", "bao ngoc"} {
		if got := ids(find(t, e, a, TabMine, q)); !reflect.DeepEqual(got, []string{p.ID}) {
			t.Errorf("%q = %v", q, got)
		}
	}
}

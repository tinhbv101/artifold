package glossary

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

type entry struct {
	actor   int64
	action  string
	details map[string]any
}

type env struct {
	*Service
	t     *testing.T
	d     *sql.DB
	users *auth.Store
	ps    *pages.Service
	mu    sync.Mutex
	log   []entry
}

var ctx = context.Background()

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{t: t, d: d, users: auth.NewStore(d, "admin@example.com", time.Hour, time.Now)}
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 5}, nil, time.Now)
	e.Service = New(d, e.ps, time.Now, func(_ context.Context, actor int64, action, _ string, details map[string]any) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.log = append(e.log, entry{actor, action, details})
	})
	return e
}

func (e *env) check(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) refused(want, err error) {
	e.t.Helper()
	if !errors.Is(err, want) {
		e.t.Errorf("error = %v, want %v", err, want)
	}
}

func (e *env) user(email string) auth.User {
	e.t.Helper()
	e.check(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
	e.check(err)
	return u
}

func (e *env) page(owner auth.User, title string) string {
	e.t.Helper()
	p, err := e.ps.Create(ctx, owner, title, []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}})
	e.check(err)
	return p.ID
}

func (e *env) workspace(name string, members ...auth.User) int64 {
	e.t.Helper()
	admin := e.user("admin@example.com")
	w, err := e.ps.CreateWorkspace(ctx, admin, name)
	e.check(err)
	for _, m := range members {
		e.check(e.ps.AddWorkspaceMember(ctx, admin, w.ID, m.ID, 0))
	}
	return w.ID
}

func (e *env) add(u auth.User, ws int64, term string, spellings ...string) Term {
	e.t.Helper()
	got, err := e.Add(ctx, u, Input{Term: term, Spellings: spellings, Meaning: "nghĩa của " + strings.TrimSpace(term), Workspace: ws})
	e.check(err)
	return got
}

func (e *env) names(u auth.User) []string {
	e.t.Helper()
	list, err := e.List(ctx, u)
	e.check(err)
	out := []string{}
	for _, t := range list {
		out = append(out, t.Term)
	}
	return out
}

func p[T any](v T) *T { return &v }

func TestAnyMemberAddsAndTheAuthorOrAnAdministratorChanges(t *testing.T) {
	e := newEnv(t)
	an, binh, admin := e.user("an@example.com"), e.user("binh@example.com"), e.user("admin@example.com")
	kpi := e.add(an, 0, "  KPI ", "chỉ số  chính", "KPI")
	if kpi.Term != "KPI" || !slices.Equal(kpi.Spellings, []string{"chỉ số chính"}) || !kpi.CanEdit || kpi.Author != "an" {
		t.Fatalf("added = %+v", kpi)
	}
	list, err := e.List(ctx, binh)
	e.check(err)
	if len(list) != 1 || list[0].CanEdit || list[0].Meaning != "nghĩa của KPI" {
		t.Fatalf("binh sees %+v", list)
	}
	_, err = e.Update(ctx, binh, kpi.ID, Patch{Meaning: p("khác")})
	e.refused(pages.ErrForbidden, err)
	e.refused(pages.ErrForbidden, e.Delete(ctx, binh, kpi.ID))
	got, err := e.Update(ctx, an, kpi.ID, Patch{Meaning: p("Chỉ số\nchính")})
	e.check(err)
	if got.Meaning != "Chỉ số\nchính" || got.Term != "KPI" || len(got.Spellings) != 1 {
		t.Errorf("a partial change = %+v", got)
	}
	_, err = e.Update(ctx, admin, kpi.ID, Patch{Term: p("KPIs")})
	e.check(err)
	e.check(e.Delete(ctx, admin, kpi.ID))
	e.refused(pages.ErrNotFound, e.Delete(ctx, admin, kpi.ID))
	var actions []string
	for _, x := range e.log {
		actions = append(actions, x.action)
	}
	if !slices.Equal(actions, []string{"glossary_add", "glossary_edit", "glossary_edit", "glossary_delete"}) {
		t.Errorf("audit = %v", actions)
	}
}

func TestTermsOfAWorkspaceAreOnlyForItsMembers(t *testing.T) {
	e := newEnv(t)
	an, binh, chi, admin := e.user("an@example.com"), e.user("binh@example.com"), e.user("chi@example.com"), e.user("admin@example.com")
	ws, other := e.workspace("Kho", an, binh), e.workspace("Khác", chi)
	e.add(an, 0, "Chung")
	secret := e.add(an, ws, "Mật")
	if got := e.names(binh); !slices.Equal(got, []string{"Chung", "Mật"}) {
		t.Errorf("a member sees %v", got)
	}
	for _, u := range []auth.User{chi, admin} {
		if got := e.names(u); !slices.Equal(got, []string{"Chung"}) {
			t.Errorf("%s sees %v", u.Email, got)
		}
		_, err := e.Update(ctx, u, secret.ID, Patch{Meaning: p("x")})
		e.refused(pages.ErrNotFound, err)
		e.refused(pages.ErrNotFound, e.Delete(ctx, u, secret.ID))
		_, err = e.Get(ctx, u, secret.ID)
		e.refused(pages.ErrNotFound, err)
		_, err = e.Add(ctx, u, Input{Term: "X1", Meaning: "x", Workspace: ws})
		e.refused(pages.ErrNotFound, err)
	}
	_, err := e.Update(ctx, an, secret.ID, Patch{Workspace: &other})
	e.refused(pages.ErrNotFound, err)
	for _, x := range e.log {
		if strings.Contains(fmt.Sprint(x.details), "Mật") {
			t.Errorf("the audit log, which every administrator reads, holds %v", x.details)
		}
	}

	e.check(e.ps.RemoveWorkspaceMember(ctx, admin, ws, an.ID, 0))
	if got := e.names(an); !slices.Equal(got, []string{"Chung"}) {
		t.Errorf("the author who left sees %v", got)
	}
	_, err = e.Update(ctx, an, secret.ID, Patch{Meaning: p("x")})
	e.refused(pages.ErrNotFound, err)
	guest := binh
	guest.External = true
	_, err = e.List(ctx, guest)
	e.refused(pages.ErrNotFound, err)
	_, err = e.Add(ctx, guest, Input{Term: "X2", Meaning: "x"})
	e.refused(pages.ErrNotFound, err)
}

func TestAPageGetsTheTermsOfItsWorkspaceFirstThenTheTeam(t *testing.T) {
	e := newEnv(t)
	an, binh, chi, admin := e.user("an@example.com"), e.user("binh@example.com"), e.user("chi@example.com"), e.user("admin@example.com")
	ws, second := e.workspace("Kho", an, binh), e.workspace("Hai", an)
	e.add(an, 0, "KPI")
	e.add(an, 0, "OKR")
	e.add(an, ws, "kpi")
	e.add(an, second, "Hai")
	open, inside := e.page(an, "Chung"), e.page(an, "Trong kho")
	e.check(e.ps.MoveToWorkspace(ctx, an, inside, ws, ""))
	for _, id := range []string{open, inside} {
		e.check(e.ps.SetShare(ctx, an, id, chi.Email, pages.RoleView))
		e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	}
	seen := func(u auth.User, page string) string {
		t.Helper()
		list, err := e.ForPage(ctx, u, page)
		e.check(err)
		var out []string
		for _, x := range list {
			out = append(out, fmt.Sprintf("%s/%s", x.Term, x.WorkspaceName))
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct{ got, want string }{
		"team page":            {seen(an, open), "KPI/ OKR/"},
		"workspace page":       {seen(binh, inside), "kpi/Kho KPI/ OKR/"},
		"shared, not a member": {seen(chi, inside), "KPI/ OKR/"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	e.check(e.ps.RemoveWorkspaceMember(ctx, admin, ws, binh.ID, 0))
	if got := seen(binh, inside); got != "KPI/ OKR/" {
		t.Errorf("after leaving: %q", got)
	}
	private := e.page(an, "Riêng")
	_, err := e.ForPage(ctx, chi, private)
	e.refused(pages.ErrNotFound, err)
	guest := chi
	guest.External = true
	_, err = e.ForPage(ctx, guest, open)
	e.refused(pages.ErrNotFound, err)

	e.check(e.SetShown(ctx, chi, false))
	if on, err := e.Shown(ctx, chi); err != nil || on {
		t.Errorf("shown = %v %v", on, err)
	}
	if got := seen(an, open); got != "KPI/ OKR/" {
		t.Errorf("another reader's switch changed %q", got)
	}
	e.check(e.SetShown(ctx, chi, true))
	if on, err := e.Shown(ctx, chi); err != nil || !on {
		t.Errorf("shown again = %v %v", on, err)
	}
}

func TestTheSameTermInBothPlacesUsesTheWorkspaceOne(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	ws := e.workspace("Kho", an)
	e.add(an, 0, "Đơn hàng", "ĐH", "order")
	e.add(an, ws, "Phiếu", "đơn HÀNG")
	page := e.page(an, "Trong kho")
	e.check(e.ps.MoveToWorkspace(ctx, an, page, ws, ""))
	list, err := e.ForPage(ctx, an, page)
	e.check(err)
	if len(list) != 1 || list[0].Term != "Phiếu" {
		t.Errorf("terms = %+v", list)
	}
}

func TestALinkedPageIsShownOnlyToThoseWhoCanOpenIt(t *testing.T) {
	e := newEnv(t)
	an, binh, admin := e.user("an@example.com"), e.user("binh@example.com"), e.user("admin@example.com")
	page := e.page(an, "Kế hoạch mật")
	_, err := e.Add(ctx, binh, Input{Term: "Mốc", Meaning: "x", Page: page})
	e.refused(pages.ErrInvalid, err)
	term, err := e.Add(ctx, an, Input{Term: "Mốc", Meaning: "x", Page: page})
	e.check(err)
	if term.PageID != page || term.PageTitle != "Kế hoạch mật" {
		t.Errorf("the author sees %+v", term)
	}
	hidden, err := e.Get(ctx, admin, term.ID)
	e.check(err)
	if hidden.PageID != "" || hidden.PageTitle != "" {
		t.Errorf("an administrator who cannot open the page sees %+v", hidden)
	}
	_, err = e.Update(ctx, admin, term.ID, Patch{Meaning: p("z"), Page: p("")})
	e.refused(pages.ErrInvalid, err)
	_, err = e.Update(ctx, admin, term.ID, Patch{Meaning: p("y")})
	e.check(err)
	kept, err := e.Get(ctx, an, term.ID)
	e.check(err)
	if kept.PageID != page || kept.Meaning != "y" {
		t.Errorf("a save by someone who cannot see the link removed it: %+v", kept)
	}
	e.check(e.ps.SetShare(ctx, an, page, binh.Email, pages.RoleView))
	list, err := e.List(ctx, binh)
	e.check(err)
	if list[0].PageID != page {
		t.Errorf("binh can open the page but sees %+v", list[0])
	}
	e.check(e.ps.Delete(ctx, an, page))
	if list, err = e.List(ctx, binh); err != nil || list[0].PageID != "" {
		t.Errorf("a page in the trash: %+v %v", list, err)
	}
	e.check(e.ps.Restore(ctx, an, page, ""))
	_, err = e.Update(ctx, an, term.ID, Patch{Page: p(""), Meaning: p("")})
	e.refused(pages.ErrInvalid, err)
	if kept, err = e.Get(ctx, an, term.ID); err != nil || kept.PageID != page {
		t.Errorf("a refused change removed the link: %+v %v", kept, err)
	}
	gone, err := e.Update(ctx, an, term.ID, Patch{Page: p("")})
	e.check(err)
	if gone.PageID != "" {
		t.Errorf("the link stays: %+v", gone)
	}
}

func TestDuplicatesInOnePlaceAreRefusedAndNamed(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	ws := e.workspace("Kho", an)
	first := e.add(an, 0, "Hoà đơn", "hóa đơn", "IT")
	for name, in := range map[string]Input{
		"same":            {Term: "hoà ĐƠN"},
		"decomposed":      {Term: "Hoa\u0300 đơn"},
		"two marks":       {Term: "x1", Spellings: []string{"ho\u0301a  đo\u031bn"}},
		"another's extra": {Term: "IT"},
		"no-break space":  {Term: "hoà\u00a0đơn"},
	} {
		in.Meaning = "x"
		_, err := e.Add(ctx, binh, in)
		var dup *DuplicateError
		if !errors.As(err, &dup) || dup.ID != first.ID || dup.Term != "Hoà đơn" || !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "Hoà đơn") {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.add(binh, 0, "Hoa đơn")
	e.add(binh, 0, "it")
	e.add(an, ws, "Hoà đơn")
	other := e.add(binh, 0, "Phiếu thu")
	_, err := e.Update(ctx, binh, other.ID, Patch{Spellings: &[]string{"HOÀ đơn"}})
	e.refused(pages.ErrInvalid, err)
	_, err = e.Update(ctx, binh, other.ID, Patch{Term: p("phiếu thu"), Spellings: &[]string{"Phiếu Thu"}})
	e.check(err)
}

func TestInputIsCheckedAndLimited(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	long := func(n int) string { return strings.Repeat("ế", n) }
	many := make([]string, MaxSpellings+1)
	for i := range many {
		many[i] = fmt.Sprint("cách ", i)
	}
	for name, in := range map[string]Input{
		"no term":         {Meaning: "x"},
		"one character":   {Term: "a", Meaning: "x"},
		"only signs":      {Term: "++", Meaning: "x"},
		"long term":       {Term: long(MaxTerm + 1), Meaning: "x"},
		"no meaning":      {Term: "KPI", Meaning: " \n "},
		"long meaning":    {Term: "KPI", Meaning: long(MaxMeaning + 1)},
		"control":         {Term: "K\u202ePI", Meaning: "x"},
		"many spellings":  {Term: "KPI", Meaning: "x", Spellings: many},
		"long spelling":   {Term: "KPI", Meaning: "x", Spellings: []string{long(MaxTerm + 1)}},
		"no such page":    {Term: "KPI", Meaning: "x", Page: "nope"},
		"control meaning": {Term: "KPI", Meaning: "a\x00b"},
		"turned text":     {Term: "KPI", Meaning: "a\u202eb"},
		"nothing visible": {Term: "KPI", Meaning: "\u200b\ufeff"},
	} {
		if _, err := e.Add(ctx, an, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := e.Add(ctx, an, Input{Term: long(MaxTerm), Meaning: long(MaxMeaning), Spellings: []string{"C++", "", "CI/CD", "e-mail"}})
	e.check(err)
	if !slices.Equal(got.Spellings, []string{"C++", "CI/CD", "e-mail"}) {
		t.Errorf("spellings = %q", got.Spellings)
	}
	pasted, err := e.Add(ctx, an, Input{Term: "nhà", Meaning: "\ufeff\U0001F468\u200d\U0001F469 gia\u00ad đình\u200b"})
	e.check(err)
	if pasted.Meaning != "\U0001F468\u200d\U0001F469 gia đình" {
		t.Errorf("pasted meaning = %q", pasted.Meaning)
	}
	if got := e.add(an, 0, "\ufeffS\u200bLA", "thoả\u00ad thuận"); got.Term != "SLA" || !slices.Equal(got.Spellings, []string{"thoả thuận"}) {
		t.Errorf("pasted term = %q %q", got.Term, got.Spellings)
	}
	_, err = e.Add(ctx, an, Input{Term: "s\u200bla", Meaning: "x"})
	e.check(err)
	_, err = e.Add(ctx, an, Input{Term: "SLA\u200b", Meaning: "x"})
	e.refused(pages.ErrInvalid, err)
	if got := e.add(an, 0, "Tie\u0302\u0301ng Vie\u0323\u0302t"); got.Term != "Tiếng Việt" {
		t.Errorf("stored as %q", got.Term)
	}
}

func TestATeamKeepsAtMostAThousandTerms(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	ws := e.workspace("Kho", an)
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO glossary_terms(workspace_id, term, meaning, author_id, updated_at) SELECT CASE WHEN i % 2 THEN ? END, 'từ ' || i, 'x', ?, 1 FROM n`, MaxTerms, ws, an.ID)
	e.check(err)
	_, err = e.Add(ctx, an, Input{Term: "thêm", Meaning: "x"})
	e.refused(pages.ErrInvalid, err)
	if err == nil || !strings.Contains(err.Error(), "không gian") {
		t.Errorf("the message does not say that workspaces count: %v", err)
	}
	list, err := e.List(ctx, an)
	e.check(err)
	if len(list) != MaxTerms {
		t.Errorf("listed %d", len(list))
	}
	_, err = e.Update(ctx, an, list[0].ID, Patch{Meaning: p("y")})
	e.check(err)
}

func TestARemovedPersonsTermsStayAndBelongToTheAdministrators(t *testing.T) {
	e := newEnv(t)
	an, admin := e.user("an@example.com"), e.user("admin@example.com")
	term := e.add(an, 0, "KPI")
	e.check(e.users.RemoveAllowed(ctx, an.Email))
	got, err := e.Get(ctx, admin, term.ID)
	e.check(err)
	if !got.CanEdit || got.Author != "an" {
		t.Errorf("term = %+v", got)
	}
	_, err = e.Update(ctx, admin, term.ID, Patch{Meaning: p("y")})
	e.check(err)
}

func TestSearchFindsEveryPartWithoutAccents(t *testing.T) {
	list := []Term{{ID: 1, Term: "Hoà đơn", Spellings: []string{"invoice"}, Meaning: "Giấy đòi tiền"}, {ID: 2, Term: "KPI", Meaning: "Chỉ số chính", WorkspaceID: 3}}
	for q, want := range map[string][]int64{"": {1, 2}, "hoa don": {1}, "INVOICE": {1}, "doi tien": {1}, "chi so": {2}, "nope": nil} {
		var got []int64
		for _, x := range Search(list, q) {
			got = append(got, x.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", q, got, want)
		}
	}
}

func together(calls ...func() error) []error {
	errs, start, done := make([]error, len(calls)), make(chan struct{}), sync.WaitGroup{}
	for i, call := range calls {
		done.Go(func() { <-start; errs[i] = call() })
	}
	close(start)
	done.Wait()
	return errs
}

func TestASaveFromAnOldFormChangesNothing(t *testing.T) {
	e := newEnv(t)
	an, admin := e.user("an@example.com"), e.user("admin@example.com")
	ws := e.workspace("Kho", an, admin)
	old := e.add(an, 0, "KPI")
	moved, err := e.Update(ctx, admin, old.ID, Patch{Workspace: &ws, Meaning: p("chỉ của Kho")})
	e.check(err)
	if moved.Version == old.Version {
		t.Fatalf("the version stays %d", moved.Version)
	}
	logged := len(e.log)
	_, err = e.Update(ctx, an, old.ID, Patch{Version: &old.Version, Meaning: p("sửa lỗi gõ"), Workspace: p(int64(0))})
	e.refused(ErrStale, err)
	kept, err := e.Get(ctx, an, old.ID)
	e.check(err)
	if kept.WorkspaceID != ws || kept.Meaning != "chỉ của Kho" || kept.Version != moved.Version || len(e.log) != logged {
		t.Errorf("after a refused save: %+v, audit %v", kept, e.log[logged:])
	}
	_, err = e.Update(ctx, an, old.ID, Patch{Version: &kept.Version, Meaning: p("đã sửa")})
	e.check(err)
}

func TestPartialChangesAtOnceAreAllKept(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	term := e.add(an, 0, "KPI")
	for i := range 100 {
		meaning, spellings := fmt.Sprint("nghĩa ", i), []string{fmt.Sprint("cách ", i)}
		for _, err := range together(
			func() error { _, err := e.Update(ctx, an, term.ID, Patch{Meaning: &meaning}); return err },
			func() error { _, err := e.Update(ctx, an, term.ID, Patch{Spellings: &spellings}); return err },
		) {
			e.check(err)
		}
		got, err := e.Get(ctx, an, term.ID)
		e.check(err)
		if got.Meaning != meaning || !slices.Equal(got.Spellings, spellings) {
			t.Fatalf("round %d lost a change: %+v", i, got)
		}
	}
}

func TestAddsAtOnceKeepTheRules(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	add := func(term string) func() error {
		return func() error { _, err := e.Add(ctx, an, Input{Term: term, Meaning: "x"}); return err }
	}
	added := func(errs []error) (n int) {
		for _, err := range errs {
			if err == nil {
				n++
			} else {
				e.refused(pages.ErrInvalid, err)
			}
		}
		return n
	}
	if n := added(together(add("KPI"), add("KPI"), add("KPI"))); n != 1 {
		t.Errorf("the same term was added %d times", n)
	}
	_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO glossary_terms(term, meaning, author_id, updated_at) SELECT 'từ ' || i, 'x', ?, 1 FROM n`, MaxTerms-1, an.ID)
	e.check(err)
	if n := added(together(add("một"), add("hai"))); n != 1 || len(e.names(an)) != MaxTerms {
		t.Errorf("one place left: %d added, %d terms", n, len(e.names(an)))
	}
}

func TestMembershipThroughAGroupCountsUntilItEnds(t *testing.T) {
	e := newEnv(t)
	an, binh, admin := e.user("an@example.com"), e.user("binh@example.com"), e.user("admin@example.com")
	ws := e.workspace("Kho", an)
	secret := e.add(an, ws, "Mật")
	g, err := e.ps.CreateGroup(ctx, admin, "Nhóm kho")
	e.check(err)
	e.check(e.ps.AddWorkspaceMember(ctx, admin, ws, 0, g.ID))
	if got := e.names(binh); len(got) != 0 {
		t.Errorf("before joining the group: %v", got)
	}
	e.check(e.ps.AddGroupMember(ctx, admin, g.ID, binh.ID))
	if got := e.names(binh); !slices.Equal(got, []string{"Mật"}) {
		t.Errorf("in the group: %v", got)
	}
	his := e.add(binh, ws, "Kệ")
	e.check(e.ps.RemoveGroupMember(ctx, admin, g.ID, binh.ID))
	if got := e.names(binh); len(got) != 0 {
		t.Errorf("after leaving the group: %v", got)
	}
	for _, id := range []int64{secret.ID, his.ID} {
		_, err = e.Update(ctx, binh, id, Patch{Meaning: p("x")})
		e.refused(pages.ErrNotFound, err)
		e.refused(pages.ErrNotFound, e.Delete(ctx, binh, id))
	}
	_, err = e.Add(ctx, binh, Input{Term: "Lại", Meaning: "x", Workspace: ws})
	e.refused(pages.ErrNotFound, err)
}

func TestAnAdministratorCountsTheTermsOfEveryWorkspace(t *testing.T) {
	e := newEnv(t)
	an, admin := e.user("an@example.com"), e.user("admin@example.com")
	ws, empty := e.workspace("Kho", an), e.workspace("Trống")
	e.add(an, 0, "Chung")
	e.add(an, ws, "Một")
	e.add(an, ws, "Hai")
	got, err := e.CountByWorkspace(ctx, admin)
	e.check(err)
	if got[ws] != 2 || got[empty] != 0 || got[0] != 0 {
		t.Errorf("counts = %v", got)
	}
	_, err = e.CountByWorkspace(ctx, an)
	e.refused(pages.ErrForbidden, err)
}

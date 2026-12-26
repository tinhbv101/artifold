package pages

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

func (e *env) under(t *testing.T, u auth.User, parent Page, title string) Page {
	t.Helper()
	p := e.create(t, u, title)
	must(t, e.svc.SetParent(context.Background(), u, p.ID, parent.ID, -1, ""))
	err := e.svc.SetInherit(context.Background(), u, p.ID, true, "")
	if grows := (*AudienceError)(nil); errors.As(err, &grows) {
		err = e.svc.SetInherit(context.Background(), u, p.ID, true, grows.Hash)
	}
	must(t, err)
	return p
}

func (e *env) opens(t *testing.T, u auth.User, p Page) bool {
	t.Helper()
	_, err := e.svc.Get(context.Background(), u, p.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

func TestSharePreviewCountsParentsAndSubpagesOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, binh := e.user(t, "owner@x.com"), e.user(t, "binh@x.com")
	top := e.create(t, owner, "Sổ tay")
	chosen, other := e.under(t, owner, top, "Quy trình"), e.under(t, owner, top, "Bảng lương")
	alone := e.create(t, owner, "Riêng")
	ids := []string{top.ID, chosen.ID, alone.ID}
	to := ShareTarget{Email: binh.Email}
	opened, err := e.svc.PreviewShare(ctx, owner, ids, to, RoleView)
	must(t, err)
	if opened == nil || opened.Users != 1 || opened.Pages != 4 {
		t.Fatalf("preview = %+v", opened)
	}
	beyond := opened.Beyond(ids)
	if beyond == nil || !slices.Equal(beyond.PageIDs(), []string{other.ID}) || beyond.Users != 1 {
		t.Fatalf("beyond the batch = %+v", beyond)
	}
	for _, p := range []Page{top, chosen, other, alone} {
		if e.opens(t, binh, p) {
			t.Fatalf("the preview opened %q", p.Title)
		}
	}
	for _, id := range ids {
		if err := e.svc.ShareWithin(ctx, owner, id, to, RoleView, opened); err != nil {
			t.Errorf("share %s = %v", id, err)
		}
	}
	for _, p := range []Page{top, chosen, other, alone} {
		if !e.opens(t, binh, p) {
			t.Errorf("%q is not shared", p.Title)
		}
	}
	if again, err := e.svc.PreviewShare(ctx, owner, ids, to, RoleView); err != nil || again != nil {
		t.Errorf("nothing is left to open, got %+v, %v", again, err)
	}
}

func TestShareWithinStopsAtAnAudienceNobodySaw(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, binh, chi := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "binh@x.com"), e.user(t, "chi@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "Kế toán")
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, g.ID, binh.ID))
	p, to := e.create(t, owner, "Sổ quỹ"), ShareTarget{Group: g.ID}
	opened, err := e.svc.PreviewShare(ctx, owner, []string{p.ID}, to, RoleView)
	must(t, err)
	must(t, e.svc.AddGroupMember(ctx, admin, g.ID, chi.ID))
	if err := e.svc.ShareWithin(ctx, owner, p.ID, to, RoleView, opened); !errors.Is(err, ErrAudience) {
		t.Fatalf("a group that grew meanwhile = %v", err)
	}
	if e.opens(t, binh, p) || e.opens(t, chi, p) {
		t.Fatal("the page was shared anyway")
	}
	if err := e.svc.ShareWithin(ctx, owner, p.ID, to, RoleEdit, opened); !errors.Is(err, ErrAudience) {
		t.Errorf("a higher role than was shown = %v", err)
	}
	if err := e.svc.ShareWithin(ctx, owner, p.ID, to, RoleView, nil); !errors.Is(err, ErrAudience) {
		t.Errorf("nothing was shown = %v", err)
	}
	if err := e.svc.ShareWithin(ctx, binh, p.ID, to, RoleView, opened); !errors.Is(err, ErrNotFound) {
		t.Errorf("a stranger sharing = %v", err)
	}
}

func TestABatchNeverLowersARole(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, binh := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "binh@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "Kế toán")
	must(t, err)
	p := e.create(t, owner, "Sổ quỹ")
	must(t, e.svc.SetShare(ctx, owner, p.ID, binh.Email, RoleEdit))
	must(t, e.svc.SetGroupShare(ctx, owner, p.ID, g.ID, RoleEdit))
	for _, to := range []ShareTarget{{Email: "Binh@x.com"}, {Group: g.ID}} {
		for _, r := range []Role{RoleView, RoleEdit} {
			if err := e.svc.ShareWithin(ctx, owner, p.ID, to, r, nil); !errors.Is(err, ErrHasRole) {
				t.Errorf("%+v as %v = %v", to, r, err)
			}
		}
	}
	shares, err := e.svc.ListShares(ctx, owner, p.ID)
	must(t, err)
	groups, err := e.svc.ListGroupShares(ctx, owner, p.ID)
	must(t, err)
	if shares[0].Role != RoleEdit || groups[0].Role != RoleEdit {
		t.Errorf("roles = %v, %v", shares, groups)
	}
}

func TestRestorePreviewSeesAccessThatNeedsBothPages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, binh := e.user(t, "owner@x.com"), e.user(t, "binh@x.com")
	top := e.create(t, owner, "Sổ tay")
	sub := e.under(t, owner, top, "Quy trình")
	live := e.create(t, owner, "Đang dùng")
	must(t, e.svc.SetShare(ctx, owner, top.ID, binh.Email, RoleView))
	for _, order := range [][]string{{top.ID, sub.ID}, {sub.ID, top.ID}} {
		for _, id := range order {
			moved, err := e.svc.Trash(ctx, owner, id)
			if err != nil || !moved {
				t.Fatalf("trash = %v, %v", moved, err)
			}
		}
		back, err := e.svc.PreviewRestore(ctx, owner, append(order, live.ID))
		must(t, err)
		if back == nil || !slices.Equal(back.PageIDs(), []string{sub.ID}) || back.Users != 1 {
			t.Fatalf("order %v: preview = %+v", order, back)
		}
		if p, err := e.svc.Get(ctx, owner, sub.ID); err != nil || p.DeletedAt == nil {
			t.Fatalf("the preview restored a page: %v, %v", p.DeletedAt, err)
		}
		for _, id := range order {
			must(t, e.svc.RestoreIf(ctx, owner, id, back.Allows))
		}
		if !e.opens(t, binh, sub) {
			t.Error("the inherited access did not come back")
		}
	}
}

func TestTrashTellsWhetherItMovedThePage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, binh := e.user(t, "owner@x.com"), e.user(t, "binh@x.com")
	top := e.create(t, owner, "Sổ tay")
	sub := e.under(t, owner, top, "Quy trình")
	must(t, e.svc.SetShare(ctx, owner, top.ID, binh.Email, RoleEdit))
	if _, err := e.svc.Trash(ctx, binh, top.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("an editor = %v", err)
	}
	for _, want := range []bool{true, false} {
		if moved, err := e.svc.Trash(ctx, owner, top.ID); err != nil || moved != want {
			t.Errorf("trash = %v, %v, want %v", moved, err, want)
		}
	}
	if p, err := e.svc.Get(ctx, owner, sub.ID); err != nil || p.DeletedAt != nil || p.ParentID != top.ID {
		t.Errorf("the subpage = %+v, %v", p, err)
	}
	if e.opens(t, binh, sub) {
		t.Error("a subpage still inherits from a page in the trash")
	}
}

func TestAddAndRemoveOneTag(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, binh := e.user(t, "owner@x.com"), e.user(t, "binh@x.com")
	p := e.create(t, owner, "Sổ quỹ")
	_, err := e.svc.SetTags(ctx, owner, p.ID, []string{"2026", "tiền"})
	must(t, err)
	must(t, e.svc.AddTag(ctx, owner, p.ID, " #Quý 4 "))
	must(t, e.svc.AddTag(ctx, owner, p.ID, "quý 4"))
	must(t, e.svc.RemoveTag(ctx, owner, p.ID, "Tiền"))
	must(t, e.svc.RemoveTag(ctx, owner, p.ID, "không có"))
	got, err := e.svc.Get(ctx, owner, p.ID)
	if err != nil || !slices.Equal(got.Tags, []string{"2026", "quý 4"}) {
		t.Errorf("tags = %v, %v", got.Tags, err)
	}
	for _, bad := range []string{"", " # ", "a,b"} {
		if err := e.svc.AddTag(ctx, owner, p.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("tag %q = %v", bad, err)
		}
	}
	must(t, e.svc.SetShare(ctx, owner, p.ID, binh.Email, RoleView))
	if err := e.svc.AddTag(ctx, binh, p.ID, "x"); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer = %v", err)
	}
	for i := range maxTags - 2 {
		must(t, e.svc.AddTag(ctx, owner, p.ID, fmt.Sprint("t", i)))
	}
	if err := e.svc.AddTag(ctx, owner, p.ID, "một nữa"); !errors.Is(err, ErrInvalid) {
		t.Errorf("one tag too many = %v", err)
	}
}

func TestTogetherAnnouncesOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, binh, chi := e.user(t, "owner@x.com"), e.user(t, "binh@x.com"), e.user(t, "chi@x.com")
	top, alone := e.create(t, owner, "Sổ tay"), e.create(t, owner, "Riêng")
	must(t, e.svc.SetShare(ctx, owner, top.ID, chi.Email, RoleEdit))
	hers := e.under(t, chi, top, "Của Chi")
	single, opened, batches := 0, 0, []Batch{}
	e.svc.OnShare(func(string, auth.User, string) { single++ })
	e.svc.OnSubpageOpened(func(string, string, int64, auth.User) { opened++ })
	e.svc.OnBatch(func(b Batch) { batches = append(batches, b) })
	e.svc.Together(ctx, owner, func(ctx context.Context) {
		for _, id := range []string{top.ID, alone.ID} {
			must(t, e.svc.SetShare(ctx, owner, id, binh.Email, RoleView))
		}
		must(t, e.svc.SetShare(ctx, owner, alone.ID, binh.Email, RoleEdit))
	})
	if single != 0 || opened != 0 || len(batches) != 1 {
		t.Fatalf("%d single notes, %d subpage notes, %d batches", single, opened, len(batches))
	}
	b := batches[0]
	if b.Actor.ID != owner.ID || !slices.Equal(b.Shared[binh.Email], []string{top.ID, alone.ID}) || !slices.Equal(b.Opened[chi.ID], []string{hers.ID}) {
		t.Errorf("batch = %+v", b)
	}
	e.svc.Together(ctx, owner, func(context.Context) {})
	if len(batches) != 1 {
		t.Error("an empty batch is announced")
	}
	must(t, e.svc.SetShare(ctx, owner, e.create(t, owner, "Khác").ID, binh.Email, RoleView))
	if single != 1 {
		t.Errorf("a share outside a batch announced %d times", single)
	}
}

func TestSharingAHundredPagesIsQuick(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "Cả phòng")
	must(t, err)
	for i := range 30 {
		must(t, e.svc.AddGroupMember(ctx, admin, g.ID, e.user(t, fmt.Sprintf("u%d@x.com", i)).ID))
	}
	var ids []string
	for i := range MaxBulk {
		ids = append(ids, e.create(t, owner, fmt.Sprint("Trang ", i)).ID)
	}
	at := time.Now()
	opened, err := e.svc.PreviewShare(ctx, owner, ids, ShareTarget{Group: g.ID}, RoleView)
	must(t, err)
	previewed := time.Since(at)
	for _, id := range ids {
		must(t, e.svc.ShareWithin(ctx, owner, id, ShareTarget{Group: g.ID}, RoleView, opened))
	}
	t.Logf("preview %v, all %v", previewed, time.Since(at))
	if opened.Pages != MaxBulk || opened.Users != 30 {
		t.Errorf("opened = %d people, %d pages", opened.Users, opened.Pages)
	}
	if took := time.Since(at); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestAPreviewForSomeoneNewLeavesNothingBehind(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@x.com")
	must(t, e.users.AddAllowed(context.Background(), "moi@x.com"))
	top := e.create(t, owner, "Sổ tay")
	sub := e.under(t, owner, top, "Bảng lương")
	to := ShareTarget{Email: "Moi@x.com"}
	state := func() (n [2]int) {
		t.Helper()
		must(t, e.svc.db.QueryRow(`SELECT (SELECT COUNT(*) FROM users), (SELECT COUNT(*) FROM page_shares)`).Scan(&n[0], &n[1]))
		return n
	}
	before := state()
	unchanged := func(when string) {
		t.Helper()
		if got := state(); got != before {
			t.Errorf("%s: users and shares = %v, want %v", when, got, before)
		}
	}
	preview := func(ctx context.Context) (*AudienceError, error) {
		return e.svc.PreviewShare(ctx, owner, []string{top.ID}, to, RoleView)
	}
	opened, err := preview(context.Background())
	must(t, err)
	if beyond := opened.Beyond([]string{top.ID}); beyond == nil || beyond.Users != 1 || !slices.Equal(beyond.PageIDs(), []string{sub.ID}) {
		t.Fatalf("preview = %+v", opened)
	}
	unchanged("after a preview")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := preview(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("a preview for a request that is gone = %v", err)
	}
	unchanged("after a cancelled request")
	defer func(d time.Duration) { previewTime = d }(previewTime)
	previewTime = 0
	if _, err := preview(context.Background()); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "hãy chọn ít trang hơn") {
		t.Errorf("a preview that takes too long = %v", err)
	}
	unchanged("after an error")

	must(t, e.svc.ShareWithin(context.Background(), owner, top.ID, to, RoleView, opened))
	if opens := e.opens(t, e.user(t, "moi@x.com"), sub); !opens {
		t.Error("the subpage does not open after the first sign-in")
	}
}

func TestSharePreviewIsWhatSharingDoes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, chi := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "chi@x.com")
	g, err := e.svc.CreateGroup(ctx, admin, "Kế toán")
	must(t, err)
	for _, u := range []auth.User{owner, chi, e.user(t, "binh@x.com"), e.user(t, "dung@x.com")} {
		must(t, e.svc.AddGroupMember(ctx, admin, g.ID, u.ID))
	}
	top := e.create(t, owner, "Sổ tay")
	mid := e.under(t, owner, top, "Quy trình")
	low := e.under(t, owner, mid, "Bước một")
	closed := e.create(t, owner, "Không kế thừa")
	must(t, e.svc.SetParent(ctx, owner, closed.ID, top.ID, -1, ""))
	gone := e.under(t, owner, top, "Đã bỏ")
	below := e.under(t, owner, gone, "Dưới trang đã bỏ")
	_, err = e.svc.Trash(ctx, owner, gone.ID)
	must(t, err)
	must(t, e.svc.SetShare(ctx, owner, mid.ID, chi.Email, RoleEdit))
	must(t, e.svc.SetTeamAccess(ctx, owner, low.ID, RoleView))
	byPage, err := e.svc.prepared(ctx, pageAudience)
	must(t, err)
	all := []string{top.ID, mid.ID, low.ID, closed.ID, below.ID}
	for _, c := range []struct {
		to   ShareTarget
		role Role
	}{{ShareTarget{Email: "binh@x.com"}, RoleView}, {ShareTarget{Group: g.ID}, RoleView}, {ShareTarget{Group: g.ID}, RoleEdit}} {
		ids := []string{low.ID, top.ID}
		want, err := e.svc.PreviewShare(ctx, owner, ids, c.to, c.role)
		must(t, err)
		before, err := grantsOn(ctx, byPage, all)
		must(t, err)
		for _, id := range ids {
			must(t, e.svc.ShareWithin(ctx, owner, id, c.to, c.role, want))
		}
		after, err := grantsOn(ctx, byPage, all)
		must(t, err)
		if got := growth(before, after); got == nil || want == nil || !maps.Equal(got.gains, want.gains) {
			t.Errorf("%+v as %v: opened %+v, the preview said %+v", c.to, c.role, got, want)
		}
	}
}

func TestARestorePreviewIsAlwaysUndone(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "Sổ tay")
	_, err := e.svc.Trash(context.Background(), owner, p.ID)
	must(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	defer func(d time.Duration) { previewTime = d }(previewTime)
	for _, c := range []struct {
		ctx   context.Context
		limit time.Duration
		want  error
	}{{context.Background(), time.Minute, nil}, {context.Background(), 0, ErrInvalid}, {ctx, time.Minute, context.Canceled}} {
		previewTime = c.limit
		if _, err := e.svc.PreviewRestore(c.ctx, owner, []string{p.ID}); !errors.Is(err, c.want) {
			t.Errorf("preview = %v, want %v", err, c.want)
		}
		if got, err := e.svc.Get(context.Background(), owner, p.ID); err != nil || got.DeletedAt == nil {
			t.Errorf("after %v the page is out of the trash: %v", c.want, err)
		}
	}
}

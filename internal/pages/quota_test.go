package pages

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestStorageQuota(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner, editor := e.user(t, "admin@example.com"), e.user(t, "owner@x.com"), e.user(t, "editor@x.com")
	p := e.create(t, owner, "p")
	used, err := e.svc.Usage(ctx, owner.ID)
	must(t, err)
	if want := int64(len("v1") + len("body{}")); used != want {
		t.Fatalf("Usage = %d, want %d", used, want)
	}
	if q, err := e.svc.Quota(ctx, owner.ID); err != nil || q != 0 {
		t.Fatalf("default quota = %d, %v; want unlimited", q, err)
	}
	if err := e.svc.SetQuota(ctx, owner, owner.ID, 100); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin SetQuota = %v", err)
	}
	if err := e.svc.SetQuota(ctx, admin, owner.ID, -1); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative quota = %v", err)
	}
	must(t, e.svc.SetQuota(ctx, admin, owner.ID, used+10))
	must(t, e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit))

	big := []File{{Path: "index.html", Data: []byte(strings.Repeat("x", 11))}}
	_, err = e.svc.Create(ctx, owner, "q", big)
	if !errors.Is(err, ErrQuota) || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "dung lượng") {
		t.Errorf("Create over quota = %v", err)
	}
	if _, err := e.svc.NewVersion(ctx, editor, p.ID, 1, big, nil); !errors.Is(err, ErrQuota) {
		t.Errorf("editor NewVersion on owner's page over quota = %v", err)
	}
	if _, err := e.svc.Create(ctx, editor, "own", big); err != nil {
		t.Errorf("editor's own page = %v", err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, []File{{Path: "index.html", Data: []byte("tiny")}}, nil); err != nil {
		t.Errorf("small version within quota = %v", err)
	}
	if err := e.svc.CheckLiveQuota(ctx, p.ID); err != nil {
		t.Errorf("CheckLiveQuota under quota = %v", err)
	}
	must(t, e.svc.SetQuota(ctx, admin, owner.ID, 1))
	if err := e.svc.CheckLiveQuota(ctx, p.ID); !errors.Is(err, ErrQuota) {
		t.Errorf("CheckLiveQuota over quota = %v", err)
	}
	must(t, e.svc.Delete(ctx, owner, p.ID))
	if used, _ := e.svc.Usage(ctx, owner.ID); used != 0 {
		t.Errorf("trashed pages still count: %d", used)
	}
	must(t, e.svc.SetQuota(ctx, admin, owner.ID, 0))
	if _, err := e.svc.Create(ctx, owner, "free", big); err != nil {
		t.Errorf("quota removed: %v", err)
	}
	list, err := e.svc.Usages(ctx, admin)
	must(t, err)
	if len(list) < 3 || list[0].Email == "" {
		t.Errorf("Usages = %+v", list)
	}
	if _, err := e.svc.Usages(ctx, owner); !errors.Is(err, ErrForbidden) {
		t.Errorf("non-admin Usages = %v", err)
	}
}

func TestDraftsCountAgainstThePageOwnersQuota(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, ed := e.user(t, "owner@x.com"), e.user(t, "ed@x.com")
	p := e.create(t, owner, "p")
	before, err := e.svc.Usage(ctx, owner.ID)
	must(t, err)
	if _, err := e.svc.db.Exec(`INSERT INTO live_drafts (page_id, user_id, base_seq, base, records, created_at, used_at) VALUES (?, ?, 0, 'đđ', '12345', 0, 0)`, p.ID, ed.ID); err != nil {
		t.Fatal(err)
	}
	after, err := e.svc.Usage(ctx, owner.ID)
	must(t, err)
	if after-before != 9 {
		t.Errorf("usage grew by %d, want 9 bytes", after-before)
	}
	if n, _ := e.svc.Usage(ctx, ed.ID); n != 0 {
		t.Errorf("the draft's author is charged %d", n)
	}
}

func TestTurningTheLinkOffClosesPublicFiles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	for name, off := range map[string]func(id string) error{
		"link off": func(id string) error { return e.svc.DisablePublicLink(ctx, owner, id) },
		"trash": func(id string) error {
			return errors.Join(e.svc.Delete(ctx, owner, id), e.svc.Restore(ctx, owner, id, ""))
		},
		"owner removed": func(string) error { return e.users.RemoveAllowed(ctx, owner.Email) },
	} {
		must(t, e.users.AddAllowed(ctx, owner.Email))
		p := e.create(t, owner, "p")
		_, err := e.svc.EnablePublicLink(ctx, owner, p.ID)
		must(t, err)
		must(t, e.svc.SetAttachmentsPublic(ctx, owner, p.ID, true))
		must(t, off(p.ID))
		if on, err := e.svc.AttachmentsPublic(ctx, p.ID); err != nil || on {
			t.Errorf("%s: files still public = %v %v", name, on, err)
		}
	}
}

func TestUploadsAtOnceStayWithinTheQuota(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@x.com")
	p := e.create(t, owner, "p")
	used, err := e.svc.Usage(ctx, owner.ID)
	must(t, err)
	body := strings.Repeat("x", 1000)
	must(t, e.svc.SetQuota(ctx, admin, owner.ID, used+1500))
	var wg sync.WaitGroup
	var stored atomic.Int32
	for range 12 {
		wg.Go(func() {
			_, err := e.svc.AddAttachment(ctx, owner, p.ID, "a.txt", strings.NewReader(body))
			if err == nil {
				stored.Add(1)
			} else if !errors.Is(err, ErrQuota) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if stored.Load() != 1 {
		t.Errorf("%d uploads fit in the room for one", stored.Load())
	}
}

func TestTheDefaultQuotaHoldsForWhoeverHasNoneOfTheirOwn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, an, binh := e.user(t, "admin@example.com"), e.user(t, "an@x.com"), e.user(t, "binh@x.com")
	e.create(t, an, "p")
	trashed := e.create(t, an, "q")
	must(t, e.svc.Delete(ctx, an, trashed.ID))
	limits := func(want ...int64) {
		t.Helper()
		for i, u := range []int64{an.ID, binh.ID} {
			if q, err := e.svc.Quota(ctx, u); err != nil || q != want[i] {
				t.Errorf("quota %d = %d, %v; want %d", i, q, err, want[i])
			}
		}
	}
	if err := e.svc.SetDefaultQuota(ctx, an, 5); !errors.Is(err, ErrForbidden) {
		t.Errorf("a member set the default: %v", err)
	}
	if err := e.svc.SetDefaultQuota(ctx, admin, -1); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative default = %v", err)
	}
	must(t, e.svc.SetDefaultQuota(ctx, admin, 5))
	must(t, e.svc.SetQuota(ctx, admin, binh.ID, 1000))
	limits(5, 1000)
	big := []File{{Path: "index.html", Data: []byte(strings.Repeat("x", 9))}}
	if _, err := e.svc.Create(ctx, an, "r", big); !errors.Is(err, ErrQuota) {
		t.Errorf("a page over the default = %v", err)
	}
	must(t, e.svc.SetQuota(ctx, admin, an.ID, 0))
	limits(0, 1000)
	if _, err := e.svc.Create(ctx, an, "r", big); err != nil {
		t.Errorf("a member without a limit = %v", err)
	}
	list, err := e.svc.Usages(ctx, admin)
	must(t, err)
	for _, x := range list {
		switch x.ID {
		case an.ID:
			if !x.Own || x.Quota != 0 || x.Trash != 8 {
				t.Errorf("an = %+v", x)
			}
		case binh.ID:
			if !x.Own || x.Quota != 1000 {
				t.Errorf("binh = %+v", x)
			}
		case admin.ID:
			if x.Own || x.Quota != 5 {
				t.Errorf("admin = %+v", x)
			}
		}
	}
	if err := e.svc.UseDefaultQuota(ctx, an, an.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("a member dropped their quota: %v", err)
	}
	must(t, e.svc.UseDefaultQuota(ctx, admin, an.ID))
	limits(5, 1000)
	must(t, e.svc.SetDefaultQuota(ctx, admin, 0))
	limits(0, 1000)
}

func TestStorageSaysWhenItIsNearlyFull(t *testing.T) {
	for _, c := range []struct {
		used, quota int64
		percent     int
		high, full  bool
	}{{500, 0, 0, false, false}, {79, 100, 79, false, false}, {80, 100, 80, true, false}, {999, 1000, 99, true, false}, {100, 100, 100, true, true}, {300, 100, 300, true, true}} {
		s := Storage{c.used, c.quota}
		if s.Percent() != c.percent || s.High() != c.high || s.Full() != c.full {
			t.Errorf("%d of %d = %d%% high %v full %v", c.used, c.quota, s.Percent(), s.High(), s.Full())
		}
	}
}

func TestAPageComesBackFromTheTrashOnlyWithinTheQuota(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, an := e.user(t, "admin@example.com"), e.user(t, "an@x.com")
	big := func(title string) Page {
		p, err := e.svc.Create(ctx, an, title, []File{{Path: "index.html", Data: []byte(strings.Repeat("x", 60))}})
		must(t, err)
		return p
	}
	must(t, e.svc.SetQuota(ctx, admin, an.ID, 100))
	first := big("một")
	must(t, e.svc.Delete(ctx, an, first.ID))
	second := big("hai")
	asked := false
	err := e.svc.RestoreIf(ctx, an, first.ID, func(*AudienceError) error { asked = true; return nil })
	if !errors.Is(err, ErrQuota) || !strings.Contains(err.Error(), "khôi phục") || asked {
		t.Errorf("restoring over the quota = %v, asked %v", err, asked)
	}
	if p, err := e.svc.Get(ctx, an, first.ID); err != nil || p.DeletedAt == nil {
		t.Errorf("the refused page = %+v %v", p.DeletedAt, err)
	}
	must(t, e.svc.Delete(ctx, an, second.ID))
	must(t, e.svc.Restore(ctx, an, first.ID, ""))
	must(t, e.svc.SetQuota(ctx, admin, an.ID, 120))
	must(t, e.svc.Restore(ctx, an, second.ID, ""))
}

package pages

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestOldVersionsAreDeletedForGoodAndFreeSpace(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	an, binh := e.user(t, "an@x.com"), e.user(t, "binh@x.com")
	files := func(n int) []File {
		return []File{{Path: "index.html", Data: []byte(strings.Repeat("x", n))}}
	}
	p, err := e.svc.Create(ctx, an, "Trang", files(10))
	must(t, err)
	must(t, e.svc.SetShare(ctx, an, p.ID, binh.Email, RoleEdit))
	for v := 1; v < 5; v++ {
		_, err := e.svc.NewVersion(ctx, an, p.ID, v, files(10*(v+1)), nil)
		must(t, err)
	}
	numbers := func() (out []int) {
		vs, err := e.svc.ListVersions(ctx, an, p.ID)
		must(t, err)
		for _, v := range vs {
			out = append(out, v.Number)
		}
		return out
	}
	fails := func(what string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) || !slices.Equal(numbers(), []int{5, 4, 3, 2, 1}) {
			t.Errorf("%s = %v, versions %v", what, err, numbers())
		}
	}
	fails("by an editor", e.svc.DeleteVersion(ctx, binh, p.ID, 1), ErrForbidden)
	fails("the current one", e.svc.DeleteVersion(ctx, an, p.ID, 5), ErrInvalid)
	fails("one that is not there", e.svc.DeleteVersion(ctx, an, p.ID, 9), ErrNotFound)
	must(t, e.svc.Lock(ctx, an, p.ID))
	fails("on a locked page", e.svc.DeleteOldVersions(ctx, an, p.ID), ErrLocked)
	must(t, e.svc.Unlock(ctx, an, p.ID))
	must(t, e.svc.Delete(ctx, an, p.ID))
	if err := e.svc.DeleteOldVersions(ctx, an, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("in the trash = %v", err)
	}
	must(t, e.svc.Restore(ctx, an, p.ID, ""))

	must(t, e.svc.DeleteVersion(ctx, an, p.ID, 3))
	if _, err := e.svc.ReadFiles(ctx, an, p.ID, 3); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted version reads %v", err)
	}
	if _, err := os.Stat(e.svc.versionDir(p.ID, 3)); !os.IsNotExist(err) {
		t.Errorf("its files stay: %v", err)
	}
	_, err = e.svc.db.Exec(`INSERT INTO read_rounds(page_id, round, asker_id, version, seq, created_at) VALUES (?, 1, ?, 1, 0, 1), (?, 2, ?, 2, 0, 2)`, p.ID, an.ID, p.ID, an.ID)
	must(t, err)
	if err := e.svc.DeleteVersion(ctx, an, p.ID, 2); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "đã đọc") {
		t.Errorf("the version people are asked to have read = %v", err)
	}
	must(t, e.svc.DeleteOldVersions(ctx, an, p.ID))
	if got := numbers(); !slices.Equal(got, []int{5, 2}) {
		t.Errorf("left %v", got)
	}
	if st, err := e.svc.Storage(ctx, an.ID); err != nil || st.Used != 70 {
		t.Errorf("used %d %v, want 70", st.Used, err)
	}
	if next, err := e.svc.NewVersion(ctx, binh, p.ID, 5, files(1), nil); err != nil || next.CurrentVersion != 6 {
		t.Errorf("the next version = %d %v", next.CurrentVersion, err)
	}
}

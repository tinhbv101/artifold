package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

type lockEnv struct {
	*handEnv
	ed, ed2 auth.User
	log     []string
}

func newLockEnv(t *testing.T) *lockEnv {
	t.Helper()
	e := &lockEnv{handEnv: newHandEnv(t)}
	e.ed, e.ed2 = e.user(t, "ed@example.com"), e.user(t, "ed2@example.com")
	for u, r := range map[string]Role{e.ed.Email: RoleEdit, e.ed2.Email: RoleEdit, e.reader.Email: RoleView} {
		must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, u, r))
	}
	e.svc.OnAudit(func(_ context.Context, actor int64, action, page string, details map[string]any) {
		e.log = append(e.log, fmt.Sprint(actor, action, page, details))
	})
	e.touched = nil
	return e
}

func (e *lockEnv) get(u auth.User) Page {
	e.t.Helper()
	p, err := e.svc.Get(e.ctx, u, e.page.ID)
	must(e.t, err)
	return p
}

func (e *lockEnv) want(name string, got, want error) {
	e.t.Helper()
	if !errors.Is(got, want) {
		e.t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestLockSaysWhoAndWhenAndUnlockForgets(t *testing.T) {
	e := newLockEnv(t)
	must(t, e.svc.Lock(e.ctx, e.owner, e.page.ID))
	at := e.clock.now().UTC()
	p := e.get(e.reader)
	if p.LockedAt == nil || !p.LockedAt.Equal(at.Truncate(time.Second)) || p.LockedByID != e.owner.ID || p.LockedBy != "owner@example.com" && p.LockedBy != e.owner.Name {
		t.Fatalf("locked page = %+v", p)
	}
	if !slices.Equal(e.touched, []string{e.page.ID}) {
		t.Errorf("open tabs told = %v", e.touched)
	}
	e.clock.add(time.Hour)
	must(t, e.svc.Lock(e.ctx, e.owner, e.page.ID))
	if again := e.get(e.owner); !again.LockedAt.Equal(*p.LockedAt) || len(e.touched) != 1 {
		t.Errorf("a second lock moved the time to %v and told %v", again.LockedAt, e.touched)
	}
	must(t, e.svc.Unlock(e.ctx, e.owner, e.page.ID))
	if p := e.get(e.reader); p.LockedAt != nil || p.LockedByID != 0 || p.LockedBy != "" || len(e.touched) != 2 {
		t.Errorf("unlocked page = %+v, told %v", p, e.touched)
	}
	must(t, e.svc.Unlock(e.ctx, e.owner, e.page.ID))
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, e.page.ID, true))
	who, page := e.owner.ID, e.page.ID
	if want := []string{fmt.Sprint(who, "lock", page, "map[]"), fmt.Sprint(who, "unlock", page, "map[]"), fmt.Sprint(who, "lock_editors", page, "map[on:true]")}; !slices.Equal(e.log, want) {
		t.Errorf("audit = %v, want %v", e.log, want)
	}
}

func TestWhoMayLockAndUnlock(t *testing.T) {
	e := newLockEnv(t)
	id := e.page.ID
	may := func(u auth.User) string {
		p := e.get(u)
		return fmt.Sprint(p.CanLock, p.CanUnlock)
	}
	e.want("a reader locks", e.svc.Lock(e.ctx, e.reader, id), ErrForbidden)
	e.want("an editor locks", e.svc.Lock(e.ctx, e.ed, id), ErrForbidden)
	e.want("a stranger locks", e.svc.Lock(e.ctx, e.heir, id), ErrNotFound)
	e.want("an editor changes who may", e.svc.SetEditorsLock(e.ctx, e.ed, id, true), ErrForbidden)
	if may(e.owner) != "true false" || may(e.ed) != "false false" {
		t.Errorf("open page: owner %s, editor %s", may(e.owner), may(e.ed))
	}
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, true))
	if !e.get(e.owner).EditorsLock || may(e.ed) != "true false" || may(e.reader) != "false false" {
		t.Errorf("allowed: editor %s, reader %s", may(e.ed), may(e.reader))
	}
	e.want("a reader still locks", e.svc.Lock(e.ctx, e.reader, id), ErrForbidden)

	must(t, e.svc.Lock(e.ctx, e.ed, id))
	if may(e.ed) != "false true" || may(e.ed2) != "false false" || may(e.owner) != "false true" {
		t.Errorf("locked by ed: ed %s, ed2 %s, owner %s", may(e.ed), may(e.ed2), may(e.owner))
	}
	e.want("another editor unlocks", e.svc.Unlock(e.ctx, e.ed2, id), ErrForbidden)
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, false))
	must(t, e.svc.Unlock(e.ctx, e.ed, id))

	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, true))
	must(t, e.svc.Lock(e.ctx, e.ed, id))
	must(t, e.svc.SetShare(e.ctx, e.owner, id, e.ed.Email, RoleView))
	e.want("a former editor unlocks", e.svc.Unlock(e.ctx, e.ed, id), ErrForbidden)
	must(t, e.svc.Unlock(e.ctx, e.owner, id))
	must(t, e.svc.Lock(e.ctx, e.ed2, id))
	must(t, e.svc.Lock(e.ctx, e.owner, id))
	if p := e.get(e.owner); p.LockedByID != e.owner.ID || may(e.ed2) != "false false" {
		t.Errorf("the owner's lock on top of an editor's = %+v, editor %s", p, may(e.ed2))
	}
	e.want("an editor unlocks the owner's lock", e.svc.Unlock(e.ctx, e.ed2, id), ErrForbidden)
}

func TestAnOutsideGuestNeverLocks(t *testing.T) {
	e := newLockEnv(t)
	e.realClock()
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, e.page.ID, true))
	must(t, e.svc.InviteGuest(e.ctx, e.owner, e.page.ID, "khach@example.org", "edit", e.clock.now().Add(time.Hour)))
	g := e.env.guest(t, "khach@example.org")
	if p := e.get(g); p.MyRole != RoleEdit || p.CanLock {
		t.Errorf("guest sees %v, can lock %v", p.MyRole, p.CanLock)
	}
	e.want("a guest locks", e.svc.Lock(e.ctx, g, e.page.ID), ErrForbidden)
	_, err := e.svc.db.Exec(`UPDATE pages SET locked_at = 1, locked_by = ? WHERE id = ?`, g.ID, e.page.ID)
	must(t, err)
	if e.get(g).CanUnlock {
		t.Error("a guest is offered to undo a lock from when they were a member")
	}
	e.want("a guest unlocks", e.svc.Unlock(e.ctx, g, e.page.ID), ErrForbidden)
	must(t, e.svc.Lock(e.ctx, e.owner, e.page.ID))
	_, err = e.svc.db.Exec(`UPDATE users SET name = '' WHERE id = ?`, e.owner.ID)
	must(t, err)
	if p := e.get(g); p.LockedAt == nil || p.LockedBy != "" {
		t.Errorf("guest is told %q", p.LockedBy)
	}
}

func TestLockedPageRefusesContentAndAllowsTheRest(t *testing.T) {
	e := newLockEnv(t)
	id := e.page.ID
	_, err := e.svc.NewVersion(e.ctx, e.owner, id, 1, site("hai"), nil)
	must(t, err)
	a, err := e.svc.AddAttachment(e.ctx, e.ed, id, "ghi-chu.txt", strings.NewReader("xin chào"))
	must(t, err)
	must(t, e.svc.Lock(e.ctx, e.owner, id))
	before := e.get(e.owner)
	for _, u := range []auth.User{e.owner, e.ed} {
		_, err = e.svc.NewVersion(e.ctx, u, id, 2, site("ba"), nil)
		e.want("new version", err, ErrLocked)
		_, err = e.svc.RestoreVersion(e.ctx, u, id, 1)
		e.want("restore version", err, ErrLocked)
		e.want("rename", e.svc.Rename(e.ctx, u, id, "Tên khác"), ErrLocked)
		_, err = e.svc.AddAttachment(e.ctx, u, id, "moi.txt", strings.NewReader("mới"))
		e.want("add attachment", err, ErrLocked)
		e.want("delete attachment", e.svc.DeleteAttachment(e.ctx, u, id, a.ID), ErrLocked)
	}
	if p := e.get(e.owner); p.Title != before.Title || p.CurrentVersion != before.CurrentVersion || !p.UpdatedAt.Equal(before.UpdatedAt) || e.count(`attachments WHERE page_id = ?`, id) != 1 {
		t.Errorf("a refused write changed the page: %+v", p)
	}
	_, err = e.svc.NewVersion(e.ctx, e.reader, id, 2, site("ba"), nil)
	e.want("a reader's version", err, ErrForbidden)

	_, err = e.svc.AddComment(e.ctx, e.reader, id, "đọc rồi")
	must(t, err)
	must(t, e.svc.SetShare(e.ctx, e.owner, id, e.heir.Email, RoleView))
	must(t, e.svc.Pin(e.ctx, e.reader, id, true))
	_, err = e.svc.SetTags(e.ctx, e.ed, id, []string{"q4"})
	must(t, err)
	parent := e.create(t, e.owner, "Cha")
	must(t, e.svc.SetParent(e.ctx, e.owner, id, parent.ID, 0, ""))
	must(t, e.svc.SetFreshness(e.ctx, e.ed, id, FreshnessPlan{Person: e.ed.Email, Months: 1}))
	must(t, e.svc.ConfirmFreshness(e.ctx, e.ed, id))

	must(t, e.svc.Unlock(e.ctx, e.owner, id))
	must(t, e.svc.Rename(e.ctx, e.ed, id, "Tên khác"))
	must(t, e.svc.DeleteAttachment(e.ctx, e.ed, id, a.ID))
}

func TestCheckUnlockedReadsTheTransactionItIsGiven(t *testing.T) {
	e := newLockEnv(t)
	inTx(t, e.svc.db, func(tx *sql.Tx) {
		must(t, CheckUnlocked(e.ctx, tx, e.page.ID))
		_, err := tx.Exec(`UPDATE pages SET locked_at = 1 WHERE id = ?`, e.page.ID)
		must(t, err)
		e.want("locked in this transaction", CheckUnlocked(e.ctx, tx, e.page.ID), ErrLocked)
		e.want("no such page", CheckUnlocked(e.ctx, tx, "none"), ErrNotFound)
	})
}

func TestSwitchingTheLockHasALimit(t *testing.T) {
	e := newLockEnv(t)
	id := e.page.ID
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, true))
	turn := func(u auth.User, n int) error {
		if n%2 == 0 {
			return e.svc.Lock(e.ctx, u, id)
		}
		return e.svc.Unlock(e.ctx, u, id)
	}
	for n := range lockTurnsPerMinute {
		must(t, turn(e.ed, n))
		must(t, turn(e.ed, n))
	}
	told := len(e.touched)
	e.want("one turn too many", turn(e.ed, 0), ErrTooFast)
	if len(e.touched) != told || e.get(e.owner).LockedAt != nil {
		t.Error("a refused turn still did something")
	}
	must(t, turn(e.owner, 0))
	must(t, turn(e.owner, 1))
	e.clock.add(time.Minute)
	must(t, turn(e.ed, 0))
}

func inTx(t *testing.T, db *sql.DB, fn func(*sql.Tx)) {
	t.Helper()
	tx, err := db.Begin()
	must(t, err)
	defer tx.Rollback()
	fn(tx)
}

func TestTrashAndRestoreKeepTheLock(t *testing.T) {
	e := newLockEnv(t)
	id := e.page.ID
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, true))
	must(t, e.svc.Lock(e.ctx, e.ed, id))
	e.want("an editor trashes", e.svc.Delete(e.ctx, e.ed, id), ErrForbidden)
	must(t, e.svc.Delete(e.ctx, e.owner, id))
	e.want("unlock in the trash", e.svc.Unlock(e.ctx, e.owner, id), ErrNotFound)
	e.want("lock in the trash", e.svc.Lock(e.ctx, e.owner, id), ErrNotFound)
	must(t, e.svc.Restore(e.ctx, e.owner, id, ""))
	if p := e.get(e.owner); p.LockedAt == nil || p.LockedByID != e.ed.ID {
		t.Errorf("restored page = %+v", p)
	}
	e.want("rename after restore", e.svc.Rename(e.ctx, e.owner, id, "x"), ErrLocked)
}

func TestHandoverKeepsTheLockForTheNewOwner(t *testing.T) {
	e := newLockEnv(t)
	id := e.page.ID
	must(t, e.svc.SetEditorsLock(e.ctx, e.owner, id, true))
	must(t, e.svc.Lock(e.ctx, e.owner, id))
	e.hand(e.owner, e.ask(RoleEdit, id))
	p := e.get(e.heir)
	if p.LockedAt == nil || p.LockedByID != 0 || p.LockedBy != "" || !p.CanUnlock || p.EditorsLock {
		t.Fatalf("after the handover: %+v", p)
	}
	if e.get(e.owner).CanUnlock {
		t.Error("the former owner is offered to unlock")
	}
	e.want("the former owner unlocks", e.svc.Unlock(e.ctx, e.owner, id), ErrForbidden)
	e.want("the new owner writes", e.svc.Rename(e.ctx, e.heir, id, "x"), ErrLocked)
	must(t, e.svc.Unlock(e.ctx, e.heir, id))
	e.want("the former owner locks again", e.svc.Lock(e.ctx, e.owner, id), ErrForbidden)
}

func TestRetentionLeavesALockedPageAndSaysSo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, owner := e.user(t, "admin@example.com"), e.user(t, "owner@example.com")
	w, err := e.svc.CreateWorkspace(ctx, admin, "Dự án")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(ctx, admin, w.ID, owner.ID, 0))
	p := e.create(t, owner, "Quy định")
	must(t, e.svc.MoveToWorkspace(ctx, owner, p.ID, w.ID, ""))
	must(t, e.svc.SetRetention(ctx, admin, w.ID, 30, 7))
	var warned []time.Time
	e.svc.OnRetentionWarning(func(_ string, _ int64, at time.Time) { warned = append(warned, at) })
	sweep := func(days, wantWarned, wantTrashed int) {
		t.Helper()
		e.clock.add(time.Duration(days) * 24 * time.Hour)
		if n, trashed, err := e.svc.ApplyRetention(ctx); err != nil || n != wantWarned || trashed != wantTrashed {
			t.Errorf("sweep = %d warned, %d trashed, %v; want %d, %d", n, trashed, err, wantWarned, wantTrashed)
		}
	}
	sweep(31, 1, 0)
	if warned[0].IsZero() {
		t.Error("an open page is warned without a day")
	}
	must(t, e.svc.Lock(ctx, owner, p.ID))
	sweep(1, 1, 0)
	if !warned[1].IsZero() {
		t.Errorf("a locked page is told a day: %v", warned[1])
	}
	sweep(60, 0, 0)
	must(t, e.svc.Unlock(ctx, owner, p.ID))
	sweep(1, 1, 0)
	if warned[2].IsZero() {
		t.Error("after unlocking the warning has no day")
	}
	sweep(6, 0, 0)
	must(t, e.svc.Lock(ctx, owner, p.ID))
	if err := e.svc.trashUnlocked(ctx, p.ID, owner.ID); !errors.Is(err, ErrLocked) {
		t.Errorf("trash of a page locked meanwhile = %v", err)
	}
	must(t, e.svc.Unlock(ctx, owner, p.ID))
	sweep(1, 1, 0)
	sweep(8, 0, 1)
}

func TestListFindsLockedPages(t *testing.T) {
	e := newLockEnv(t)
	other := e.create(t, e.owner, "Khác")
	must(t, e.svc.Lock(e.ctx, e.owner, e.page.ID))
	f, err := ParseFilter(map[string][]string{"locked": {"1"}, "tab": {"all"}})
	must(t, err)
	if !f.Locked || !f.Narrowed() || f.Values().Get("locked") != "1" {
		t.Errorf("filter = %+v", f)
	}
	for _, u := range []auth.User{e.owner, e.reader} {
		l, err := e.svc.List(e.ctx, u, f)
		must(t, err)
		if len(l) != 1 || l[0].ID != e.page.ID || l[0].LockedAt == nil {
			t.Errorf("locked pages of %s = %v (other %s)", u.Email, l, other.ID)
		}
	}
	if _, err := ParseFilter(map[string][]string{"locked": {"yes"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("locked=yes: %v", err)
	}
}

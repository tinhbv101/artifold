package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
)

type accessEnv struct {
	*env
	t                 *testing.T
	ctx               context.Context
	admin, owner, bob auth.User
	page              Page
	told              []string
}

func newAccessEnv(t *testing.T) *accessEnv {
	t.Helper()
	e := &accessEnv{env: newEnv(t), t: t, ctx: context.Background()}
	e.admin, e.owner, e.bob = e.user(t, "admin@example.com"), e.user(t, "owner@example.com"), e.user(t, "bob@example.com")
	e.page = e.create(t, e.owner, "Mật")
	e.svc.OnAccessRequest(func(r AccessRequest, owner int64) error {
		e.told = append(e.told, fmt.Sprintf("%d:%d:%s", owner, r.UserID, r.PageID))
		return nil
	})
	return e
}

func (e *accessEnv) ask(u auth.User, id, note string) {
	e.t.Helper()
	must(e.t, e.svc.AskAccess(e.ctx, u, id, note))
}

func (e *accessEnv) open(u auth.User, id string) []AccessRequest {
	e.t.Helper()
	rs, err := e.svc.AccessRequests(e.ctx, u, id)
	must(e.t, err)
	return rs
}

func (e *accessEnv) count(where string) int {
	e.t.Helper()
	var n int
	must(e.t, e.svc.db.QueryRow(`SELECT count(*) FROM access_requests WHERE `+where).Scan(&n))
	return n
}

func (e *accessEnv) role(u auth.User) Role {
	e.t.Helper()
	p, err := e.svc.Get(e.ctx, u, e.page.ID)
	if errors.Is(err, ErrNotFound) {
		return RoleNone
	}
	must(e.t, err)
	return p.MyRole
}

const missingPage = "00000000-0000-4000-8000-000000000000"

func TestAskAccessKeepsOneOpenRequestForAnyPage(t *testing.T) {
	e := newAccessEnv(t)
	trashed, purged := e.create(t, e.owner, "a"), e.create(t, e.owner, "b")
	must(t, e.svc.Delete(e.ctx, e.owner, purged.ID))
	if _, err := e.svc.PurgeTrash(e.ctx, e.clock.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
	for _, id := range []string{e.page.ID, trashed.ID, purged.ID, missingPage} {
		e.ask(e.bob, id, "một")
		e.ask(e.bob, id, "hai")
		if n := e.count(`page_id = '` + id + `' AND state = 'open' AND note = 'hai'`); n != 1 {
			t.Errorf("%s: %d open requests", id, n)
		}
	}
	e.ask(e.bob, "không phải mã", "")
	if n := e.count(`1`); n != 4 {
		t.Errorf("%d rows, want 4: a malformed id stores nothing", n)
	}
	if rs := e.open(e.owner, ""); len(rs) != 1 || rs[0].PageID != e.page.ID || rs[0].Note != "hai" || rs[0].Email != e.bob.Email {
		t.Errorf("the owner sees %+v", rs)
	}
	if rs := e.open(e.bob, ""); len(rs) != 0 {
		t.Errorf("the asker sees %+v", rs)
	}
}

func TestAskAccessDailyLimitCountsMissingPages(t *testing.T) {
	e := newAccessEnv(t)
	for i := range maxAccessAsks {
		e.ask(e.bob, fmt.Sprintf("00000000-0000-4000-8000-%012d", i), "")
	}
	e.ask(e.bob, e.page.ID, "")
	if len(e.open(e.owner, "")) != 0 {
		t.Fatal("the request over the limit was stored")
	}
	e.clock.add(24*time.Hour + time.Second)
	e.ask(e.bob, e.page.ID, "")
	if len(e.open(e.owner, "")) != 1 {
		t.Fatal("the limit does not end")
	}
}

func TestDailyLimitNeverTellsARefusedPageFromAMissingOne(t *testing.T) {
	const day = 24 * time.Hour
	fill := func(e *accessEnv) {
		for i := range maxAccessAsks - 1 {
			e.ask(e.bob, fmt.Sprintf("00000000-0000-4000-9000-%012d", i), "")
		}
	}
	for name, probe := range map[string]func(e *accessEnv, id string, refuse func()){
		"asked again after the refusal ran out": func(e *accessEnv, id string, refuse func()) {
			refuse()
			e.clock.add(8 * day)
			fill(e)
			e.ask(e.bob, id, "")
		},
		"asked again after the missing one was purged": func(e *accessEnv, id string, refuse func()) {
			e.clock.add(25 * day)
			refuse()
			e.clock.add(6 * day)
			must(t, e.svc.PurgeAccessRequests(e.ctx))
			e.ask(e.bob, id, "")
			fill(e)
		},
		"purged right after asking again": func(e *accessEnv, id string, refuse func()) {
			e.clock.add(25 * day)
			refuse()
			e.clock.add(5*day - time.Hour)
			e.ask(e.bob, id, "")
			fill(e)
			e.clock.add(2 * time.Hour)
			must(t, e.svc.PurgeAccessRequests(e.ctx))
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, exists := range []bool{true, false} {
				e := newAccessEnv(t)
				id := missingPage
				if exists {
					id = e.page.ID
				}
				friend := e.user(t, "friend@example.com")
				open := e.create(t, friend, "Y")
				e.ask(e.bob, id, "")
				probe(e, id, func() {
					if exists {
						must(t, e.svc.DecideAccess(e.ctx, e.owner, e.open(e.owner, "")[0].ID, RoleNone))
					}
				})
				e.ask(e.bob, open.ID, "")
				if n := len(e.open(friend, "")); n != 0 {
					t.Errorf("exists %v: the 21st page of the day got through", exists)
				}
			}
		})
	}
}

func TestAskAccessNote(t *testing.T) {
	e := newAccessEnv(t)
	for _, id := range []string{e.page.ID, missingPage, "x"} {
		if err := e.svc.AskAccess(e.ctx, e.bob, id, strings.Repeat("ă", maxAccessNote+1)); !errors.Is(err, ErrInvalid) {
			t.Errorf("long note for %s: %v", id, err)
		}
	}
	e.ask(e.bob, e.page.ID, "  dòng 1\r\ndòng 2\x00\u202e\xff  ")
	if rs := e.open(e.owner, ""); rs[0].Note != "dòng 1\ndòng 2" {
		t.Errorf("note = %+q", rs[0].Note)
	}
}

func TestAskAccessIsForMembersWithoutAccess(t *testing.T) {
	e := newAccessEnv(t)
	guest := e.bob
	guest.External = true
	if err := e.svc.AskAccess(e.ctx, guest, e.page.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("guest: %v", err)
	}
	e.ask(e.owner, e.page.ID, "")
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	e.ask(e.owner, e.page.ID, "")
	if n := e.count(`1`); n != 0 {
		t.Errorf("%d rows for people with access", n)
	}
}

func TestDecideAccess(t *testing.T) {
	e := newAccessEnv(t)
	carol := e.user(t, "carol@example.com")
	var audits, shared []string
	e.svc.OnAudit(func(_ context.Context, actor int64, action, _ string, d map[string]any) {
		audits = append(audits, fmt.Sprint(actor == e.owner.ID, action, d["email"], d["role"]))
	})
	e.svc.OnShare(func(_ string, _ auth.User, email string) { shared = append(shared, email) })
	e.ask(e.bob, e.page.ID, "")
	id := e.open(e.owner, e.page.ID)[0].ID
	must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, carol.Email, RoleEdit))
	audits, shared = nil, nil
	for _, u := range []auth.User{e.bob, carol, e.admin} {
		if err := e.svc.DecideAccess(e.ctx, u, id, RoleView); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s decides: %v", u.Email, err)
		}
	}
	if err := e.svc.DecideAccess(e.ctx, e.owner, id+1, RoleView); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing request: %v", err)
	}
	if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleOwner); !errors.Is(err, ErrInvalid) {
		t.Errorf("grant owner: %v", err)
	}
	must(t, e.svc.DecideAccess(e.ctx, e.owner, id, RoleEdit))
	if e.role(e.bob) != RoleEdit || len(e.open(e.owner, "")) != 0 {
		t.Errorf("role %v, open %v", e.role(e.bob), e.open(e.owner, ""))
	}
	if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleNone); !errors.Is(err, ErrRequestClosed) {
		t.Errorf("second decision: %v", err)
	}
	if want := []string{"truesharebob@example.comedit"}; !slices.Equal(audits, want) || !slices.Equal(shared, []string{e.bob.Email}) {
		t.Errorf("audit %q, told %q", audits, shared)
	}
}

func TestRefusedAccessCanBeAskedAgainAfterAWeek(t *testing.T) {
	e := newAccessEnv(t)
	var audits []string
	e.svc.OnAudit(func(_ context.Context, _ int64, action, id string, d map[string]any) {
		audits = append(audits, fmt.Sprint(action, " ", id == e.page.ID, " ", d["email"]))
	})
	e.ask(e.bob, e.page.ID, "")
	must(t, e.svc.DecideAccess(e.ctx, e.owner, e.open(e.owner, "")[0].ID, RoleNone))
	if e.role(e.bob) != RoleNone || !slices.Equal(audits, []string{"access_refuse true bob@example.com"}) {
		t.Errorf("role %v, audit %q", e.role(e.bob), audits)
	}
	e.clock.add(7*24*time.Hour - time.Second)
	e.ask(e.bob, e.page.ID, "")
	if len(e.open(e.owner, "")) != 0 {
		t.Fatal("asked again within a week")
	}
	e.clock.add(2 * time.Second)
	e.ask(e.bob, e.page.ID, "")
	if len(e.open(e.owner, "")) != 1 {
		t.Fatal("cannot ask after a week")
	}
}

func TestAskAccessAlwaysWritesOneRow(t *testing.T) {
	e := newAccessEnv(t)
	e.ask(e.bob, e.page.ID, "")
	must(t, e.svc.DecideAccess(e.ctx, e.owner, e.open(e.owner, "")[0].ID, RoleNone))
	e.ask(e.bob, missingPage, "")
	e.clock.add(time.Hour)
	for _, id := range []string{e.page.ID, missingPage} {
		e.ask(e.bob, id, "")
		if n := e.count(fmt.Sprintf(`page_id = '%s' AND asked_at = %d`, id, e.clock.now().Unix())); n != 1 {
			t.Errorf("%s: a repeated request wrote %d rows", id, n)
		}
	}
}

func TestTwoDecisionsAtOnce(t *testing.T) {
	e := newAccessEnv(t)
	e.ask(e.bob, e.page.ID, "")
	id := e.open(e.owner, "")[0].ID
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = e.svc.DecideAccess(e.ctx, e.owner, id, []Role{RoleView, RoleNone}[i%2]) })
	}
	wg.Wait()
	won := -1
	for i, err := range errs {
		if err == nil && won < 0 {
			won = i
		} else if !errors.Is(err, ErrRequestClosed) {
			t.Errorf("decision %d: %v", i, err)
		}
	}
	if won < 0 || e.role(e.bob) != []Role{RoleView, RoleNone}[won%2] {
		t.Errorf("winner %d, role %v", won, e.role(e.bob))
	}
}

func TestDecideAccessLooksAtThingsAsTheyAreNow(t *testing.T) {
	setup := func(t *testing.T) (*accessEnv, int64) {
		e := newAccessEnv(t)
		e.ask(e.bob, e.page.ID, "")
		return e, e.open(e.owner, "")[0].ID
	}
	t.Run("new owner", func(t *testing.T) {
		e, id := setup(t)
		carol := e.user(t, "carol@example.com")
		_, err := e.svc.db.Exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, carol.ID, e.page.ID)
		must(t, err)
		if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleView); !errors.Is(err, ErrNotFound) {
			t.Errorf("old owner: %v", err)
		}
		if len(e.open(e.owner, "")) != 0 || len(e.open(carol, "")) != 1 {
			t.Error("the request did not follow the page")
		}
		must(t, e.svc.DecideAccess(e.ctx, carol, id, RoleView))
	})
	t.Run("page in the trash", func(t *testing.T) {
		e, id := setup(t)
		must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
		if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleView); !errors.Is(err, ErrNotFound) || len(e.open(e.owner, "")) != 0 {
			t.Errorf("trashed: %v", err)
		}
		must(t, e.svc.Restore(e.ctx, e.owner, e.page.ID, ""))
		if len(e.open(e.owner, "")) != 1 {
			t.Error("the request is gone after the restore")
		}
	})
	t.Run("already an editor", func(t *testing.T) {
		e, id := setup(t)
		must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.bob.Email, RoleEdit))
		if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleView); !errors.Is(err, ErrRequestClosed) || e.role(e.bob) != RoleEdit {
			t.Errorf("view over edit: %v, role %v", err, e.role(e.bob))
		}
	})
	t.Run("viewer raised to editor", func(t *testing.T) {
		e, id := setup(t)
		must(t, e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleView))
		must(t, e.svc.DecideAccess(e.ctx, e.owner, id, RoleEdit))
		if e.role(e.bob) != RoleEdit {
			t.Errorf("role %v", e.role(e.bob))
		}
	})
	t.Run("removed", func(t *testing.T) {
		e, id := setup(t)
		must(t, e.users.RemoveAllowed(e.ctx, e.bob.Email))
		if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleView); !errors.Is(err, ErrRequestClosed) {
			t.Errorf("removed: %v", err)
		}
		must(t, e.svc.InviteGuest(e.ctx, e.owner, e.create(t, e.owner, "khác").ID, e.bob.Email, "view", e.clock.now().Add(time.Hour)))
		if err := e.svc.DecideAccess(e.ctx, e.owner, id, RoleView); !errors.Is(err, ErrRequestClosed) || len(e.open(e.owner, "")) != 0 {
			t.Errorf("guest: %v", err)
		}
		if shares, err := e.svc.ListShares(e.ctx, e.owner, e.page.ID); err != nil || len(shares) != 0 {
			t.Errorf("shares = %v %v", shares, err)
		}
	})
}

func TestAccessRequestClosesWhenAccessCameAnotherWay(t *testing.T) {
	ways := map[string]func(e *accessEnv){
		"share": func(e *accessEnv) { must(e.t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.bob.Email, RoleView)) },
		"team":  func(e *accessEnv) { must(e.t, e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleView)) },
		"group": func(e *accessEnv) {
			g, err := e.svc.CreateGroup(e.ctx, e.admin, "G")
			must(e.t, err)
			must(e.t, e.svc.SetGroupShare(e.ctx, e.owner, e.page.ID, g.ID, RoleView))
			must(e.t, e.svc.AddGroupMember(e.ctx, e.admin, g.ID, e.bob.ID))
		},
		"workspace": func(e *accessEnv) {
			ws, err := e.svc.CreateWorkspace(e.ctx, e.admin, "W")
			must(e.t, err)
			must(e.t, e.svc.AddWorkspaceMember(e.ctx, e.admin, ws.ID, e.owner.ID, 0))
			must(e.t, e.svc.MoveToWorkspace(e.ctx, e.owner, e.page.ID, ws.ID, ""))
			must(e.t, e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleView))
			must(e.t, e.svc.AddWorkspaceMember(e.ctx, e.admin, ws.ID, e.bob.ID, 0))
		},
		"parent": func(e *accessEnv) {
			top := e.create(e.t, e.owner, "cha")
			must(e.t, e.svc.SetParent(e.ctx, e.owner, e.page.ID, top.ID, -1, ""))
			must(e.t, e.svc.SetInherit(e.ctx, e.owner, e.page.ID, true, ""))
			must(e.t, e.svc.SetShare(e.ctx, e.owner, top.ID, e.bob.Email, RoleView))
		},
	}
	for name, give := range ways {
		t.Run(name, func(t *testing.T) {
			e := newAccessEnv(t)
			e.ask(e.bob, e.page.ID, "")
			give(e)
			if e.role(e.bob) != RoleView || len(e.open(e.owner, "")) != 0 {
				t.Fatalf("role %v, open %v", e.role(e.bob), e.open(e.owner, ""))
			}
			must(t, e.svc.SweepAccessRequests(e.ctx))
			if e.count(`state = 'closed' AND closed_at IS NOT NULL`) != 1 || len(e.told) != 0 {
				t.Errorf("not closed, told %v", e.told)
			}
		})
	}
}

func TestSweepTellsTheOwnerOnceAndANewOwnerToo(t *testing.T) {
	e := newAccessEnv(t)
	carol := e.user(t, "carol@example.com")
	sweep := func() string {
		t.Helper()
		e.told = nil
		must(t, e.svc.SweepAccessRequests(e.ctx))
		return strings.Join(e.told, " ")
	}
	to := func(u auth.User) string { return fmt.Sprintf("%d:%d:%s", u.ID, e.bob.ID, e.page.ID) }
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	e.ask(e.bob, e.page.ID, "")
	e.ask(e.bob, missingPage, "")
	if got := sweep(); got != "" {
		t.Errorf("told %q about a trashed or missing page", got)
	}
	must(t, e.svc.Restore(e.ctx, e.owner, e.page.ID, ""))
	if got := sweep(); got != to(e.owner) {
		t.Errorf("after the restore told %q", got)
	}
	if got := sweep(); got != "" {
		t.Errorf("told twice: %q", got)
	}
	_, err := e.svc.db.Exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, carol.ID, e.page.ID)
	must(t, err)
	if got := sweep(); got != to(carol) {
		t.Errorf("new owner told %q", got)
	}
}

func TestSweepTriesAgainWhenTheNoticeWasNotStored(t *testing.T) {
	e := newAccessEnv(t)
	other := e.create(t, e.owner, "Khác")
	e.ask(e.bob, e.page.ID, "")
	e.ask(e.bob, other.ID, "")
	broken, tried := errors.New("disk"), 0
	e.svc.OnAccessRequest(func(r AccessRequest, _ int64) error {
		tried++
		if r.PageID == e.page.ID {
			return broken
		}
		return nil
	})
	if err := e.svc.SweepAccessRequests(e.ctx); !errors.Is(err, broken) || tried != 2 {
		t.Errorf("sweep = %v after %d notices", err, tried)
	}
	if err := e.svc.SweepAccessRequests(e.ctx); !errors.Is(err, broken) || tried != 3 {
		t.Errorf("next sweep = %v after %d notices, want only the failed one again", err, tried)
	}
}

func TestPurgeAccessRequests(t *testing.T) {
	e := newAccessEnv(t)
	e.ask(e.bob, e.page.ID, "")
	e.ask(e.bob, missingPage, "")
	must(t, e.svc.DecideAccess(e.ctx, e.owner, e.open(e.owner, "")[0].ID, RoleNone))
	e.clock.add(accessRequestTTL - time.Second)
	must(t, e.svc.PurgeAccessRequests(e.ctx))
	if n := e.count(`1`); n != 2 {
		t.Fatalf("%d rows left early", n)
	}
	e.clock.add(2 * time.Second)
	must(t, e.svc.PurgeAccessRequests(e.ctx))
	if n := e.count(`1`); n != 0 {
		t.Errorf("%d rows left", n)
	}
}

func TestAskingAgainNeitherKeepsARequestForeverNorLosesTheNewNote(t *testing.T) {
	e := newAccessEnv(t)
	e.ask(e.bob, e.page.ID, "lần đầu")
	e.ask(e.bob, missingPage, "")
	e.clock.add(accessRequestTTL - time.Hour)
	e.ask(e.bob, e.page.ID, "lần hai")
	e.ask(e.bob, e.page.ID, "")
	e.ask(e.bob, missingPage, "")
	if got := e.open(e.owner, "")[0].Note; got != "lần hai" {
		t.Errorf("note = %q", got)
	}
	e.clock.add(25 * time.Hour)
	must(t, e.svc.PurgeAccessRequests(e.ctx))
	if n := e.count(`1`); n != 0 {
		t.Errorf("asking again kept %d old rows", n)
	}
}

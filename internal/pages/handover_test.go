package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
)

type handEnv struct {
	*env
	t                          *testing.T
	ctx                        context.Context
	admin, owner, heir, reader auth.User
	page                       Page
	events                     []HandoverEvent
	touched                    []string
	opened                     []string
}

func newHandEnv(t *testing.T) *handEnv {
	t.Helper()
	e := &handEnv{env: newEnv(t), t: t, ctx: context.Background()}
	e.admin, e.owner, e.heir, e.reader = e.user(t, "admin@example.com"), e.user(t, "owner@example.com"), e.user(t, "heir@example.com"), e.user(t, "reader@example.com")
	e.page = e.create(t, e.owner, "Kế hoạch")
	e.svc.OnHandover(func(ev HandoverEvent) { e.events = append(e.events, ev) })
	e.svc.OnAccessChange(func(id string) { e.touched = append(e.touched, id) })
	e.svc.OnSubpageOpened(func(page, _ string, owner int64, _ auth.User) {
		e.opened = append(e.opened, fmt.Sprint(page, owner))
	})
	return e
}

func (e *handEnv) ask(keep Role, ids ...string) HandoverRequest {
	return HandoverRequest{IDs: ids, To: e.heir.Email, Keep: keep}
}

func (e *handEnv) plan(u auth.User, req HandoverRequest) Handover {
	e.t.Helper()
	p, err := e.svc.PlanHandover(e.ctx, u, req)
	must(e.t, err)
	return p
}

func (e *handEnv) hand(u auth.User, req HandoverRequest) Handover {
	e.t.Helper()
	req.Confirm = e.plan(u, req).Hash
	h, err := e.svc.HandOver(e.ctx, u, req)
	must(e.t, err)
	return h
}

func (e *handEnv) ownerOf(id string) int64 {
	e.t.Helper()
	owner, _, err := e.svc.OwnerVersion(e.ctx, id)
	must(e.t, err)
	return owner
}

func (e *handEnv) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	must(e.t, e.svc.db.QueryRow(`SELECT count(*) FROM `+q, args...).Scan(&n))
	return n
}

func (e *handEnv) audits() []string {
	e.t.Helper()
	out, err := scanStrings(e.svc.db.Query(`SELECT actor_id || page_id || json_extract(details, '$.from') || json_extract(details, '$.to')
		FROM audit_log WHERE action = 'owner_change' AND at = ? ORDER BY id`, e.clock.now().Unix()))
	must(e.t, err)
	return out
}

func (e *handEnv) roleOf(u auth.User, id string) Role {
	e.t.Helper()
	p, err := e.svc.Access(e.ctx, u.ID, id)
	if errors.Is(err, ErrNotFound) {
		return RoleNone
	}
	must(e.t, err)
	return p.MyRole
}

func TestHandoverGivesThePageAndTheChosenRole(t *testing.T) {
	for _, keep := range []Role{RoleEdit, RoleView, RoleNone} {
		t.Run(keep.String(), func(t *testing.T) {
			e := newHandEnv(t)
			must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.heir.Email, RoleView))
			must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.reader.Email, RoleView))
			e.touched = nil
			h := e.hand(e.owner, e.ask(keep, e.page.ID))
			if e.roleOf(e.heir, e.page.ID) != RoleOwner || e.roleOf(e.owner, e.page.ID) != keep || e.roleOf(e.reader, e.page.ID) != RoleView {
				t.Errorf("roles: heir %v, old owner %v, reader %v", e.roleOf(e.heir, e.page.ID), e.roleOf(e.owner, e.page.ID), e.roleOf(e.reader, e.page.ID))
			}
			if e.count(`page_shares WHERE email = ?`, e.heir.Email) != 0 {
				t.Error("the new owner is still listed as someone the page is shared with")
			}
			if h.Count != 1 || h.To.ID != e.heir.ID {
				t.Errorf("handover = %+v", h)
			}
			if want := []string{fmt.Sprint(e.owner.ID, e.page.ID, e.owner.Email, e.heir.Email)}; !slices.Equal(e.audits(), want) {
				t.Errorf("audit = %v, want %v", e.audits(), want)
			}
			if !slices.Equal(e.touched, []string{e.page.ID}) {
				t.Errorf("open pages told: %v", e.touched)
			}
			if len(e.events) != 1 || e.events[0].Actor.ID != e.owner.ID || e.events[0].Pages[0].Title != "Kế hoạch" {
				t.Errorf("events = %+v", e.events)
			}
		})
	}
}

func TestHandoverTurnsOffWhatTheOldOwnerOpened(t *testing.T) {
	e := newHandEnv(t)
	other := e.create(t, e.owner, "Khác")
	_, err := e.svc.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	must(t, err)
	must(t, e.svc.SetPublicLinkOptions(e.ctx, e.owner, e.page.ID, LinkUpdate{Password: "mật khẩu cũ", GuestComments: true, OpensAt: e.clock.now().Add(time.Hour)}))
	must(t, e.svc.SetAttachmentsPublic(e.ctx, e.owner, e.page.ID, true))
	st, err := e.svc.WriteSite(e.ctx, e.owner, 0, SitePatch{Slug: ptr("so-tay"), Title: ptr("Sổ tay"), Home: ptr(e.page.ID), Nav: navOf(e.page.ID, other.ID), Published: ptr(true)})
	must(t, err)
	e.exec(t, `INSERT INTO page_data_sources(page_id, name, data_source_id, title, created_at) VALUES (?, 'viec', 'ds', 'Việc', 1)`, e.page.ID)
	e.live(t, e.page.ID, "form")
	e.record(t, e.page.ID, "settings", "form", `{"public":1}`)

	if got, want := e.plan(e.owner, e.ask(RoleEdit, e.page.ID)).Stops, (HandoverStops{Links: 1, Files: 1, Sites: 1, Public: 1, Sources: 1}); got != want {
		t.Fatalf("stops = %+v, want %+v", got, want)
	}
	h := e.hand(e.owner, e.ask(RoleEdit, e.page.ID))
	if h.Stops.Links != 1 || e.events[0].Stops != h.Stops {
		t.Errorf("told stops = %+v", e.events[0].Stops)
	}
	left := func(when string) {
		t.Helper()
		for _, q := range []string{`page_links`, `page_link_saved`, `page_data_sources`, `pages WHERE attachments_public = 1`, `site_pages WHERE page_id = '` + e.page.ID + `'`} {
			if n := e.count(q); n != 0 {
				t.Errorf("%s: %d rows in %s", when, n, q)
			}
		}
		pub, err := e.svc.PublishedSite(e.ctx, "so-tay")
		must(t, err)
		if len(pub.Nav) != 1 || pub.Nav[0].PageID != other.ID || pub.Home != "" {
			t.Errorf("%s: site = %+v", when, pub)
		}
	}
	if err := e.svc.PublicGenValid(e.ctx, e.page.ID, st.Gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("a token issued through the old site = %v", err)
	}
	left("after")
	back := HandoverRequest{IDs: []string{e.page.ID}, To: e.owner.Email, Keep: RoleNone}
	e.hand(e.heir, back)
	left("handed back")
	if got, err := e.svc.GetSite(e.ctx, e.owner, st.ID); err != nil || got.Slug != "so-tay" {
		t.Errorf("the site itself = %+v %v", got, err)
	}
	_, err = e.svc.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	must(t, err)
	if o, _ := e.svc.PublicLinkOptions(e.ctx, e.owner, e.page.ID); o.HasPassword || o.GuestComments || !o.OpensAt.IsZero() {
		t.Errorf("the old link options came back: %+v", o)
	}
}

func TestHandoverCountsEveryPublicSwitchLeftOn(t *testing.T) {
	for name, c := range map[string]struct {
		now, settings string
		want          int
	}{
		"public answers":                   {"form", `{"public":1}`, 1},
		"only files from visitors":         {"form", `{"public":0,"files":1}`, 1},
		"on, but the page is plain now":    {"", `{"public":1}`, 1},
		"on, but the page is another kind": {"board", `{"public":1}`, 0},
		"off":                              {"form", `{"public":0}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHandEnv(t)
			e.live(t, e.page.ID, "form")
			e.exec(t, `UPDATE pages SET live_kind = ? WHERE id = ?`, c.now, e.page.ID)
			e.record(t, e.page.ID, "settings", "form", c.settings)
			if got := e.plan(e.owner, e.ask(RoleEdit, e.page.ID)).Stops.Public; got != c.want {
				t.Errorf("public = %d, want %d", got, c.want)
			}
		})
	}
}

func TestHandoverCountsTheOldOwnersAutomationsAndHooks(t *testing.T) {
	for keep, want := range map[Role]HandoverHooks{RoleEdit: {Run: 7}, RoleView: {Run: 3, End: 4}, RoleNone: {End: 7}} {
		t.Run(keep.String(), func(t *testing.T) {
			e := newHandEnv(t)
			other := e.create(t, e.owner, "Khác")
			rule := func(owner auth.User, page, actions string, enabled int, paused string) {
				e.exec(t, `INSERT INTO automations(owner_id, page_id, name, rule, trigger_type, enabled, paused, last_tick, created_at) VALUES (?, ?, 'a', ?, 'comment', ?, ?, 1, 1)`,
					owner.ID, page, `{"actions":[`+actions+`]}`, enabled, paused)
			}
			const card, call = `{"type":"create_card"}`, `{"type":"webhook","webhook_id":1}`
			rule(e.owner, e.page.ID, card+","+call, 1, "")
			rule(e.owner, e.page.ID, `{"type":"notify","page_id":"`+other.ID+`"}`, 1, "")
			rule(e.owner, e.page.ID, call, 1, "")
			rule(e.owner, e.page.ID, `{"type":"create_card","page_id":"`+other.ID+`"}`, 1, "")
			rule(e.owner, e.page.ID, card, 0, "")
			rule(e.owner, e.page.ID, card, 1, "đã dừng")
			rule(e.owner, other.ID, card, 1, "")
			rule(e.reader, e.page.ID, card, 1, "")
			e.exec(t, `INSERT INTO webhooks_out(owner_id, page_id, url, events, secret, created_at) VALUES (?, ?, 'https://x.example.com', '', x'00', 1)`, e.owner.ID, e.page.ID)
			e.exec(t, `INSERT INTO webhooks_in(owner_id, page_id, name, token_hash, target, mapping, created_at) VALUES (?, ?, 'h', 'x', 'sheet', '{}', 1)`, e.owner.ID, e.page.ID)
			e.exec(t, `INSERT INTO forge_hooks(page_id, creator_id, token_hash, secret, column_id, created_at) VALUES (?, ?, 'y', x'00', 'c', 1)`, e.page.ID, e.owner.ID)
			if h := e.hand(e.owner, e.ask(keep, e.page.ID)); h.Hooks != want || e.events[0].Hooks != want {
				t.Errorf("hooks = %+v, told %+v, want %+v", h.Hooks, e.events[0].Hooks, want)
			}
		})
	}
}

func TestHandoverMovesTheOwnersDuties(t *testing.T) {
	e := newHandEnv(t)
	other := e.create(t, e.owner, "Người khác phụ trách")
	must(t, e.svc.SetShare(e.ctx, e.owner, other.ID, e.reader.Email, RoleView))
	must(t, e.svc.SetFreshness(e.ctx, e.owner, e.page.ID, FreshnessPlan{Person: e.owner.Email, Months: 3}))
	must(t, e.svc.SetFreshness(e.ctx, e.owner, other.ID, FreshnessPlan{Person: e.reader.Email, Months: 3}))
	e.exec(t, `UPDATE page_freshness SET told_day = due_day, told_id = person_id`)
	e.exec(t, `INSERT INTO retention_warnings(page_id, warned_at) VALUES (?, 1)`, e.page.ID)
	note := func(u auth.User, kind string) {
		e.exec(t, `INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (?, ?, ?, 1, 'q7', 1)`, u.ID, kind, e.page.ID)
	}
	for _, k := range []string{"access_request", "approval_stuck", "retention", "audience", "review_day", "comment"} {
		note(e.owner, k)
	}
	note(e.reader, "review_day")
	e.exec(t, `INSERT INTO form_requests(id, form_id, title, submitter_id, answers, status, step, created_at, told_step) VALUES
		(7, ?1, '', 1, '[]', 'running', 1, 1, 1), (8, ?1, '', 1, '[]', 'running', 1, 1, 1)`, e.page.ID)

	h := e.plan(e.owner, e.ask(RoleEdit, e.page.ID, other.ID))
	if h.ReviewDays != 1 {
		t.Errorf("review days = %d", h.ReviewDays)
	}
	e.hand(e.owner, e.ask(RoleEdit, e.page.ID, other.ID))
	for id, want := range map[string]int64{e.page.ID: e.heir.ID, other.ID: e.reader.ID} {
		if f, err := e.svc.FreshnessOf(e.ctx, e.heir, id); err != nil || f.PersonID != want {
			t.Errorf("%s: in charge %d %v, want %d", id, f.PersonID, err, want)
		}
	}
	if e.count(`page_freshness WHERE told_day = ''`) != 1 || e.count(`retention_warnings`) != 0 {
		t.Error("the new owner would not be told about the review day or the clean-up")
	}
	if n := e.count(`notifications`); n != 2 {
		t.Errorf("%d notes left, want the comment and the reader's", n)
	}
	if e.count(`form_requests WHERE told_step = 0`) != 2 {
		t.Error("a stuck request whose old note is gone is not told to the new owner")
	}
}

func TestHandoverTellsTheNewOwnerOnceAboutADueReviewDay(t *testing.T) {
	for _, stoodIn := range []bool{false, true} {
		t.Run(fmt.Sprint("already told=", stoodIn), func(t *testing.T) {
			e := newHandEnv(t)
			e.clock.t = time.Date(2026, 1, 31, 10, 0, 0, 0, time.Local)
			var told []int64
			e.svc.OnReviewDay(func(_ string, person int64) error { told = append(told, person); return nil })
			must(t, e.svc.SetFreshness(e.ctx, e.owner, e.page.ID, FreshnessPlan{Person: e.owner.Email, Months: 1}))
			e.clock.add(40 * 24 * time.Hour)
			must(t, e.svc.SweepFreshness(e.ctx))
			if stoodIn {
				e.exec(t, `UPDATE page_freshness SET told_id = ?`, e.heir.ID)
			}
			e.hand(e.owner, e.ask(RoleEdit, e.page.ID))
			must(t, e.svc.SweepFreshness(e.ctx))
			must(t, e.svc.SweepFreshness(e.ctx))
			want := []int64{e.owner.ID, e.heir.ID}
			if stoodIn {
				want = want[:1]
			}
			if !slices.Equal(told, want) {
				t.Errorf("told %v, want %v", told, want)
			}
			f, err := e.svc.FreshnessOf(e.ctx, e.heir, e.page.ID)
			must(t, err)
			if !f.Planned || f.PersonID != e.heir.ID {
				t.Errorf("review day = %+v", f)
			}
		})
	}
}

func TestHandoverPassesAccessRequestsToTheNewOwner(t *testing.T) {
	e := newAccessEnv(t)
	heir := e.user(t, "heir@example.com")
	e.ask(e.bob, e.page.ID, "")
	e.ask(heir, e.page.ID, "")
	must(t, e.svc.SweepAccessRequests(e.ctx))
	req := HandoverRequest{IDs: []string{e.page.ID}, To: heir.Email, Keep: RoleEdit}
	h, err := e.svc.PlanHandover(e.ctx, e.owner, req)
	must(t, err)
	req.Confirm = h.Hash
	_, err = e.svc.HandOver(e.ctx, e.owner, req)
	must(t, err)
	e.told = nil
	must(t, e.svc.SweepAccessRequests(e.ctx))
	if want := []string{fmt.Sprintf("%d:%d:%s", heir.ID, e.bob.ID, e.page.ID)}; !slices.Equal(e.told, want) {
		t.Errorf("told %v, want %v", e.told, want)
	}
	if len(e.open(e.owner, "")) != 0 || len(e.open(heir, "")) != 1 {
		t.Error("the requests are not with the new owner alone")
	}
}

func TestHandoverWithSubpagesTakesOnlyTheOwnersPages(t *testing.T) {
	e := newHandEnv(t)
	child, foreign, hidden, below, trashed := e.create(t, e.owner, "Con"), e.create(t, e.reader, "Của người khác"), e.create(t, e.reader, "Kín"), e.create(t, e.owner, "Cháu"), e.create(t, e.owner, "Trong thùng rác")
	for id, parent := range map[string]string{child.ID: e.page.ID, foreign.ID: e.page.ID, hidden.ID: e.page.ID, below.ID: foreign.ID, trashed.ID: e.page.ID} {
		e.exec(t, `UPDATE pages SET parent_id = ? WHERE id = ?`, parent, id)
	}
	e.exec(t, `UPDATE pages SET inherit_access = 1 WHERE id = ?`, foreign.ID)
	must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
	e.exec(t, `UPDATE pages SET inherit_access = 1 WHERE id = ?`, child.ID)
	if h := e.plan(e.owner, e.ask(RoleEdit, e.page.ID)); h.Count != 1 || h.Opens != 2 {
		t.Errorf("without subpages: %d pages, %d opened, want the owner's own subpage counted too", h.Count, h.Opens)
	}
	e.touched = nil
	req := e.ask(RoleEdit, e.page.ID)
	req.Below = true
	h := e.plan(e.owner, req)
	if h.Count != 3 || !slices.Equal(h.Stay, []string{"Của người khác"}) || h.Opens != 1 {
		t.Fatalf("plan = %+v", h)
	}
	e.hand(e.owner, req)
	for id, want := range map[string]int64{e.page.ID: e.heir.ID, child.ID: e.heir.ID, below.ID: e.heir.ID, foreign.ID: e.reader.ID, hidden.ID: e.reader.ID, trashed.ID: e.owner.ID} {
		if got := e.ownerOf(id); got != want {
			t.Errorf("%s belongs to %d, want %d", id, got, want)
		}
	}
	if want := []string{fmt.Sprint(foreign.ID, e.reader.ID)}; !slices.Equal(e.opened, want) {
		t.Errorf("owners told of opened subpages: %v, want %v", e.opened, want)
	}
	if !slices.Contains(e.touched, foreign.ID) || slices.Contains(e.touched, hidden.ID) {
		t.Errorf("streams closed on %v", e.touched)
	}
	var parent string
	must(t, e.svc.db.QueryRow(`SELECT parent_id FROM pages WHERE id = ?`, child.ID).Scan(&parent))
	if parent != e.page.ID {
		t.Error("the tree changed")
	}
}

func TestHandoverKeepsWhatIsNotTheOwners(t *testing.T) {
	e := newHandEnv(t)
	_, err := e.svc.SetTags(e.ctx, e.owner, e.page.ID, []string{"x"})
	must(t, err)
	f, err := e.svc.CreateFolder(e.ctx, e.owner, "Hồ sơ", 0)
	must(t, err)
	must(t, e.svc.MoveToFolder(e.ctx, e.owner, e.page.ID, f.ID))
	must(t, e.svc.Pin(e.ctx, e.owner, e.page.ID, true))
	must(t, e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleView))
	must(t, e.svc.InviteGuest(e.ctx, e.owner, e.page.ID, "guest@out.example.com", "view", e.clock.now().Add(time.Hour)))
	e.exec(t, `INSERT INTO read_rounds(page_id, round, asker_id, version, seq, created_at) VALUES (?, 1, ?, 1, 0, 1)`, e.page.ID, e.owner.ID)
	e.exec(t, `INSERT INTO automations(owner_id, page_id, name, rule, trigger_type, last_tick, created_at) VALUES (?, ?, 'a', '{}', 'comment', 1, 1)`, e.owner.ID, e.page.ID)
	e.exec(t, `INSERT INTO webhooks_out(owner_id, page_id, url, events, secret, created_at) VALUES (?, ?, 'https://x.example.com', '', x'00', 1)`, e.owner.ID, e.page.ID)
	e.exec(t, `INSERT INTO webhooks_in(owner_id, page_id, name, token_hash, target, mapping, created_at) VALUES (?, ?, 'h', 'x', 'sheet', '{}', 1)`, e.owner.ID, e.page.ID)
	e.exec(t, `INSERT INTO live_drafts(page_id, user_id, base_seq, base, records, created_at, used_at) VALUES (?, ?, 0, '[]', '[]', 1, 1)`, e.page.ID, e.owner.ID)
	e.hand(e.owner, e.ask(RoleNone, e.page.ID))
	p, err := e.svc.Get(e.ctx, e.heir, e.page.ID)
	must(t, err)
	if !slices.Equal(p.Tags, []string{"x"}) || p.FolderID != f.ID || p.TeamAccess != RoleView {
		t.Errorf("page = %+v", p)
	}
	for _, q := range []string{`page_pins`, `page_guests`, `read_rounds WHERE asker_id = %d`, `automations WHERE owner_id = %d`, `webhooks_out WHERE owner_id = %d`, `webhooks_in WHERE owner_id = %d`, `live_drafts WHERE user_id = %d`} {
		if strings.Contains(q, "%d") {
			q = fmt.Sprintf(q, e.owner.ID)
		}
		if e.count(q) != 1 {
			t.Errorf("%s changed", q)
		}
	}
	if e.roleOf(e.owner, e.page.ID) != RoleView {
		t.Error("whole-team access no longer covers the old owner")
	}
}

func TestHandoverMovesAFormAndItsAnswersTogether(t *testing.T) {
	for _, trashed := range []string{"", "form", "sheet"} {
		for _, given := range []string{"form", "sheet"} {
			if given == trashed {
				continue
			}
			t.Run(fmt.Sprintf("%s given, %q in the trash", given, trashed), func(t *testing.T) {
				e := newHandEnv(t)
				ids := map[string]string{"form": e.create(t, e.owner, "Khảo sát").ID, "sheet": e.create(t, e.owner, "Câu trả lời").ID}
				e.exec(t, `INSERT INTO form_sheets(form_id, sheet_id) VALUES (?, ?)`, ids["form"], ids["sheet"])
				inTrash := 0
				if trashed != "" {
					must(t, e.svc.Delete(e.ctx, e.owner, ids[trashed]))
					inTrash = 1
				}
				h := e.hand(e.owner, e.ask(RoleEdit, ids[given]))
				if h.Count != 2-inTrash || h.Trashed != inTrash || h.Paired != 1 {
					t.Errorf("handover = %+v", h)
				}
				if e.count(`pages WHERE owner_id = ?`, e.heir.ID) != 2 || e.count(`form_sheets`) != 1 {
					t.Error("the form and its sheet were parted")
				}
			})
		}
	}
}

func TestHandoverPartsAFormFromSomeoneElsesSheet(t *testing.T) {
	e := newHandEnv(t)
	sheet := e.create(t, e.reader, "Câu trả lời")
	e.exec(t, `INSERT INTO form_sheets(form_id, sheet_id) VALUES (?, ?)`, e.page.ID, sheet.ID)
	e.hand(e.owner, e.ask(RoleEdit, e.page.ID))
	if e.ownerOf(sheet.ID) != e.reader.ID || e.count(`form_sheets`) != 0 {
		t.Error("the new owner's form still writes to someone else's sheet")
	}
}

func TestHandoverRefusals(t *testing.T) {
	e := newHandEnv(t)
	must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.reader.Email, RoleEdit))
	must(t, e.users.AddAllowed(e.ctx, "never@example.com"))
	must(t, e.svc.InviteGuest(e.ctx, e.owner, e.page.ID, "guest@out.example.com", "edit", e.clock.now().Add(time.Hour)))
	guest, err := e.users.UpsertUser(e.ctx, "guest@out.example.com", "Khách", "")
	must(t, err)
	left := e.user(t, "left@example.com")
	must(t, e.users.RemoveAllowed(e.ctx, left.Email))
	trashed := e.create(t, e.owner, "Rác")
	must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
	scripted := e.owner
	scripted.External = true
	to := func(email string, ids ...string) HandoverRequest {
		return HandoverRequest{IDs: ids, To: email, Keep: RoleEdit}
	}
	for name, c := range map[string]struct {
		u    auth.User
		req  HandoverRequest
		want error
	}{
		"an editor":               {e.reader, to(e.heir.Email, e.page.ID), ErrInvalid},
		"an administrator's page": {e.admin, to(e.heir.Email, e.page.ID), ErrInvalid},
		"a guest acting":          {scripted, to(e.heir.Email, e.page.ID), ErrForbidden},
		"to a guest":              {e.owner, to(guest.Email, e.page.ID), ErrInvalid},
		"to a removed member":     {e.owner, to(left.Email, e.page.ID), ErrInvalid},
		"to nobody":               {e.owner, to("ghost@example.com", e.page.ID), ErrInvalid},
		"never signed in":         {e.owner, to("never@example.com", e.page.ID), ErrInvalid},
		"to themselves":           {e.owner, to(e.owner.Email, e.page.ID), ErrInvalid},
		"a page in the trash":     {e.owner, to(e.heir.Email, trashed.ID), ErrInvalid},
		"a missing page":          {e.owner, to(e.heir.Email, missingPage), ErrInvalid},
		"one missing page of two": {e.owner, to(e.heir.Email, e.page.ID, missingPage), ErrInvalid},
		"no page":                 {e.owner, to(e.heir.Email), ErrInvalid},
		"owner right kept":        {e.owner, HandoverRequest{IDs: []string{e.page.ID}, To: e.heir.Email, Keep: RoleOwner}, ErrInvalid},
		"a member's pages":        {e.owner, HandoverRequest{From: e.reader.ID, To: e.heir.Email}, ErrNotFound},
	} {
		if _, err := e.svc.PlanHandover(e.ctx, c.u, c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: plan %v, want %v", name, err, c.want)
		}
		if _, err := e.svc.HandOver(e.ctx, c.u, c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: handover %v, want %v", name, err, c.want)
		}
	}
	var changed *HandoverChanged
	if _, err := e.svc.HandOver(e.ctx, e.owner, to(e.heir.Email, e.page.ID)); !errors.As(err, &changed) {
		t.Errorf("without a confirmation: %v", err)
	}
	if e.ownerOf(e.page.ID) != e.owner.ID || len(e.events)+len(e.audits()) != 0 {
		t.Error("a refused handover left a trace")
	}
}

func TestHandoverAsksAgainWhenThingsChangedMeanwhile(t *testing.T) {
	member := func(e *handEnv) { must(e.t, e.users.RemoveAllowed(e.ctx, e.heir.Email)) }
	for name, c := range map[string]struct {
		change func(e *handEnv)
		again  bool
	}{
		"public link on": {func(e *handEnv) { _, err := e.svc.EnablePublicLink(e.ctx, e.owner, e.page.ID); must(e.t, err) }, true},
		"a subpage inherits": {func(e *handEnv) {
			sub := e.create(e.t, e.reader, "Của người khác")
			e.exec(e.t, `UPDATE pages SET parent_id = ?, inherit_access = 1 WHERE id = ?`, e.page.ID, sub.ID)
		}, true},
		"automation added": {func(e *handEnv) {
			e.exec(e.t, `INSERT INTO automations(owner_id, page_id, name, rule, trigger_type, last_tick, created_at) VALUES (?, ?, 'a', '{"actions":[]}', 'comment', 1, 1)`, e.owner.ID, e.page.ID)
		}, true},
		"trashed":           {func(e *handEnv) { must(e.t, e.svc.Delete(e.ctx, e.owner, e.page.ID)) }, false},
		"purged":            {func(e *handEnv) { e.exec(e.t, `DELETE FROM pages WHERE id = ?`, e.page.ID) }, false},
		"new owner removed": {member, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHandEnv(t)
			req := e.ask(RoleEdit, e.page.ID)
			req.Confirm = e.plan(e.owner, req).Hash
			c.change(e)
			_, err := e.svc.HandOver(e.ctx, e.owner, req)
			var changed *HandoverChanged
			if errors.As(err, &changed) != c.again || !c.again && !errors.Is(err, ErrInvalid) {
				t.Errorf("err = %v", err)
			}
			if e.count(`pages WHERE owner_id = ?`, e.heir.ID) != 0 {
				t.Error("the page changed hands")
			}
		})
	}
	t.Run("edited, renamed and shared", func(t *testing.T) {
		e := newHandEnv(t)
		req := e.ask(RoleEdit, e.page.ID)
		req.Confirm = e.plan(e.owner, req).Hash
		must(t, e.svc.Rename(e.ctx, e.owner, e.page.ID, "Tên mới"))
		must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.reader.Email, RoleEdit))
		_, err := e.svc.HandOver(e.ctx, e.owner, req)
		must(t, err)
		if e.roleOf(e.reader, e.page.ID) != RoleEdit || e.events[0].Pages[0].Title != "Tên mới" {
			t.Error("the change made meanwhile was lost")
		}
	})
}

func TestTwoHandoversAtOnceGiveThePageOnce(t *testing.T) {
	e := newHandEnv(t)
	reqs := []HandoverRequest{e.ask(RoleNone, e.page.ID), {IDs: []string{e.page.ID}, To: e.reader.Email, Keep: RoleNone}}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range reqs {
		reqs[i].Confirm = e.plan(e.owner, reqs[i]).Hash
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.svc.HandOver(e.ctx, e.owner, reqs[i])
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("errs = %v", errs)
	}
	if e.count(`page_access WHERE page_id = ? AND rank = 3`, e.page.ID) != 1 || e.roleOf(e.owner, e.page.ID) != RoleNone || len(e.audits()) != 1 {
		t.Error("both handovers left something")
	}
}

func (e *handEnv) late(name string, before func(), do func() error, kept func() bool) {
	e.t.Helper()
	db := e.svc.db
	for range 20 {
		e.exec(e.t, `UPDATE pages SET owner_id = ?, attachments_public = 0, deleted_at = NULL, team_access = NULL`, e.owner.ID)
		before()
		hold, err := db.BeginTx(e.ctx, nil)
		must(e.t, err)
		waiting := func(run func()) {
			before := db.Stats().WaitCount
			go run()
			for db.Stats().WaitCount == before {
				time.Sleep(50 * time.Microsecond)
			}
		}
		wrote, moved := make(chan error, 1), make(chan error, 1)
		waiting(func() { wrote <- do() })
		waiting(func() {
			_, err := db.Exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, e.heir.ID, e.page.ID)
			moved <- err
		})
		must(e.t, hold.Rollback())
		if err := <-wrote; err == nil {
			e.t.Errorf("%s: no error", name)
		}
		must(e.t, <-moved)
		if !kept() {
			e.t.Errorf("%s: a late write of the old owner landed", name)
			return
		}
	}
}

func TestLateOwnerWritesAreRefusedAfterAHandover(t *testing.T) {
	e := newHandEnv(t)
	late := func(name string, do func() error) {
		t.Helper()
		links := 1
		if name == "public link" {
			links = 0
		}
		e.late(name, func() {
			e.exec(t, `DELETE FROM page_shares`)
			e.exec(t, `INSERT OR REPLACE INTO page_links(page_id, token, created_at, gen) VALUES (?, 'moi', 1, 1)`, e.page.ID)
			if links == 0 {
				e.exec(t, `DELETE FROM page_links`)
			}
		}, do, func() bool {
			return e.count(`page_links WHERE guest_comments = 0`) == links && e.count(`page_shares`) == 0 &&
				e.count(`pages WHERE attachments_public = 1 OR deleted_at IS NOT NULL OR team_access IS NOT NULL`) == 0
		})
	}
	late("public link", func() error { _, err := e.svc.EnablePublicLink(e.ctx, e.owner, e.page.ID); return err })
	late("attachments", func() error { return e.svc.SetAttachmentsPublic(e.ctx, e.owner, e.page.ID, true) })
	late("share", func() error { return e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.reader.Email, RoleEdit) })
	late("team access", func() error { return e.svc.SetTeamAccess(e.ctx, e.owner, e.page.ID, RoleEdit) })
	late("trash", func() error { return e.svc.Delete(e.ctx, e.owner, e.page.ID) })
	late("link options", func() error {
		return e.svc.SetPublicLinkOptions(e.ctx, e.owner, e.page.ID, LinkUpdate{GuestComments: true})
	})
	late("site", func() error {
		_, err := e.svc.WriteSite(e.ctx, e.owner, 0, SitePatch{Slug: ptr("so-tay"), Title: ptr("Sổ tay"), Nav: navOf(e.page.ID)})
		if n := e.count(`site_pages`); n != 0 {
			t.Errorf("%d entries on the old owner's site", n)
		}
		return err
	})
	late("link off", func() error { return e.svc.DisablePublicLink(e.ctx, e.owner, e.page.ID) })
}

func TestLateOwnerRemovalsAreRefusedAfterAHandover(t *testing.T) {
	board := []File{{Path: "index.html", Data: []byte(`<script src="` + testMarkers["board"] + `"></script>`)}}
	for name, do := range map[string]func(e *handEnv, folder, comment int64) error{
		"unshare": func(e *handEnv, _, _ int64) error {
			return e.svc.RemoveShare(e.ctx, e.owner, e.page.ID, e.reader.Email)
		},
		"group unshare": func(e *handEnv, _, _ int64) error { return e.svc.SetGroupShare(e.ctx, e.owner, e.page.ID, 5, RoleNone) },
		"folder":        func(e *handEnv, id, _ int64) error { return e.svc.MoveToFolder(e.ctx, e.owner, e.page.ID, id) },
		"comment":       func(e *handEnv, _, id int64) error { return e.svc.DeleteComment(e.ctx, e.owner, e.page.ID, id) },
		"page kind": func(e *handEnv, _, _ int64) error {
			_, err := e.svc.NewVersion(e.ctx, e.owner, e.page.ID, 1, board, nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHandEnv(t)
			e.exec(t, `INSERT INTO page_shares(page_id, email, role) VALUES (?1, ?2, 'view'), (?1, ?3, 'edit')`, e.page.ID, e.reader.Email, e.owner.Email)
			e.exec(t, `INSERT INTO user_groups(id, name, created_at) VALUES (5, 'Nhóm', 1)`)
			e.exec(t, `INSERT INTO page_group_shares(page_id, group_id, role) VALUES (?, 5, 'view')`, e.page.ID)
			e.exec(t, `INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?, 0, 0, 0, 'doc')`, e.page.ID)
			f, err := e.svc.CreateFolder(e.ctx, e.owner, "Hồ sơ", 0)
			must(t, err)
			c, err := e.svc.AddComment(e.ctx, e.reader, e.page.ID, "Của người đọc")
			must(t, err)
			e.late(name, func() {}, func() error { return do(e, f.ID, c.ID) }, func() bool {
				return e.count(`page_shares`) == 2 && e.count(`page_group_shares`) == 1 && e.count(`pages WHERE folder_id IS NOT NULL`) == 0 &&
					e.count(`page_comments`) == 1 && e.count(`live_stores WHERE kind = 'doc'`) == 1
			})
		})
	}
}

type timedLive struct {
	LiveCopier
	held time.Duration
}

func (l *timedLive) SeedPages(context.Context, []string) error { return nil }

func (l *timedLive) Handover(_ context.Context, change func(func(context.Context, *sql.Tx, []string) error) error) error {
	start := time.Now()
	defer func() { l.held = time.Since(start) }()
	return change(func(context.Context, *sql.Tx, []string) error { return nil })
}

func TestHandoverAndStorage(t *testing.T) {
	e := newHandEnv(t)
	e.exec(t, `INSERT INTO attachments(page_id, uploader_id, name, size, content_type, created_at) VALUES (?, 1, 'a', 600, 'text/plain', 1)`, e.page.ID)
	e.exec(t, `INSERT INTO form_files(id, form_id, field_id, uploader_id, name, size, content_type, created_at) VALUES ('f', ?, 'q', 1, 'b', 500, 'text/plain', 1)`, e.page.ID)
	moved, err := e.svc.Usage(e.ctx, e.owner.ID)
	must(t, err)
	e.create(t, e.heir, "Sẵn có")
	e.exec(t, `UPDATE page_versions SET size_bytes = 9000 WHERE created_by = ?`, e.heir.ID)
	before, err := e.svc.Usage(e.ctx, e.heir.ID)
	must(t, err)
	must(t, e.svc.SetQuota(e.ctx, e.admin, e.heir.ID, before+moved-1))
	req := e.ask(RoleEdit, e.page.ID)
	h := e.plan(e.owner, req)
	if h.Size != moved || !h.Over || h.Used != 0 || h.Quota != 0 {
		t.Fatalf("plan = %+v, want %d and no figure of the new owner", h, moved)
	}
	req.Confirm = h.Hash
	if _, err := e.svc.HandOver(e.ctx, e.owner, req); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), HumanBytes(moved)) || strings.Contains(err.Error(), HumanBytes(before+moved)) {
		t.Errorf("over the limit: %v", err)
	}
	all := HandoverRequest{From: e.owner.ID, To: e.heir.Email, Keep: RoleEdit}
	if h := e.hand(e.admin, all); !h.Over || h.Used != before+moved || h.Quota != before+moved-1 {
		t.Errorf("the administrator's handover = %+v", h)
	}
	if used, _ := e.svc.Usage(e.ctx, e.heir.ID); used != before+moved {
		t.Errorf("used = %d, want %d", used, before+moved)
	}
	if used, _ := e.svc.Usage(e.ctx, e.owner.ID); used != 0 {
		t.Errorf("the old owner still uses %d", used)
	}
}

func TestHandoverAndWorkspaces(t *testing.T) {
	e := newHandEnv(t)
	ws, err := e.svc.CreateWorkspace(e.ctx, e.admin, "Kế toán")
	must(t, err)
	must(t, e.svc.AddWorkspaceMember(e.ctx, e.admin, ws.ID, e.owner.ID, 0))
	must(t, e.svc.MoveToWorkspace(e.ctx, e.owner, e.page.ID, ws.ID, ""))
	if _, err := e.svc.PlanHandover(e.ctx, e.owner, e.ask(RoleEdit, e.page.ID)); !errors.Is(err, ErrInvalid) {
		t.Errorf("to someone outside the workspace: %v", err)
	}
	all := HandoverRequest{From: e.owner.ID, To: e.heir.Email, Keep: RoleEdit}
	if h := e.plan(e.admin, all); h.Outside != 1 {
		t.Errorf("plan = %+v", h)
	}
	must(t, e.svc.AddWorkspaceMember(e.ctx, e.admin, ws.ID, e.heir.ID, 0))
	e.hand(e.owner, e.ask(RoleEdit, e.page.ID))
	if p, err := e.svc.Get(e.ctx, e.heir, e.page.ID); err != nil || p.WorkspaceID != ws.ID {
		t.Errorf("workspace = %d %v", p.WorkspaceID, err)
	}
}

func TestAdministratorHandsOverAllPagesOfAMember(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprint("removed=", gone), func(t *testing.T) {
			e := newHandEnv(t)
			trashed := e.create(t, e.owner, "Rác")
			must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
			must(t, e.svc.SetShare(e.ctx, e.owner, e.page.ID, e.reader.Email, RoleView))
			e.exec(t, `INSERT INTO page_shares(page_id, email, role) VALUES (?, ?, 'edit')`, trashed.ID, e.owner.Email)
			if gone {
				must(t, e.users.RemoveAllowed(e.ctx, e.owner.Email))
			}
			req := HandoverRequest{From: e.owner.ID, To: e.admin.Email, Keep: RoleEdit}
			h := e.plan(e.admin, req)
			if h.Count != 1 || h.Trashed != 1 || len(h.Pages)+len(h.Stay) != 0 || h.FromMember == gone {
				t.Fatalf("plan = %+v", h)
			}
			done := e.hand(e.admin, req)
			if len(done.Pages) != 0 {
				t.Error("the administrator's answer names pages")
			}
			for _, id := range []string{e.page.ID, trashed.ID} {
				if e.ownerOf(id) != e.admin.ID {
					t.Errorf("%s stayed", id)
				}
			}
			want := RoleEdit
			if gone {
				want = RoleNone
			}
			if n := e.count(`page_shares WHERE email = ?`, e.owner.Email); (n > 0) != (want == RoleEdit) {
				t.Errorf("%d shares for the old owner", n)
			}
			if len(e.events) != 1 || e.events[0].Actor.ID != e.admin.ID || e.events[0].To.ID != e.admin.ID || len(e.audits()) != 2 {
				t.Errorf("events %+v, audits %v", e.events, e.audits())
			}
			if _, err := e.svc.PlanHandover(e.ctx, e.admin, req); !errors.Is(err, ErrInvalid) {
				t.Errorf("a member without pages: %v", err)
			}
		})
	}
}

func TestLargeHandoverIsShort(t *testing.T) {
	e := newHandEnv(t)
	e.exec(t, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 800)
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) SELECT 'big-' || i, ?, 'Trang ' || i, 1, 1, 1, '' FROM n`, e.owner.ID)
	req := HandoverRequest{From: e.owner.ID, To: e.heir.Email, Keep: RoleEdit}
	req.Confirm = e.plan(e.admin, req).Hash
	live := &timedLive{}
	e.svc.SetLive(live)
	_, err := e.svc.HandOver(e.ctx, e.admin, req)
	must(t, err)
	if e.count(`pages WHERE owner_id = ?`, e.heir.ID) != 801 || len(e.audits()) != 801 || len(e.events) != 1 {
		t.Error("not every page went over")
	}
	t.Logf("801 pages held the connection for %v", live.held)
	if live.held > time.Second {
		t.Errorf("held the connection for %v", live.held)
	}
}

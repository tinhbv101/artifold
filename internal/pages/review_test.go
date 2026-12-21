package pages

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"testing"

	"teampages/internal/audit"
)

func TestReviewStatusDerivation(t *testing.T) {
	cases := []struct {
		decisions []string
		want      string
	}{
		{nil, ReviewDraft},
		{[]string{DecisionPending}, ReviewPending},
		{[]string{DecisionApproved, DecisionPending}, ReviewPending},
		{[]string{DecisionChanges, DecisionPending}, ReviewChanges},
		{[]string{DecisionApproved, DecisionChanges}, ReviewChanges},
		{[]string{DecisionApproved, DecisionApproved}, ReviewApproved},
	}
	for _, c := range cases {
		if got := ReviewStatus(c.decisions); got != c.want {
			t.Errorf("ReviewStatus(%v) = %q, want %q", c.decisions, got, c.want)
		}
	}
}

func TestReviewAuthz(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor, viewer, outsider := e.user(t, "owner@x.com"), e.user(t, "ed@x.com"), e.user(t, "view@x.com"), e.user(t, "out@x.com")
	p := e.create(t, owner, "Đề xuất")
	if err := e.svc.SetShare(ctx, owner, p.ID, "ed@x.com", RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetShare(ctx, owner, p.ID, "view@x.com", RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RequestReview(ctx, viewer, p.ID, []string{"ed@x.com"}, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer request err = %v, want forbidden", err)
	}
	if _, err := e.svc.RequestReview(ctx, outsider, p.ID, []string{"ed@x.com"}, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider request err = %v, want not found", err)
	}
	if _, err := e.svc.RequestReview(ctx, editor, p.ID, []string{"out@x.com"}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-viewer reviewer err = %v, want invalid", err)
	}
	if _, err := e.svc.RequestReview(ctx, editor, p.ID, nil, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no reviewers err = %v, want invalid", err)
	}
	six := []string{"a@x.com", "b@x.com", "c@x.com", "d@x.com", "e@x.com", "f@x.com"}
	if _, err := e.svc.RequestReview(ctx, editor, p.ID, six, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("six reviewers err = %v, want invalid", err)
	}
	if _, err := e.svc.RequestReview(ctx, editor, p.ID, []string{"ed@x.com"}, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self review err = %v, want invalid", err)
	}
	r, err := e.svc.RequestReview(ctx, editor, p.ID, []string{" View@x.com ", "owner@x.com", "view@x.com"}, "Xem giúp")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != ReviewPending || len(r.Rounds) != 1 || len(r.Rounds[0].Reviewers) != 2 {
		t.Fatalf("review = %+v", r)
	}
	if _, err := e.svc.DecideReview(ctx, outsider, p.ID, DecisionApproved, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider decide err = %v, want not found", err)
	}
	if _, err := e.svc.DecideReview(ctx, editor, p.ID, DecisionApproved, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-reviewer decide err = %v, want forbidden", err)
	}
	if _, err := e.svc.DecideReview(ctx, viewer, p.ID, "maybe", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad decision err = %v, want invalid", err)
	}
	if _, err := e.svc.DecideReview(ctx, viewer, p.ID, DecisionChanges, " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("changes without note err = %v, want invalid", err)
	}
	got, err := e.svc.ReviewOf(ctx, viewer, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CanDecide || got.CanRequest {
		t.Fatalf("viewer flags = decide %v request %v", got.CanDecide, got.CanRequest)
	}
	if _, err := e.svc.ReviewOf(ctx, outsider, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("outsider status err = %v", err)
	}
}

func TestReviewRoundsAndStatus(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a, b := e.user(t, "owner@x.com"), e.user(t, "a@x.com"), e.user(t, "b@x.com")
	p := e.create(t, owner, "Kế hoạch")
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.ReviewOf(ctx, owner, p.ID)
	if err != nil || r.Status != ReviewDraft || len(r.Rounds) != 0 || !r.CanRequest {
		t.Fatalf("fresh review = %+v, %v", r, err)
	}
	if _, err := e.svc.RequestReview(ctx, owner, p.ID, []string{"a@x.com", "b@x.com"}, ""); err != nil {
		t.Fatal(err)
	}
	if r, err = e.svc.DecideReview(ctx, a, p.ID, DecisionApproved, "Ổn"); err != nil || r.Status != ReviewPending {
		t.Fatalf("after one approval = %q, %v", r.Status, err)
	}
	if r, err = e.svc.DecideReview(ctx, b, p.ID, DecisionChanges, "Sửa phần 2"); err != nil || r.Status != ReviewChanges {
		t.Fatalf("after changes = %q, %v", r.Status, err)
	}
	if r, err = e.svc.RequestReview(ctx, owner, p.ID, []string{"b@x.com"}, "Đã sửa"); err != nil || r.Status != ReviewPending {
		t.Fatalf("new round = %q, %v", r.Status, err)
	}
	if len(r.Rounds) != 2 || r.Rounds[0].Round != 2 || r.Rounds[1].Status != ReviewChanges || r.Rounds[0].Note != "Đã sửa" {
		t.Fatalf("rounds = %+v", r.Rounds)
	}
	if _, err := e.svc.DecideReview(ctx, a, p.ID, DecisionApproved, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old-round reviewer decide err = %v", err)
	}
	if r, err = e.svc.DecideReview(ctx, b, p.ID, DecisionApproved, ""); err != nil || r.Status != ReviewApproved {
		t.Fatalf("approved = %q, %v", r.Status, err)
	}
	rv := r.Rounds[0].Reviewers[0]
	if rv.Email != "b@x.com" || rv.Decision != DecisionApproved || rv.DecidedAt == nil {
		t.Fatalf("reviewer = %+v", rv)
	}
	got, err := e.svc.Get(ctx, a, p.ID)
	if err != nil || got.Review != ReviewApproved {
		t.Fatalf("page review = %q, %v", got.Review, err)
	}
}

func TestReviewHooksAndAudit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var events []ReviewEvent
	var calls []auditCall
	e.svc.OnReview(func(ev ReviewEvent) { events = append(events, ev) })
	e.svc.OnAudit(func(_ context.Context, actor int64, action, pageID string, details map[string]any) {
		calls = append(calls, auditCall{actor, action, pageID, details})
	})
	owner, a := e.user(t, "owner@x.com"), e.user(t, "a@x.com")
	p := e.create(t, owner, "Một")
	if err := e.svc.SetShare(ctx, owner, p.ID, "a@x.com", RoleView); err != nil {
		t.Fatal(err)
	}
	calls = nil
	if _, err := e.svc.RequestReview(ctx, owner, p.ID, []string{"a@x.com"}, "nhờ xem"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideReview(ctx, a, p.ID, DecisionChanges, "thiếu số liệu"); err != nil {
		t.Fatal(err)
	}
	wantEvents := []ReviewEvent{
		{PageID: p.ID, Actor: owner, Kind: ReviewEventRequest, Round: 1, Reviewers: []int64{a.ID}, RequesterID: owner.ID},
		{PageID: p.ID, Actor: a, Kind: ReviewEventDecision, Round: 1, Reviewers: []int64{a.ID}, RequesterID: owner.ID, Decision: DecisionChanges},
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("events:\n%+v\nwant:\n%+v", events, wantEvents)
	}
	wantCalls := []auditCall{
		{owner.ID, audit.ActionReviewRequest, p.ID, map[string]any{"round": 1, "reviewers": []string{"a@x.com"}}},
		{a.ID, audit.ActionReviewDecide, p.ID, map[string]any{"round": 1, "decision": DecisionChanges}},
	}
	if audit.Label(audit.ActionReviewRequest) == audit.ActionReviewRequest || audit.Label(audit.ActionReviewDecide) == audit.ActionReviewDecide {
		t.Fatal("review audit actions have no label")
	}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("audit:\n%v\nwant:\n%v", calls, wantCalls)
	}
}

func TestReviewListFilter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a := e.user(t, "owner@x.com"), e.user(t, "a@x.com")
	draft := e.create(t, owner, "Nháp")
	pending := e.create(t, owner, "Chờ")
	approved := e.create(t, owner, "Xong")
	for _, p := range []Page{pending, approved} {
		if err := e.svc.SetShare(ctx, owner, p.ID, "a@x.com", RoleView); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.RequestReview(ctx, owner, p.ID, []string{"a@x.com"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.DecideReview(ctx, a, approved.ID, DecisionApproved, ""); err != nil {
		t.Fatal(err)
	}
	for status, want := range map[string]string{ReviewDraft: draft.ID, ReviewPending: pending.ID, ReviewApproved: approved.ID} {
		f, err := ParseFilter(url.Values{"tab": {"mine"}, "review": {status}})
		if err != nil {
			t.Fatal(err)
		}
		if !f.Narrowed() || f.Values().Get("review") != status {
			t.Fatalf("filter %q: narrowed %v values %v", status, f.Narrowed(), f.Values())
		}
		list, err := e.svc.List(ctx, owner, f)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].ID != want || list[0].Review != status {
			t.Fatalf("review=%s: %+v", status, list)
		}
	}
	f, _ := ParseFilter(url.Values{"tab": {"mine"}, "review": {ReviewChanges}})
	if list, err := e.svc.List(ctx, owner, f); err != nil || len(list) != 0 {
		t.Fatalf("changes list = %v, %v", list, err)
	}
	if _, err := ParseFilter(url.Values{"review": {"maybe"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad review filter err = %v", err)
	}
}

func TestDecideReviewRoundChecksTheRoundAtomically(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, a := e.user(t, "owner@x.com"), e.user(t, "a@x.com")
	p := e.create(t, owner, "Kế hoạch")
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RequestReview(ctx, owner, p.ID, []string{"a@x.com"}, ""); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.DecideReviewRound(ctx, a, p.ID, 1, DecisionChanges, "")
	if err != nil || r.Status != ReviewChanges {
		t.Fatalf("changes without a note = %q, %v", r.Status, err)
	}
	if _, err := e.svc.DecideReview(ctx, a, p.ID, DecisionChanges, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("web changes without a note = %v", err)
	}
	if _, err := e.svc.RequestReview(ctx, owner, p.ID, []string{"a@x.com"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DecideReviewRound(ctx, a, p.ID, 1, DecisionApproved, ""); !errors.Is(err, ErrStaleRound) {
		t.Fatalf("stale round = %v", err)
	}
	r, err = e.svc.ReviewOf(ctx, owner, p.ID)
	if err != nil || r.Rounds[0].Reviewers[0].DecidedAt != nil {
		t.Fatalf("stale decision landed on round 2: %+v %v", r.Rounds[0], err)
	}
	if r, err = e.svc.DecideReviewRound(ctx, a, p.ID, 2, DecisionApproved, ""); err != nil || r.Status != ReviewApproved {
		t.Fatalf("current round = %q, %v", r.Status, err)
	}
}

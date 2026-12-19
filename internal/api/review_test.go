package api

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func TestReviewAPI(t *testing.T) {
	e := newEnv(t)
	owner, rev, other := e.signIn("owner@x.com"), e.signIn("rev@x.com"), e.signIn("other@x.com")
	p := owner.createPage("Đề án")
	if err := e.ps.SetShare(context.Background(), auth.User{ID: owner.id, Email: "owner@x.com"}, p.ID, "rev@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/pages/" + p.ID + "/review"
	type reviewer struct {
		Email, Decision, Note string
	}
	type round struct {
		Round     int
		Status    string
		Reviewers []reviewer
	}
	type body struct {
		Status     string
		CanRequest bool `json:"can_request"`
		CanDecide  bool `json:"can_decide"`
		Rounds     []round
	}
	if got := decode[body](t, owner.do(http.MethodGet, base, nil), http.StatusOK); got.Status != "draft" || !got.CanRequest || got.Rounds == nil {
		t.Fatalf("fresh = %+v", got)
	}
	if w := other.do(http.MethodGet, base, nil); w.Code != http.StatusNotFound {
		t.Fatalf("other get = %d", w.Code)
	}
	if w := rev.do(http.MethodPost, base, map[string]any{"reviewers": []string{"owner@x.com"}}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer request = %d", w.Code)
	}
	got := decode[body](t, owner.do(http.MethodPost, base, map[string]any{"reviewers": []string{"rev@x.com"}, "note": "xem"}), http.StatusCreated)
	if got.Status != "pending" || len(got.Rounds) != 1 || got.Rounds[0].Reviewers[0].Email != "rev@x.com" {
		t.Fatalf("request = %+v", got)
	}
	if w := owner.do(http.MethodPost, base+"/decide", map[string]any{"decision": "approved"}); w.Code != http.StatusForbidden {
		t.Fatalf("non-reviewer decide = %d", w.Code)
	}
	got = decode[body](t, rev.do(http.MethodPost, base+"/decide", map[string]any{"decision": "approved", "note": "ổn"}), http.StatusOK)
	if got.Status != "approved" || got.Rounds[0].Reviewers[0].Decision != "approved" {
		t.Fatalf("decide = %+v", got)
	}
	list := decode[struct{ Pages []struct{ ID, Review string } }](t, owner.do(http.MethodGet, "/api/v1/pages?review=approved", nil), http.StatusOK)
	if len(list.Pages) != 1 || list.Pages[0].ID != p.ID || list.Pages[0].Review != "approved" {
		t.Fatalf("list = %+v", list)
	}
}

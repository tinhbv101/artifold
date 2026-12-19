package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestMCP_Review(t *testing.T) {
	e := newEnv(t)
	ua, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	var p PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Plan", Files: site("x")}, &p)
	if err := e.pages.SetShare(context.Background(), ua, p.ID, "b@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	var st ReviewOut
	mustCall(t, a, "review_status", ReviewStatusIn{ID: p.ID}, &st)
	if st.Status != "draft" || !st.CanRequest {
		t.Fatalf("fresh = %+v", st)
	}
	if msg := call(t, a, "review_request", ReviewRequestIn{ID: p.ID, Reviewers: []string{"c@example.com"}}, nil); !strings.Contains(msg, "cannot view") {
		t.Errorf("non-viewer reviewer = %q", msg)
	}
	if msg := call(t, b, "review_request", ReviewRequestIn{ID: p.ID, Reviewers: []string{"a@example.com"}}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("viewer request = %q", msg)
	}
	mustCall(t, a, "review_request", ReviewRequestIn{ID: p.ID, Reviewers: []string{"b@example.com"}, Note: "xem giúp"}, &st)
	if st.Status != "pending" || len(st.Rounds) != 1 || st.Rounds[0].Reviewers[0].Email != "b@example.com" {
		t.Fatalf("request = %+v", st)
	}
	if msg := call(t, c, "review_decide", ReviewDecideIn{ID: p.ID, Decision: "approved"}, nil); msg != "not found" {
		t.Errorf("stranger decide = %q", msg)
	}
	if msg := call(t, a, "review_decide", ReviewDecideIn{ID: p.ID, Decision: "approved"}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("non-reviewer decide = %q", msg)
	}
	mustCall(t, b, "review_decide", ReviewDecideIn{ID: p.ID, Decision: "changes", Note: "thiếu số liệu"}, &st)
	if st.Status != "changes" || st.Rounds[0].Reviewers[0].Note != "thiếu số liệu" {
		t.Fatalf("decide = %+v", st)
	}
	var list ListOut
	mustCall(t, a, "list", ListIn{Review: "changes"}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != p.ID {
		t.Fatalf("review list = %+v", list.Pages)
	}
}

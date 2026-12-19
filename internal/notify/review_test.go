package notify

import (
	"context"
	"testing"

	"teampages/internal/pages"
)

func TestReviewNotes(t *testing.T) {
	s, st, onNew := newTestService(t, uA, uB, uO)
	ctx := context.Background()
	s.Review(ctx, pages.ReviewEvent{PageID: "p1", Actor: uO, Kind: pages.ReviewEventRequest, Round: 2,
		Reviewers: []int64{uA.ID, uC.ID, uO.ID}, RequesterID: uO.ID})
	eq(t, kinds(t, st), "1:review_request:r2:4")
	s.Review(ctx, pages.ReviewEvent{PageID: "p1", Actor: uA, Kind: pages.ReviewEventDecision, Round: 2,
		Reviewers: []int64{uA.ID}, RequesterID: uO.ID, Decision: pages.DecisionApproved})
	eq(t, kinds(t, st), "1:review_request:r2:4", "4:review_decision:r2:1")
	if len(*onNew) != 2 || (*onNew)[1][0].Kind != KindReviewDecision {
		t.Fatalf("OnNew = %+v", *onNew)
	}
}

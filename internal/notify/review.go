package notify

import (
	"context"
	"log"
	"strconv"

	"teampages/internal/pages"
)

const (
	KindReviewRequest  = "review_request"
	KindReviewDecision = "review_decision"
)

// Review notifies the named reviewers of a new request, or the requester of a decision.
func (s *Service) Review(ctx context.Context, ev pages.ReviewEvent) {
	if ev.Actor.ID == 0 {
		return
	}
	viewers, err := s.pages.Viewers(ctx, ev.PageID)
	if err != nil {
		log.Printf("notify review %s: %v", ev.PageID, err)
		return
	}
	r := recipients{}
	if ev.Kind == pages.ReviewEventRequest {
		for _, id := range ev.Reviewers {
			r.add(id, KindReviewRequest)
		}
	} else {
		r.add(ev.RequesterID, KindReviewDecision)
	}
	s.send(ctx, ev.PageID, ev.Actor.ID, "r"+strconv.Itoa(ev.Round), r, viewers)
}

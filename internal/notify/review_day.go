package notify

import "context"

// KindReviewDay tells the person in charge of a page that its review day has come; it has no actor.
const KindReviewDay = "review_day"

// ReviewDay stores the note for userID, even when they muted the page.
func (s *Service) ReviewDay(ctx context.Context, pageID string, userID int64) error {
	return s.insert(ctx, []Note{{UserID: userID, Kind: KindReviewDay, PageID: pageID}})
}

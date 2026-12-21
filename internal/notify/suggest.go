package notify

import (
	"context"
	"log"
	"strconv"

	"teampages/internal/live"
)

const (
	KindSuggest  = "suggest"
	suggestBatch = 600
)

// Suggested tells a doc's owner that a member suggested changes, at most once per member every ten minutes.
func (s *Service) Suggested(ctx context.Context, pageID string, a live.Author) {
	if a.ID == 0 {
		return
	}
	viewers, owner, err := s.audience(ctx, pageID)
	if err != nil || owner == a.ID {
		if err != nil {
			log.Printf("notify suggest %s: %v", pageID, err)
		}
		return
	}
	first, err := s.store.claim(ctx, pageID, "s", a.ID, "suggest:"+strconv.FormatInt(s.store.now().Unix()/suggestBatch, 10))
	if err != nil || !first {
		if err != nil {
			log.Printf("notify suggest %s: %v", pageID, err)
		}
		return
	}
	s.send(ctx, pageID, a.ID, "s", recipients{owner: KindSuggest}, viewers)
}

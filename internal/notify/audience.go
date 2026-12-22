package notify

import (
	"context"
	"log"
)

// KindAudience tells an owner that more people can open their page because access grew on a page it inherits from.
const KindAudience = "audience"

// SubpageOpened notifies the page's owner once until they read it, however many changes follow.
func (s *Service) SubpageOpened(ctx context.Context, pageID string, ownerID, actorID int64) {
	if ownerID == actorID {
		return
	}
	told, err := s.store.unreadKind(ctx, ownerID, pageID, KindAudience)
	if err == nil && !told {
		err = s.insert(ctx, []Note{{UserID: ownerID, ActorID: actorID, Kind: KindAudience, PageID: pageID}})
	}
	if err != nil {
		log.Printf("notify audience %s: %v", pageID, err)
	}
}

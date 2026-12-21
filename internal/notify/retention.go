package notify

import (
	"context"
	"time"
)

// KindRetention warns a page owner that a workspace retention policy will trash the page; its Ref is the date.
const KindRetention = "retention"

func (s *Service) Retention(ctx context.Context, ownerID int64, pageID string, trashAt time.Time) error {
	return s.insert(ctx, []Note{{UserID: ownerID, ActorID: ownerID, Kind: KindRetention, PageID: pageID, Ref: trashAt.Format("2006-01-02")}})
}

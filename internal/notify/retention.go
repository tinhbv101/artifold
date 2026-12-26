package notify

import (
	"context"
	"time"
)

// KindRetention warns a page owner that a workspace retention policy will trash the page; its Ref is the date.
const KindRetention = "retention"

// KindRetentionLocked is the warning for a locked page, which stays where it is.
const KindRetentionLocked = "retention_locked"

// Retention warns ownerID; a zero trashAt means that the page is locked and will not be trashed.
func (s *Service) Retention(ctx context.Context, ownerID int64, pageID string, trashAt time.Time) error {
	if trashAt.IsZero() {
		return s.insert(ctx, []Note{{UserID: ownerID, ActorID: ownerID, Kind: KindRetentionLocked, PageID: pageID}})
	}
	return s.insert(ctx, []Note{{UserID: ownerID, ActorID: ownerID, Kind: KindRetention, PageID: pageID, Ref: trashAt.Format("2006-01-02")}})
}

package notify

import (
	"context"
	"log"
)

const GuestName = "Khách"

func (s *Service) GuestComment(ctx context.Context, pageID, ref string) {
	viewers, owner, err := s.audience(ctx, pageID)
	if err != nil {
		log.Printf("notify guest comment %s: %v", pageID, err)
		return
	}
	if pending, err := s.store.unreadGuestNote(ctx, owner, pageID); err != nil || pending {
		if err != nil {
			log.Printf("notify guest comment %s: %v", pageID, err)
		}
		return
	}
	r := recipients{}
	r.add(owner, "comment")
	s.send(ctx, pageID, 0, ref, r, viewers)
}

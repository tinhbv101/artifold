package notify

import (
	"context"
	"log"
	"strconv"

	"teampages/internal/auth"
)

// AttachmentComment notifies for a comment pinned on an attachment: mentions, earlier thread participants, the owner, watchers.
func (s *Service) AttachmentComment(ctx context.Context, pageID string, actor auth.User, attachmentID int64, body string, participants []int64) {
	if actor.ID == 0 {
		return
	}
	viewers, owner, err := s.audience(ctx, pageID)
	if err != nil {
		log.Printf("notify attachment comment %s: %v", pageID, err)
		return
	}
	r := recipients{}
	r.add(owner, "comment")
	s.addWatchers(ctx, pageID, "comment", r)
	for _, id := range participants {
		r.add(id, "reply")
	}
	for _, id := range Mentions(body, viewers) {
		r.add(id, "mention")
	}
	s.send(ctx, pageID, actor.ID, "f"+strconv.FormatInt(attachmentID, 10), r, viewers)
}

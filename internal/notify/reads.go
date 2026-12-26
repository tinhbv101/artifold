package notify

import "context"

// Notes about confirming that a page was read: the request, in the asker's name, and reminders, whose actor may be 0.
const (
	KindReadRequest  = "read_request"
	KindReadReminder = "read_reminder"
)

// Read stores one note for each of users, all members who can open the page now, even when they muted it.
func (s *Service) Read(ctx context.Context, kind, pageID string, actorID int64, users []int64) error {
	notes := make([]Note, len(users))
	for i, id := range users {
		notes[i] = Note{UserID: id, ActorID: actorID, Kind: kind, PageID: pageID}
	}
	return s.insert(ctx, notes)
}

// NotePath is the app path of a note that ApprovalText describes.
func NotePath(n Note) string {
	switch n.Kind {
	case KindReadRequest, KindReadReminder:
		return "/a/" + n.PageID + "#reads"
	case KindRetentionLocked:
		return "/a/" + n.PageID
	case KindReviewDay:
		return "/a/" + n.PageID + "#freshness"
	}
	return ApprovalPath(n.Ref)
}

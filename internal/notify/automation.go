package notify

import (
	"context"
	"slices"
)

// KindAutomation is a note sent by an automation rule; its Ref is "a" and the message, or "p" and a notice to the rule owner.
const KindAutomation = "automation"

const maxAutomationRunes = 300

func automationRef(prefix, msg string) string {
	r := []rune(msg)
	if len(r) > maxAutomationRunes {
		msg = string(r[:maxAutomationRunes-1]) + "…"
	}
	return prefix + msg
}

// Automation notes msg to each of users who can view pageID now, the rule owner included, and returns how many got it.
func (s *Service) Automation(ctx context.Context, pageID string, ownerID int64, users []int64, msg string) (int, error) {
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		return 0, err
	}
	var notes []Note
	for _, v := range viewers {
		if slices.Contains(users, v.ID) {
			notes = append(notes, Note{UserID: v.ID, ActorID: ownerID, Kind: KindAutomation, PageID: pageID, Ref: automationRef("a", msg)})
		}
	}
	notes, err = s.store.unmuted(ctx, notes)
	if err != nil {
		return 0, err
	}
	return len(notes), s.insert(ctx, notes)
}

// AutomationNotice tells a rule owner about their rule, such as it being paused; the feed shows it even when the owner
// can no longer view pageID, without the page title.
func (s *Service) AutomationNotice(ctx context.Context, ownerID int64, pageID, msg string) error {
	return s.insert(ctx, []Note{{UserID: ownerID, ActorID: ownerID, Kind: KindAutomation, PageID: pageID, Ref: automationRef("p", msg)}})
}

func (s *Service) insert(ctx context.Context, notes []Note) error {
	notes, err := s.store.unmuted(ctx, notes)
	if err != nil || len(notes) == 0 {
		return err
	}
	out, err := s.store.Insert(ctx, notes)
	if err == nil && s.onNew != nil {
		s.onNew(out)
	}
	return err
}

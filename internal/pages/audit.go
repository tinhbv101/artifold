package pages

import "context"

// OnAudit registers fn to run after each committed owner or editor action worth an audit entry.
func (s *Service) OnAudit(fn func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) {
	s.onAudit = fn
}

func (s *Service) audit(ctx context.Context, actorID int64, action, pageID string, details map[string]any) {
	if s.onAudit != nil {
		s.onAudit(ctx, actorID, action, pageID, details)
	}
}

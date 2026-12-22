package live

import "context"

// OnAudit registers fn to run after a history restore, a published draft or a team library change; set once before serving.
func (s *Server) OnAudit(fn func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) {
	s.onAudit = fn
}

func (s *Server) audit(ctx context.Context, actorID int64, action, pageID string, details map[string]any) {
	if s.onAudit != nil {
		s.onAudit(ctx, actorID, action, pageID, details)
	}
}

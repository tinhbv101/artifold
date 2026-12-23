package auth

import "context"

// OnAudit registers fn to run after a signed-in user changes the whitelist or a passkey; set once before serving.
func (s *Store) OnAudit(fn func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) {
	s.onAudit = fn
}

func (s *Store) auditWhitelist(ctx context.Context, action, email string) {
	if u, ok := UserFrom(ctx); ok {
		s.audit(ctx, u.ID, action, map[string]any{"email": email})
	}
}

func (s *Store) audit(ctx context.Context, actorID int64, action string, details map[string]any) {
	if s.onAudit != nil {
		s.onAudit(ctx, actorID, action, "", details)
	}
}

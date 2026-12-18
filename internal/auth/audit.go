package auth

import "context"

// OnAudit registers fn to run after a signed-in user changes the whitelist; set once before serving.
func (s *Store) OnAudit(fn func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) {
	s.onAudit = fn
}

func (s *Store) auditWhitelist(ctx context.Context, action, email string) {
	u, ok := UserFrom(ctx)
	if ok && s.onAudit != nil {
		s.onAudit(ctx, u.ID, action, "", map[string]any{"email": email})
	}
}

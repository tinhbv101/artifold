package pages

import (
	"context"

	"teampages/internal/auth"
)

// InWorkspace reports whether u belongs to workspace wsID, directly or through a group.
func (s *Service) InWorkspace(ctx context.Context, u auth.User, wsID int64) (bool, error) {
	return s.isWorkspaceMember(ctx, u.ID, wsID)
}

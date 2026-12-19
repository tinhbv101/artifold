package live

import "context"

// EditAsBot is EditAsSystem attributed to a named bot (user id 0), such as an AI reply in a comment thread.
func (s *Server) EditAsBot(ctx context.Context, pageID, kind, name string, maxOps int, fn EditFunc) (int64, error) {
	k, ok := s.kinds[kind]
	if !ok {
		return 0, ErrNotLive
	}
	return s.edit(ctx, pageID, k, Author{Name: name}, maxOps, fn)
}

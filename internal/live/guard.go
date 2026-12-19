package live

import (
	"context"
	"errors"

	"teampages/internal/pages"
)

func (s *Server) guard(ctx context.Context, pageID string, k Kind, a Author, ops []Op) error {
	if a.System() {
		return nil
	}
	if k.OwnerOnly != nil {
		if err := k.OwnerOnly(ops); err != nil {
			owner, _, oerr := s.pages.OwnerVersion(ctx, pageID)
			if oerr != nil {
				return oerr
			}
			if owner != a.ID {
				return err
			}
		}
	}
	if k.Guard == nil {
		return nil
	}
	known := map[int64]bool{}
	return k.Guard(ops, func(uid int64) (bool, error) {
		if ok, done := known[uid]; done {
			return ok, nil
		}
		_, err := s.pages.Access(ctx, uid, pageID)
		if err != nil && !errors.Is(err, pages.ErrNotFound) && !errors.Is(err, pages.ErrForbidden) {
			return false, err
		}
		known[uid] = err == nil
		return known[uid], nil
	})
}

package live

import (
	"context"
	"errors"
	"log"
	"strings"

	"teampages/internal/pages"
)

func (s *Server) guard(ctx context.Context, pageID string, k Kind, a Author, ops []Op) error {
	if a.System() {
		return nil
	}
	if err := s.ownerOnly(ctx, pageID, k, a, ops); err != nil {
		return err
	}
	if err := s.guardTargets(ctx, k, a, ops); err != nil {
		return err
	}
	known := map[int64]bool{}
	canView := func(uid int64) (bool, error) {
		if ok, done := known[uid]; done {
			return ok, nil
		}
		_, err := s.pages.Access(ctx, uid, pageID)
		if err != nil && !errors.Is(err, pages.ErrNotFound) && !errors.Is(err, pages.ErrForbidden) {
			return false, err
		}
		known[uid] = err == nil
		return known[uid], nil
	}
	if k.Assignees != nil && !a.Restore {
		named, err := k.Assignees(ctx, s.store.db, pageID, ops)
		if err != nil {
			return err
		}
		for _, n := range named {
			if ok, err := canView(n.Who); err != nil {
				return err
			} else if !ok {
				return &RefusedError{IDs: []string{n.Block}, Reason: k.NoAssignee.Error()}
			}
		}
	}
	if k.Guard == nil {
		return nil
	}
	return k.Guard(ops, canView)
}

const scriptedReason = "trang này chạy mã riêng của người tạo nên không đổi được mục này tại đây"

func (s *Server) ownerOnly(ctx context.Context, pageID string, k Kind, a Author, ops []Op) error {
	if a.System() || k.OwnerOnly == nil {
		return nil
	}
	err := k.OwnerOnly(ops)
	if err == nil {
		return nil
	}
	owner, _, oerr := s.pages.OwnerVersion(ctx, pageID)
	if oerr != nil {
		return oerr
	}
	if owner != a.ID {
		return err
	}
	if a.Scripted {
		return &RefusedError{Reason: scriptedReason}
	}
	return nil
}

func (s *Server) guardTargets(ctx context.Context, k Kind, a Author, ops []Op) error {
	if k.Targets == nil {
		return nil
	}
	for _, id := range k.Targets(ops) {
		p, err := s.pages.Access(ctx, a.ID, id)
		if err != nil && !errors.Is(err, pages.ErrNotFound) && !errors.Is(err, pages.ErrForbidden) {
			return err
		}
		if err != nil || p.LiveKind != k.Name || p.DeletedAt != nil {
			return &RefusedError{Reason: "trang liên kết phải là " + strings.ToLower(k.Label) + " bạn xem được"}
		}
	}
	return nil
}

func (s *Server) binds(ctx context.Context, pageID string, k Kind, a Author, ops []Op) ([]pages.Page, error) {
	if a.System() || k.Binds == nil {
		return nil, nil
	}
	ids, err := k.Binds(func(coll string) ([]Record, error) { return s.store.collection(ctx, pageID, coll) }, ops)
	if err != nil {
		return nil, err
	}
	if a.Scripted && len(ids) > 0 {
		return nil, &RefusedError{Reason: scriptedReason}
	}
	sources := make([]pages.Page, 0, len(ids))
	for _, id := range ids {
		p, err := s.pages.Access(ctx, a.ID, id)
		if err != nil && !errors.Is(err, pages.ErrNotFound) && !errors.Is(err, pages.ErrForbidden) {
			return nil, err
		}
		if err != nil || p.DeletedAt != nil {
			return nil, &RefusedError{Reason: "bạn không xem được trang nguồn này"}
		}
		sources = append(sources, p)
	}
	return sources, nil
}

// seedSources stores the first content of never-opened pages the batch points at, so the records it names stay the same ones when a new
// version comes; the caller holds writeMu.
func (s *Server) seedSources(ctx context.Context, sources []pages.Page) {
	for _, p := range sources {
		if err := s.seedLocked(ctx, s.kinds[p.LiveKind], p.ID, p.CurrentVersion); err != nil {
			log.Printf("live seed %s: %v", p.ID, err)
		}
	}
}

func (s *Server) settle(ctx context.Context, pageID string, k Kind, a Author, ops []Op) ([]Op, error) {
	if a.System() || k.Settle == nil {
		return ops, nil
	}
	return k.Settle(a, func(coll string) ([]Record, error) { return s.store.collection(ctx, pageID, coll) },
		func(id string) ([]Record, error) {
			p, err := s.pages.Access(ctx, a.ID, id)
			if err != nil {
				return nil, nil
			}
			if !a.Upkeep {
				s.seedSources(ctx, []pages.Page{p})
			}
			_, recs, err := s.store.Snapshot(ctx, id)
			return recs, err
		}, ops)
}

// protected runs the kind's Protected check on committed records; the caller holds writeMu, so no protection lands in between.
func (s *Server) protected(ctx context.Context, pageID string, k Kind, a Author, ops []Op) error {
	if a.System() || k.Protected == nil {
		return nil
	}
	read := func(coll string) ([]Record, error) { return s.store.collection(ctx, pageID, coll) }
	err := k.Protected(a.ID, read, ops)
	if err == nil {
		return nil
	}
	owner, _, oerr := s.pages.OwnerVersion(ctx, pageID)
	if oerr != nil {
		return oerr
	}
	if owner != a.ID {
		return err
	}
	return nil
}

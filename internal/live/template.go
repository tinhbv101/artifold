package live

import (
	"context"

	"teampages/internal/pages"
)

// TemplateRecords returns what a template may copy from a live page: its current records without private collections, withheld or deleted records.
func (s *Server) TemplateRecords(ctx context.Context, userID int64, pageID string) (Kind, []Record, error) {
	p, err := s.pages.Access(ctx, userID, pageID)
	if err != nil {
		return Kind{}, nil, err
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok {
		return Kind{}, nil, &NotLiveError{}
	}
	v, err := s.Peek(ctx, userID, pageID, k.Name)
	if err != nil {
		return Kind{}, nil, err
	}
	shown, err := k.ShownOf(v.Records)
	if err != nil {
		return Kind{}, nil, err
	}
	out := []Record{}
	for _, r := range k.publicView(shown) {
		if !r.Deleted {
			out = append(out, Record{Coll: r.Coll, ID: r.ID, Data: r.Data})
		}
	}
	return k, out, nil
}

// Fill makes a live page the user can edit hold exactly target's public records, in one batch.
func (s *Server) Fill(ctx context.Context, userID int64, pageID string, target []Record) (int64, error) {
	p, err := s.pages.Access(ctx, userID, pageID)
	if err != nil {
		return 0, err
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok {
		return 0, &NotLiveError{}
	}
	if p.MyRole < pages.RoleEdit || p.DeletedAt != nil {
		return 0, pages.ErrForbidden
	}
	a, err := s.author(ctx, userID)
	if err != nil {
		return 0, err
	}
	k.Binds = nil
	return s.edit(ctx, pageID, k, a, 2*k.MaxRecords+1, func(_ int64, recs []Record) ([]Op, error) {
		ops, err := s.ownerOnlyKept(ctx, pageID, k, a, restoreOps(k, recs, k.publicView(target)))
		if err != nil {
			return nil, err
		}
		return ops, s.guard(ctx, pageID, k, a, ops)
	})
}

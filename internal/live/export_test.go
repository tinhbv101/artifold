package live

import "context"

// ApplyAs is apply for tests of a kind's own rules.
func (s *Store) ApplyAs(ctx context.Context, pageID string, by Author, ops []Op, k Kind) (Result, error) {
	return s.apply(ctx, pageID, by, ops, k, MaxOps)
}

// WriteDraftAs is writeDraft for the same tests.
func (s *Store) WriteDraftAs(ctx context.Context, pageID string, by Author, ops []Op, k Kind) (Result, error) {
	return s.writeDraft(ctx, pageID, by, ops, k, s.now())
}

// SpendOpIDs leaves the person only left more stored op ids today.
func (s *Store) SpendOpIDs(pageID string, uid int64, left int) {
	for range opIDsPerDay - left {
		s.opIDs.Allow(opIDKey(pageID, uid))
	}
}

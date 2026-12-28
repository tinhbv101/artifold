package live

import (
	"context"
	"database/sql"
	"log"
)

// Change is one server write to a live page within Together.
type Change struct {
	PageID, Kind string
	MaxOps       int
	Ops          []Op
}

// Together stores changes to several live pages, and what also writes, in one transaction. plan reads the pages while no
// other live write can land; it runs before the transaction, so it may use the store.
func (s *Server) Together(ctx context.Context, plan func() (changes []Change, also func(ctx context.Context, tx *sql.Tx) error, err error)) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	changes, also, err := plan()
	if err != nil {
		return err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := also(ctx, tx); err != nil {
		return err
	}
	results := make([]Result, len(changes))
	for i, c := range changes {
		k, ok := s.kinds[c.Kind]
		if !ok {
			return ErrNotLive
		}
		if len(c.Ops) > c.MaxOps {
			return limitErr("tối đa %d thao tác mỗi lần", c.MaxOps)
		}
		if results[i], _, err = s.store.applyIn(ctx, tx, c.PageID, Author{}, c.Ops, k, k.Name); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for i, c := range changes {
		if err := s.announce(c.PageID, s.kinds[c.Kind], Author{}, results[i]); err != nil {
			log.Printf("live %s: %v", c.PageID, err)
		}
	}
	return nil
}

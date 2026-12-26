package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"

	"teampages/internal/pages"
)

// SeedPages stores the first content of never-opened pages whose kind has records only an owner may write. Seeding asks
// who owns the page, so it has to happen before the owner changes.
func (s *Server) SeedPages(ctx context.Context, ids []string) error {
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT p.id, p.live_kind, p.current_version FROM pages p
		WHERE p.id IN (SELECT value FROM json_each(?)) AND p.live_kind <> '' AND NOT EXISTS (SELECT 1 FROM live_stores l WHERE l.page_id = p.id AND l.seq > 0)`, string(list))
	if err != nil {
		return err
	}
	defer rows.Close()
	type fresh struct {
		id, kind string
		version  int
	}
	var found []fresh
	for rows.Next() {
		var f fresh
		if err := rows.Scan(&f.id, &f.kind, &f.version); err != nil {
			return err
		}
		found = append(found, f)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, f := range found {
		k, ok := s.kinds[f.kind]
		if !ok || k.OwnerOnly == nil {
			continue
		}
		if err := s.SeedIfEmpty(ctx, k, f.id, f.version); err != nil {
			log.Printf("live seed %s: %v", f.id, err)
		}
	}
	return nil
}

// Handover runs change, which gives pages to another owner in its own transaction, while no live write can land. change
// calls off with that transaction to stop those pages from showing data or taking answers publicly; viewers hear about
// it once change returns without an error.
func (s *Server) Handover(ctx context.Context, change func(off func(context.Context, *sql.Tx, []string) error) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	type batch struct {
		page string
		kind Kind
		res  Result
	}
	var done []batch
	err := change(func(ctx context.Context, tx *sql.Tx, ids []string) error {
		open, err := publicSwitches(ctx, tx, ids)
		if err != nil {
			return err
		}
		for _, o := range open {
			k, ok := s.kinds[o.kind]
			if !ok {
				continue
			}
			op := Op{Op: "patch", Coll: o.Coll, ID: o.ID, Fields: map[string]json.RawMessage{"public": json.RawMessage("null"), "files": json.RawMessage("null")}}
			res, _, err := s.store.applyIn(ctx, tx, o.page, Author{Upkeep: true}, []Op{op}, k, o.shown)
			if err != nil {
				return err
			}
			if o.shown != "" {
				done = append(done, batch{o.page, k, res})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, b := range done {
		if err := s.announce(b.page, b.kind, Author{}, b.res); err != nil {
			log.Printf("live handover %s: %v", b.page, err)
		}
	}
	return nil
}

type publicSwitch struct {
	Record
	page, kind, shown string
}

func publicSwitches(ctx context.Context, tx *sql.Tx, ids []string) ([]publicSwitch, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.id, (SELECT l.kind FROM live_stores l WHERE l.page_id = p.id), p.live_kind, r.coll, r.id FROM json_each(?) j JOIN pages p ON p.id = j.value
		JOIN live_records r ON r.page_id = p.id WHERE `+pages.PublicSwitch, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []publicSwitch
	for rows.Next() {
		var o publicSwitch
		if err := rows.Scan(&o.page, &o.kind, &o.shown, &o.Coll, &o.ID); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

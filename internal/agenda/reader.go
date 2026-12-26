package agenda

import (
	"context"
	"database/sql"
	"encoding/json"

	"teampages/internal/live"
)

type reader struct {
	db    *sql.DB
	stmts map[string]*sql.Stmt
}

func newReader(db *sql.DB) *reader { return &reader{db, map[string]*sql.Stmt{}} }

func (r *reader) close() {
	for _, st := range r.stmts {
		st.Close()
	}
}

func (r *reader) records(ctx context.Context, query string, args ...any) ([]live.Record, error) {
	st := r.stmts[query]
	if st == nil {
		var err error
		if st, err = r.db.PrepareContext(ctx, query); err != nil {
			return nil, err
		}
		r.stmts[query] = st
	}
	rows, err := st.QueryContext(ctx, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []live.Record
	for rows.Next() {
		var x live.Record
		var data string
		if err := rows.Scan(&x.Coll, &x.ID, &data); err != nil {
			return nil, err
		}
		x.Data = json.RawMessage(data)
		out = append(out, x)
	}
	return out, rows.Err()
}

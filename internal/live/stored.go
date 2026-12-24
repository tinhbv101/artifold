package live

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
)

// EachStored passes everything a page can still show to seen, until it returns true: its records with the deleted ones,
// every snapshot, then the records again, for what a restore brought back meanwhile.
func (st *Store) EachStored(ctx context.Context, pageID string, seen func(data []byte) bool) error {
	done, err := st.eachRecord(ctx, pageID, seen)
	if done || err != nil {
		return err
	}
	ids, err := st.snapshotIDs(ctx, pageID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var blob []byte
		err := st.db.QueryRowContext(ctx, `SELECT data FROM live_snapshots WHERE id = ?`, id).Scan(&blob)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		zr, err := gzip.NewReader(bytes.NewReader(blob))
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			return err
		}
		if seen(raw) {
			return nil
		}
	}
	_, err = st.eachRecord(ctx, pageID, seen)
	return err
}

func (st *Store) eachRecord(ctx context.Context, pageID string, seen func([]byte) bool) (bool, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT data FROM live_records WHERE page_id = ?`, pageID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return false, err
		}
		if seen(data) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (st *Store) snapshotIDs(ctx context.Context, pageID string) ([]int64, error) {
	rows, err := st.db.QueryContext(ctx, `SELECT id FROM live_snapshots WHERE page_id = ? ORDER BY id DESC`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

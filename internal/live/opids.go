package live

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// OpIDTTL is how long an applied op id is remembered, so a resend that late is still answered without applying it again.
	OpIDTTL = 60 * 24 * time.Hour

	// opIDsPerDay is how many op ids one person's edits of one page may store in a day; edits past it are applied, only not remembered.
	opIDsPerDay = 10_000

	// mergeBudget is the diff work one batch may spend; the kind's merge gets coarser once it is gone.
	mergeBudget = 4_000_000

	// maxRewriteBytes bounds the stored data one batch may merge into or rewrite again. The first plain write of a record is
	// free, so a seed, an import or a restore, which write each record once, never reaches it.
	maxRewriteBytes = 10 << 20

	// followBytes is how much stored text one batch may read to follow splits and joins; edits past it are applied to their own block only.
	followBytes = 512 << 10
)

type batchWork struct{ steps, bytes, follow int }

type opIDs struct {
	uid     int64
	fresh   []string
	repeats map[string]int64
	// redone counts the joins made again: they store a move, though no id.
	redone int
}

// repeated reports whether the author's op was applied before, in an earlier batch or in this one, and claims its id otherwise.
func (o *opIDs) repeated(ctx context.Context, tx *sql.Tx, pageID, id string) (bool, error) {
	if id == "" || o.uid == 0 {
		return false, nil
	}
	for _, f := range o.fresh {
		if f == id {
			return true, nil
		}
	}
	seq, ok, err := appliedSeq(ctx, tx, pageID, o.uid, id)
	if ok {
		if o.repeats == nil {
			o.repeats = map[string]int64{}
		}
		o.repeats[id] = seq
	}
	return ok, err
}

func (o *opIDs) applied(id string) {
	if id != "" && o.uid != 0 {
		o.fresh = append(o.fresh, id)
	}
}

func opIDKey(pageID string, uid int64) string { return strconv.FormatInt(uid, 10) + "/" + pageID }

func (s *Store) saveOpIDs(ctx context.Context, tx *sql.Tx, pageID string, o opIDs, seq int64, now time.Time) error {
	if s.opIDs.Spent(opIDKey(pageID, o.uid)) {
		return nil
	}
	for _, id := range o.fresh {
		if _, err := tx.ExecContext(ctx, `INSERT INTO live_op_ids (page_id, user_id, op_id, seq, applied_at) VALUES (?, ?, ?, ?, ?)`,
			pageID, o.uid, id, seq, now.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// countOpIDs is called once the batch is committed, so a refused one costs its author nothing.
func (s *Store) countOpIDs(pageID string, o opIDs) {
	for range len(o.fresh) + o.redone {
		s.opIDs.Allow(opIDKey(pageID, o.uid))
	}
}

func appliedSeq(ctx context.Context, q draftQuerier, pageID string, uid int64, id string) (seq int64, ok bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT seq FROM live_op_ids WHERE page_id = ? AND user_id = ? AND op_id = ?`, pageID, uid, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return seq, err == nil, err
}

// appliedOf returns which of the user's own op ids in list, separated by commas, the page has applied.
func appliedOf(ctx context.Context, q draftQuerier, pageID string, uid int64, list string) ([]string, error) {
	var out []string
	for i, id := range strings.Split(list, ",") {
		if i >= MaxOps || !ValidID(id) {
			break
		}
		_, ok, err := appliedSeq(ctx, q, pageID, uid, id)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, id)
		}
	}
	return out, nil
}

// PurgeOpIDs forgets op ids applied before olderThan, and the splits and joins that old.
func (s *Store) PurgeOpIDs(ctx context.Context, olderThan time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM live_op_ids WHERE applied_at < ?`, olderThan.Unix())
	if err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM live_moves WHERE moved_at < ?`, olderThan.Unix()); err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// withoutMerge drops what only the app's own runtime may send, so an op from a page with its author's script is a plain write.
func withoutMerge(ops []Op) []Op {
	out := slices.Clone(ops)
	for i := range out {
		if out[i].OpID, out[i].Seen = "", nil; !out[i].moves() {
			out[i].Base = nil
		}
	}
	return out
}

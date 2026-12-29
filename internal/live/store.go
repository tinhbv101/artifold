// Package live keeps per-page realtime records with field-level last-write-wins.
package live

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

type Store struct {
	db    *sql.DB
	now   func() time.Time
	colls map[string][]string
	opIDs *ratelimit.Limiter
}

func NewStore(db *sql.DB, now func() time.Time) *Store {
	return &Store{db: db, now: now, colls: map[string][]string{}, opIDs: ratelimit.New(opIDsPerDay, 24*time.Hour, now)}
}

type key struct{ coll, id string }

// row is a record's state while a batch is being applied.
type row struct {
	data     json.RawMessage // nil when missing or deleted
	dbSeq    int64
	orig     json.RawMessage
	origLen  int
	origLive bool
	existed  bool
	live     bool
	changed  bool
	into     string // the record a join of this batch moved its text to
}

func claim(ctx context.Context, tx *sql.Tx, pageID, kind string) (seq, size, records int64, err error) {
	return claimAs(ctx, tx, pageID, kind, kind)
}

// claimAs is claim for a page whose latest version is of the kind shown, which is empty for a plain page.
func claimAs(ctx context.Context, tx *sql.Tx, pageID, kind, shown string) (seq, size, records int64, err error) {
	var current string
	var stored sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT p.live_kind, s.kind, COALESCE(s.seq, 0), COALESCE(s.bytes, 0), COALESCE(s.records, 0)
		FROM pages p LEFT JOIN live_stores s ON s.page_id = p.id WHERE p.id = ?`, pageID).Scan(&current, &stored, &seq, &size, &records)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, pages.ErrNotFound
	}
	if err == nil && (kind == "" || current != shown || stored.Valid && stored.String != kind) {
		err = &NotLiveError{Kind: current}
	}
	return seq, size, records, err
}

func (s *Store) serves(kind, coll string) bool {
	colls := s.colls[kind]
	return colls == nil || slices.Contains(colls, coll)
}

// Apply validates and applies ops atomically as one batch with one new page seq.
func (s *Store) Apply(ctx context.Context, pageID, kind string, by Author, ops []Op, v Validator, lim Limits) (Result, error) {
	return s.apply(ctx, pageID, by, ops, Kind{Name: kind, Validate: v, Limits: lim}, MaxOps)
}

// Seq returns the page seq; 0 means nothing was ever written.
func (s *Store) Seq(ctx context.Context, pageID string) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT seq FROM live_stores WHERE page_id = ?`, pageID).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq, err
}

// apply is Apply under all of k's rules with a caller-chosen op cap, so a seed can land as one batch.
func (s *Store) apply(ctx context.Context, pageID string, by Author, ops []Op, k Kind, maxOps int) (Result, error) {
	if len(ops) == 0 {
		return Result{}, &RefusedError{Reason: "không có thao tác"}
	}
	if len(ops) > maxOps {
		return Result{}, limitErr("tối đa %d thao tác mỗi lần", maxOps)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	res, ids, err := s.applyIn(ctx, tx, pageID, by, ops, k, k.Name)
	if err != nil {
		return Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	s.countOpIDs(pageID, ids)
	return res, nil
}

func (s *Store) applyIn(ctx context.Context, tx *sql.Tx, pageID string, by Author, ops []Op, k Kind, shown string) (Result, opIDs, error) {
	seq, size, records, err := claimAs(ctx, tx, pageID, k.Name, shown)
	if err != nil {
		return Result{}, opIDs{}, err
	}

	locked, err := lockedFor(ctx, tx, pageID, by)
	if err != nil {
		return Result{}, opIDs{}, err
	}

	now := s.now()
	res := Result{Applied: []Record{}, Skipped: []string{}}
	b := &batch{k: k, by: by, locked: locked && by.ID != 0, now: now, seq: seq, rows: map[key]*row{}, work: batchWork{steps: mergeBudget, follow: followBytes}, src: &storedPage{ctx, tx, pageID}}
	ids := opIDs{uid: by.ID}
	var carried []Op
	for _, o := range ops {
		if err := checkOpShape(o); err != nil {
			return Result{}, opIDs{}, err
		}
		if k.Colls != nil && !slices.Contains(k.Colls, o.Coll) {
			return Result{}, opIDs{}, refuse(o.Names(), "loại trang này không có nhóm dữ liệu đó")
		}
		if again, err := ids.repeated(ctx, tx, pageID, o.OpID); err != nil {
			return Result{}, opIDs{}, err
		} else if again {
			continue
		}
		if locked && !k.allowedLocked(by, o) {
			return Result{}, opIDs{}, errLocked()
		}
		if o.IfSeq != nil {
			if r, err := b.row(key{o.Coll, o.ID}); err != nil {
				return Result{}, opIDs{}, err
			} else if r.dbSeq > *o.IfSeq {
				return Result{}, opIDs{}, &ConflictError{ID: o.ID}
			}
		}
		done, err := b.run(o)
		if err != nil {
			return Result{}, opIDs{}, err
		}
		if !done {
			res.skip(o)
			continue
		}
		ids.applied(o.OpID)
		carried = append(carried, o)
	}
	rows, order := b.rows, b.order
	for _, m := range b.moves {
		if m.Done {
			ids.redone++
		}
	}
	res.Repeated, res.OpIDs, res.Unfollowed = ids.repeats, ids.fresh, b.lost
	logs := !s.opIDs.Spent(opIDKey(pageID, by.ID))
	if len(order) == 0 {
		res.Seq = seq
		if len(ids.fresh) == 0 && len(b.moves) == 0 {
			return res, ids, nil
		}
		if logs {
			if err := b.saveMoves(seq); err != nil {
				return Result{}, opIDs{}, err
			}
		}
		if err := s.saveOpIDs(ctx, tx, pageID, ids, seq, now); err != nil {
			return Result{}, opIDs{}, err
		}
		return res, ids, nil
	}

	// Check page limits before any INSERT, so an oversized batch costs no writes.
	for _, rk := range order {
		r := rows[rk]
		if r.origLive {
			records--
			size -= int64(r.origLen)
		}
		if r.live {
			records++
			size += int64(len(r.data))
		}
	}
	if records > int64(k.MaxRecords) {
		return Result{}, opIDs{}, recordCapError{limitErr("tối đa %d phần tử mỗi trang", k.MaxRecords)}
	}
	if size > int64(k.MaxBytes) {
		return Result{}, opIDs{}, limitErr("tối đa %d MB mỗi trang", k.MaxBytes>>20)
	}

	seq++
	if k.Index != nil {
		changed := make([]Record, len(order))
		for i, rk := range order {
			changed[i] = Record{Coll: rk.coll, ID: rk.id, Data: rows[rk].data, Seq: seq, Deleted: !rows[rk].live}
		}
		if res.Assigned, err = k.Index(ctx, tx, IndexBatch{PageID: pageID, By: by, Now: now, Ops: carried, Changed: changed}); err != nil {
			return Result{}, opIDs{}, err
		}
	}
	for _, rk := range order {
		r := rows[rk]
		var data any // NULL for tombstones
		if r.live {
			data = string(r.data)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO live_records (page_id, coll, id, data, seq, updated_by, updated_at, deleted)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(page_id, coll, id) DO UPDATE SET data = excluded.data, seq = excluded.seq,
				updated_by = excluded.updated_by, updated_at = excluded.updated_at, deleted = excluded.deleted`,
			pageID, rk.coll, rk.id, data, seq, by.ID, now.Unix(), !r.live); err != nil {
			return Result{}, opIDs{}, err
		}
		rec := Record{Coll: rk.coll, ID: rk.id, Data: r.data, Seq: seq, Deleted: !r.live}
		res.Applied = append(res.Applied, rec)
		w := Written{rk.coll, r.orig, r.data, r.existed}
		res.reveals = res.reveals || k.Reveals != nil && k.Reveals(w)
		if k.Beside != nil {
			res.beside = append(res.beside, k.Beside(w)...)
		}
		if r.live && !r.existed {
			res.Created = append(res.Created, rec)
		}
	}
	if err := s.saveOpIDs(ctx, tx, pageID, ids, seq, now); err != nil {
		return Result{}, opIDs{}, err
	}
	if logs {
		if err := b.saveMoves(seq); err != nil {
			return Result{}, opIDs{}, err
		}
	}
	res.Moves = b.told(logs)
	if k.Check != nil {
		if err := runCheck(ctx, tx, pageID, ops, k.Check); err != nil {
			return Result{}, opIDs{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_stores (page_id, seq, bytes, records, kind) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(page_id) DO UPDATE SET seq = excluded.seq, bytes = excluded.bytes, records = excluded.records`,
		pageID, seq, size, records, k.Name); err != nil {
		return Result{}, opIDs{}, err
	}
	res.Seq = seq
	return res, ids, nil
}

// runCheck runs after the batch's INSERTs, so reads through tx see the merged result.
func runCheck(ctx context.Context, tx *sql.Tx, pageID string, ops []Op, check Checker) error {
	var readErr error
	read := func(coll string) ([]Record, error) {
		recs, err := readColl(ctx, tx, pageID, coll)
		if err != nil {
			readErr = err
		}
		return recs, err
	}
	err := check(read, ops)
	var refused *RefusedError
	if readErr != nil {
		return readErr
	}
	if err == nil || errors.Is(err, ErrLimit) || errors.As(err, &refused) {
		return err
	}
	return &RefusedError{Reason: err.Error()}
}

func readColl(ctx context.Context, tx *sql.Tx, pageID, coll string) ([]Record, error) {
	rs, err := tx.QueryContext(ctx, `SELECT id, data, seq FROM live_records WHERE page_id = ? AND coll = ? AND deleted = 0`, pageID, coll)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []Record{}
	for rs.Next() {
		r := Record{Coll: coll}
		var data string
		if err := rs.Scan(&r.ID, &data, &r.Seq); err != nil {
			return nil, err
		}
		r.Data = json.RawMessage(data)
		out = append(out, r)
	}
	return out, rs.Err()
}

func loadRow(ctx context.Context, tx *sql.Tx, pageID string, k key) (*row, error) {
	var data sql.NullString
	var deleted bool
	r := &row{}
	err := tx.QueryRowContext(ctx, `SELECT data, seq, deleted FROM live_records WHERE page_id = ? AND coll = ? AND id = ?`,
		pageID, k.coll, k.id).Scan(&data, &r.dbSeq, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	r.existed = true
	if !deleted && data.Valid {
		r.data, r.origLen, r.origLive, r.live = json.RawMessage(data.String), len(data.String), true, true
		r.orig = r.data
	}
	return r, nil
}

// leftover is what a delete with a base must keep: the text that reached the record after the deleter last saw it, or nil.
func leftover(r *row, o Op, k Kind, budget *int) (map[string]json.RawMessage, error) {
	obj, ok := parseObject(r.data)
	if !ok || len(o.Base) == 0 {
		return nil, nil
	}
	kept, some := map[string]json.RawMessage{}, false
	for f, base := range o.Base {
		m, err := k.Merge(f, base, nil, obj[f], budget)
		if err != nil {
			return nil, err
		}
		kept[f] = m
		some = some || string(m) != "[]"
	}
	if !some {
		return nil, nil
	}
	return kept, nil
}

func applyOp(r *row, o Op, k Kind, by Author, now time.Time, work *batchWork) error {
	if o.Base != nil && k.Merge == nil {
		return refuse(o.ID, "loại trang này không gộp thay đổi")
	}
	if o.Base != nil || r.changed {
		if work.bytes += len(r.data); work.bytes > maxRewriteBytes {
			return refuse(o.ID, "quá nhiều thay đổi trong một lần gửi")
		}
	}
	budget := &work.steps
	if o.Op == "delete" {
		kept, err := leftover(r, o, k, budget)
		if err != nil {
			return refuse(o.ID, err.Error())
		}
		if kept != nil {
			o.Op, o.Fields, o.Base = "patch", kept, nil
		}
	}
	if o.Op == "delete" {
		if k.Stamp != nil {
			// A corrupt record reads as nil so the system can still remove it.
			old, _ := parseObject(r.data)
			if _, err := k.Stamp(by, o, old, nil, now); err != nil {
				return refuse(o.ID, err.Error())
			}
		}
		r.data, r.live = nil, false
		return nil
	}
	var old map[string]json.RawMessage
	if (r.live && k.Stamp != nil) || o.Op == "patch" {
		m, ok := parseObject(r.data)
		if !ok {
			return refuse(o.ID, "dữ liệu hiện tại bị hỏng")
		}
		old = m
	}
	var obj map[string]json.RawMessage
	if o.Op == "set" {
		m, ok := parseObject(o.Data)
		if !ok {
			return refuse(o.ID, "dữ liệu phải là một đối tượng JSON")
		}
		if obj = m; r.live && o.Base != nil {
			if obj, ok = parseObject(r.data); !ok {
				return refuse(o.ID, "dữ liệu hiện tại bị hỏng")
			}
			for f := range o.Base {
				back, err := k.Merge(f, json.RawMessage("null"), m[f], obj[f], budget)
				if err != nil {
					return refuse(o.ID, err.Error())
				}
				obj[f] = back
			}
		}
	} else {
		obj = old
		if k.Stamp != nil {
			obj = maps.Clone(old) // Stamp compares against the unmerged record
		}
		for f, val := range o.Fields {
			if base, ok := o.Base[f]; ok {
				m, err := k.Merge(f, base, val, old[f], budget)
				if err != nil {
					return refuse(o.ID, err.Error())
				}
				val = m
			}
			if isNull(val) {
				delete(obj, f)
			} else {
				obj[f] = val
			}
		}
	}
	if k.Stamp != nil {
		m, err := k.Stamp(by, o, old, obj, now)
		if err != nil {
			return refuse(o.ID, err.Error())
		}
		if m == nil {
			return refuse(o.ID, "dữ liệu không hợp lệ")
		}
		obj = m
	}
	if k.Validate != nil {
		if err := k.Validate(o.Coll, o.ID, obj); err != nil {
			return refuse(o.ID, err.Error())
		}
	}
	b, err := marshal(obj)
	if err != nil {
		return refuse(o.ID, "dữ liệu không hợp lệ")
	}
	maxRec := cmp.Or(k.MaxRecordBytes, MaxRecordBytes)
	if len(b) > maxRec {
		return limitErr("phần tử %s vượt %d KB", o.ID, maxRec>>10)
	}
	r.data, r.live = b, true
	return nil
}

func (s *Store) naming(ctx context.Context, kind, coll, id string) ([]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.data FROM pages p JOIN live_records r ON r.page_id = p.id
		WHERE p.live_kind = ? AND r.coll = ? AND r.deleted = 0 AND instr(r.data, ?) > 0`, kind, coll, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []json.RawMessage
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		out = append(out, data)
	}
	return out, rows.Err()
}

// collection returns a collection's live records.
func (s *Store) collection(ctx context.Context, pageID, coll string) ([]Record, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return readColl(ctx, tx, pageID, coll)
}

// Snapshot returns the page seq and every live record its kind defines; a page that is no longer of its data's kind has none.
func (s *Store) Snapshot(ctx context.Context, pageID string) (int64, []Record, error) {
	seq, _, recs, err := s.query(ctx, pageID, `SELECT coll, id, data, seq, deleted, updated_at FROM live_records
		WHERE page_id = ? AND deleted = 0 ORDER BY seq, coll, id`, pageID)
	return seq, recs, err
}

// SnapshotWith is Snapshot without the records of coll that do not contain text.
func (s *Store) SnapshotWith(ctx context.Context, pageID, coll, text string) ([]Record, error) {
	_, _, recs, err := s.query(ctx, pageID, `SELECT coll, id, data, seq, deleted, updated_at FROM live_records
		WHERE page_id = ? AND deleted = 0 AND (coll <> ? OR instr(data, ?) > 0) ORDER BY seq, coll, id`, pageID, coll, text)
	return recs, err
}

// Since returns every record changed after seq `after`, tombstones included, or ErrStale if some were purged.
func (s *Store) Since(ctx context.Context, pageID string, after int64) (int64, []Record, error) {
	seq, purged, recs, err := s.query(ctx, pageID, `SELECT coll, id, data, seq, deleted, updated_at FROM live_records
		WHERE page_id = ? AND seq > ? ORDER BY seq, coll, id`, pageID, after)
	if err == nil && after < purged {
		return 0, nil, ErrStale
	}
	return seq, recs, err
}

func (s *Store) query(ctx context.Context, pageID, q string, args ...any) (seq, purged int64, out []Record, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, nil, err
	}
	defer tx.Rollback()
	var kind string
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT s.seq, s.purged_seq, s.kind, s.kind <> '' AND s.kind = p.live_kind FROM live_stores s JOIN pages p ON p.id = s.page_id
		WHERE s.page_id = ?`, pageID).Scan(&seq, &purged, &kind, &current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil, err
	}
	if !current {
		return seq, purged, []Record{}, nil
	}
	rs, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return 0, 0, nil, err
	}
	defer rs.Close()
	out = []Record{}
	for rs.Next() {
		var r Record
		var data sql.NullString
		if err := rs.Scan(&r.Coll, &r.ID, &data, &r.Seq, &r.Deleted, &r.Updated); err != nil {
			return 0, 0, nil, err
		}
		if !s.serves(kind, r.Coll) {
			continue
		}
		if data.Valid {
			r.Data = json.RawMessage(data.String)
		}
		out = append(out, r)
	}
	return seq, purged, out, rs.Err()
}

// PurgeTombstones drops tombstones last touched before olderThan and raises each page's purged_seq.
func (s *Store) PurgeTombstones(ctx context.Context, olderThan time.Time) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	cut := olderThan.Unix()
	if _, err := tx.ExecContext(ctx, `UPDATE live_stores SET purged_seq = max(purged_seq,
			(SELECT max(seq) FROM live_records r WHERE r.page_id = live_stores.page_id AND r.deleted = 1 AND r.updated_at < ?))
		WHERE page_id IN (SELECT page_id FROM live_records WHERE deleted = 1 AND updated_at < ?)`, cut, cut); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM live_records WHERE deleted = 1 AND updated_at < ?`, cut)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

// marshal skips HTML escaping so stored bytes (and size limits) match the client's JSON.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"teampages/internal/pages"
)

// DraftTTL is how long a draft nobody opens or edits is kept.
const DraftTTL = 30 * 24 * time.Hour

const draftStartsPerSecond = 2

// ErrNoDraft means the caller has no draft of the page.
var ErrNoDraft = errors.New("bạn chưa có bản nháp của tài liệu này")

// Draft is one editor's private copy of a page's draft collection.
type Draft struct {
	Seq     int64     `json:"seq"`
	BaseSeq int64     `json:"base_seq"`
	Records []Record  `json:"records"`
	Created time.Time `json:"created"`
	Used    time.Time `json:"used"`
	base    []Record
}

// DraftConflictError lists the records a publish cannot merge without a pick.
type DraftConflictError struct{ Conflicts []DraftConflict }

func (e *DraftConflictError) Error() string {
	return "bản nháp và tài liệu cùng sửa một số khối — hãy chọn bản giữ lại cho từng khối"
}

func (s *Server) draftPage(ctx context.Context, uid int64, pageID string) (pages.Page, Kind, error) {
	p, err := s.pages.Access(ctx, uid, pageID)
	if err != nil {
		return p, Kind{}, err
	}
	k, ok := s.kinds[p.LiveKind]
	switch {
	case !ok || k.Draft == nil:
		return p, Kind{}, &NotLiveError{Kind: k.Name}
	case p.MyRole < pages.RoleEdit || p.DeletedAt != nil:
		return p, Kind{}, pages.ErrForbidden
	}
	return p, k, nil
}

// DraftStart returns the editor's draft of the page, copying the live records into a new one when there is none.
func (s *Server) DraftStart(ctx context.Context, uid int64, pageID string) (Draft, error) {
	p, k, err := s.draftPage(ctx, uid, pageID)
	if err != nil {
		return Draft{}, err
	}
	if !s.allow(rateKey{uid, "\x00draft-start", false}, draftStartsPerSecond) {
		return Draft{}, ErrRate
	}
	if d, err := s.store.draft(ctx, pageID, uid, s.now()); !errors.Is(err, ErrNoDraft) {
		return d, err
	}
	if err := s.quota(ctx, pageID, Author{ID: uid}, []Op{{Op: "set"}}); err != nil {
		return Draft{}, err
	}
	if err := s.SeedIfEmpty(ctx, k, pageID, p.CurrentVersion); err != nil {
		return Draft{}, err
	}
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		return Draft{}, err
	}
	base := []Record{}
	for _, r := range recs {
		if r.Coll == k.Draft.Coll {
			c := k.Draft.Clean(r)
			c.Seq = 0
			base = append(base, c)
		}
	}
	raw, err := json.Marshal(base)
	if err != nil {
		return Draft{}, err
	}
	now := s.now().Unix()
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback()
	if _, _, _, err := claim(ctx, tx, pageID, k.Name); err != nil {
		return Draft{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_stores (page_id, seq, bytes, records, kind) VALUES (?, 0, 0, 0, ?) ON CONFLICT(page_id) DO NOTHING`, pageID, k.Name); err != nil {
		return Draft{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_drafts (page_id, user_id, base_seq, base, records, created_at, used_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(page_id, user_id) DO NOTHING`, pageID, uid, seq, raw, raw, now, now); err != nil {
		return Draft{}, err
	}
	if err := tx.Commit(); err != nil {
		return Draft{}, err
	}
	return s.store.draft(ctx, pageID, uid, s.now())
}

// DraftRead returns the caller's own draft and marks it used.
func (s *Server) DraftRead(ctx context.Context, uid int64, pageID string) (Draft, error) {
	if _, _, err := s.draftPage(ctx, uid, pageID); err != nil {
		return Draft{}, err
	}
	return s.store.draft(ctx, pageID, uid, s.now())
}

// HasDraft reports whether the user keeps a draft of the page.
func (s *Server) HasDraft(ctx context.Context, uid int64, pageID string) bool {
	var one int
	return s.store.db.QueryRowContext(ctx, `SELECT 1 FROM live_drafts WHERE page_id = ? AND user_id = ?`, pageID, uid).Scan(&one) == nil
}

// DraftWrite applies ops to the caller's draft under the kind's rules and returns the draft's new seq and the skipped ids.
func (s *Server) DraftWrite(ctx context.Context, uid int64, pageID string, ops []Op) (int64, []string, error) {
	_, k, err := s.draftPage(ctx, uid, pageID)
	if err != nil {
		return 0, nil, err
	}
	switch {
	case len(ops) == 0:
		return 0, nil, &RefusedError{Reason: "không có thao tác"}
	case len(ops) > MaxOps:
		return 0, nil, limitErr("tối đa %d thao tác mỗi lần", MaxOps)
	case !s.allow(rateKey{uid, "\x00draft:" + pageID, false}, batchesPerSecond):
		return 0, nil, ErrRate
	}
	return s.applyDraft(ctx, uid, pageID, k, ops)
}

// DraftUpdate runs fn on the caller's draft records and applies its ops to the draft, like Update does for the page.
func (s *Server) DraftUpdate(ctx context.Context, uid int64, pageID string, fn func(recs []Record) ([]Op, error)) (int64, error) {
	_, k, err := s.draftPage(ctx, uid, pageID)
	if err != nil {
		return 0, err
	}
	if !s.allow(rateKey{uid, "\x00draft:" + pageID, false}, batchesPerSecond) {
		return 0, ErrRate
	}
	d, err := s.store.draft(ctx, pageID, uid, s.now())
	if err != nil {
		return 0, err
	}
	ops, err := fn(d.Records)
	if err != nil || len(ops) == 0 {
		return d.Seq, err
	}
	if len(ops) > 2*k.MaxRecords+1 {
		return 0, limitErr("tối đa %d thao tác mỗi lần", 2*k.MaxRecords+1)
	}
	seq, _, err := s.applyDraft(ctx, uid, pageID, k, ops)
	return seq, err
}

func (s *Server) applyDraft(ctx context.Context, uid int64, pageID string, k Kind, ops []Op) (int64, []string, error) {
	a, err := s.author(ctx, uid)
	if err != nil {
		return 0, nil, err
	}
	if err := s.guard(ctx, pageID, k, a, ops); err != nil {
		return 0, nil, err
	}
	if err := s.quota(ctx, pageID, a, ops); err != nil {
		return 0, nil, err
	}
	return s.store.writeDraft(ctx, pageID, a, ops, k, s.now())
}

// DraftPublish merges the caller's draft into the page as one batch after a history snapshot, then drops the draft.
// It returns the page seq and the records whose pending suggestions the merge dropped.
func (s *Server) DraftPublish(ctx context.Context, uid int64, pageID string, picks map[string]DraftPick) (int64, []string, error) {
	_, k, err := s.draftPage(ctx, uid, pageID)
	if err != nil {
		return 0, nil, err
	}
	if !s.allow(rateKey{uid, pageID, false}, batchesPerSecond) {
		return 0, nil, ErrRate
	}
	d, err := s.store.draft(ctx, pageID, uid, s.now())
	if err != nil {
		return 0, nil, err
	}
	a, err := s.author(ctx, uid)
	if err != nil {
		return 0, nil, err
	}
	merge := func(recs []Record) (DraftMerge, error) {
		var theirs []Record
		for _, r := range recs {
			if r.Coll == k.Draft.Coll {
				theirs = append(theirs, r)
			}
		}
		m, err := k.Draft.Merge(d.base, d.Records, theirs, picks)
		if err == nil && len(m.Conflicts) > 0 {
			err = &DraftConflictError{Conflicts: m.Conflicts}
		}
		return m, err
	}
	_, cur, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		return 0, nil, err
	}
	if _, err := merge(cur); err != nil {
		return 0, nil, err
	}
	if err := s.takeSnapshot(ctx, pageID, k, "draft"); err != nil {
		return 0, nil, err
	}
	var dropped []string
	seq, err := s.edit(ctx, pageID, k, a, 2*k.MaxRecords+1, func(_ int64, recs []Record) ([]Op, error) {
		m, err := merge(recs)
		if err != nil {
			return nil, err
		}
		dropped = m.Dropped
		return m.Ops, s.guard(ctx, pageID, k, a, m.Ops)
	})
	if err != nil {
		return 0, nil, err
	}
	if _, err := s.store.db.ExecContext(ctx, `DELETE FROM live_drafts WHERE page_id = ? AND user_id = ?`, pageID, uid); err != nil {
		return seq, dropped, err
	}
	s.audit(ctx, uid, "draft_publish", pageID, map[string]any{"seq": seq})
	return seq, dropped, nil
}

// DraftDiscard deletes the caller's own draft of the page, if any.
func (s *Server) DraftDiscard(ctx context.Context, uid int64, pageID string) error {
	_, err := s.store.db.ExecContext(ctx, `DELETE FROM live_drafts WHERE page_id = ? AND user_id = ?`, pageID, uid)
	return err
}

// PurgeDrafts deletes drafts last used before olderThan.
func (s *Store) PurgeDrafts(ctx context.Context, olderThan time.Time) (int, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM live_drafts WHERE used_at < ?`, olderThan.Unix())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

type draftQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func loadDraft(ctx context.Context, q draftQuerier, pageID string, uid int64, now time.Time) (Draft, error) {
	var d Draft
	var base, recs string
	var created, used int64
	err := q.QueryRowContext(ctx, `SELECT seq, base_seq, base, records, created_at, used_at FROM live_drafts WHERE page_id = ? AND user_id = ?`,
		pageID, uid).Scan(&d.Seq, &d.BaseSeq, &base, &recs, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, ErrNoDraft
	}
	if err != nil {
		return Draft{}, err
	}
	if err := errors.Join(json.Unmarshal([]byte(base), &d.base), json.Unmarshal([]byte(recs), &d.Records)); err != nil {
		return Draft{}, err
	}
	if _, err := q.ExecContext(ctx, `UPDATE live_drafts SET used_at = ? WHERE page_id = ? AND user_id = ?`, now.Unix(), pageID, uid); err != nil {
		return Draft{}, err
	}
	d.Created, d.Used = time.Unix(created, 0).UTC(), now.UTC()
	return d, nil
}

func (s *Store) draft(ctx context.Context, pageID string, uid int64, now time.Time) (Draft, error) {
	return loadDraft(ctx, s.db, pageID, uid, now)
}

func (s *Store) writeDraft(ctx context.Context, pageID string, a Author, ops []Op, k Kind, now time.Time) (int64, []string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	if _, _, _, err := claim(ctx, tx, pageID, k.Name); err != nil {
		return 0, nil, err
	}
	d, err := loadDraft(ctx, tx, pageID, a.ID, now)
	if err != nil {
		return 0, nil, err
	}
	rows := map[string]*row{}
	var order []string
	for _, r := range d.Records {
		rows[r.ID] = &row{data: r.Data, existed: true, live: true}
		order = append(order, r.ID)
	}
	skipped := []string{}
	for _, o := range ops {
		if err := checkOpShape(o); err != nil {
			return 0, nil, err
		}
		if o.Coll != k.Draft.Coll {
			return 0, nil, refuse(o.ID, "bản nháp chỉ chứa nội dung tài liệu")
		}
		r, ok := rows[o.ID]
		if !ok {
			r = &row{}
			rows[o.ID] = r
			order = append(order, o.ID)
		}
		if o.Op != "set" && !r.live {
			skipped = append(skipped, o.ID)
			continue
		}
		if err := applyOp(r, o, k, a, now); err != nil {
			return 0, nil, err
		}
		if obj, ok := parseObject(r.data); r.live && ok && k.Draft.Check != nil {
			if err := k.Draft.Check(obj); err != nil {
				return 0, nil, refuse(o.ID, err.Error())
			}
		}
	}
	out := []Record{}
	size := 0
	for _, id := range order {
		if r := rows[id]; r.live {
			out = append(out, Record{Coll: k.Draft.Coll, ID: id, Data: r.data})
			size += len(r.data)
		}
	}
	if len(out) > k.MaxRecords {
		return 0, nil, limitErr("tối đa %d phần tử mỗi trang", k.MaxRecords)
	}
	if size > k.MaxBytes {
		return 0, nil, limitErr("tối đa %d MB mỗi trang", k.MaxBytes>>20)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return 0, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE live_drafts SET records = ?, seq = seq + 1 WHERE page_id = ? AND user_id = ?`, raw, pageID, a.ID); err != nil {
		return 0, nil, err
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return d.Seq + 1, skipped, nil
}

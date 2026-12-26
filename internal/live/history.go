package live

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"teampages/internal/pages"
)

const (
	SnapshotEvery    = 10 * time.Minute
	BigBatch         = 20
	KeepSnapshots    = 50
	KeepDaily        = 20
	BatchGap         = 2 * time.Minute
	checkpointGap    = 30 * time.Second
	restoreGap       = 30 * time.Second
	previewPerSecond = 2
	maxSnapshotSlack = 1 << 20
)

var historyZone = time.FixedZone("ICT", 7*3600)

type Snapshot struct {
	ID       int64     `json:"id"`
	Seq      int64     `json:"seq"`
	AuthorID int64     `json:"author_id"`
	Author   string    `json:"author"`
	Reason   string    `json:"reason"`
	Records  int       `json:"records"`
	Bytes    int       `json:"bytes"`
	At       time.Time `json:"at"`
}

type history struct {
	mu         sync.Mutex
	last       map[string]time.Time
	running    map[string]chan struct{}
	checkpoint map[checkpointKey]time.Time
	restore    map[checkpointKey]time.Time
}

type checkpointKey struct {
	uid  int64
	page string
}

type apiWriteKey struct{}

func apiWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, apiWriteKey{}, true)
}

func (s *Server) beforeCommit(ctx context.Context, pageID string, k Kind, a Author, ops []Op) {
	if a.ID == 0 || !slices.ContainsFunc(ops, func(o Op) bool { return !slices.Contains(k.Private, o.Coll) }) {
		return
	}
	done, claimed := s.claimSnapshot(pageID)
	if !claimed {
		return
	}
	defer s.releaseSnapshot(pageID, done)
	last, ok := s.lastSnapshot(ctx, pageID)
	since := s.now().Sub(last)
	reason := "auto"
	switch {
	case len(ops) > BigBatch && ctx.Value(apiWriteKey{}) != nil && (!ok || since >= BatchGap):
		reason = "batch"
	case ok && since < SnapshotEvery:
		return
	}
	if err := s.snapshotNow(ctx, pageID, k, reason); err != nil {
		log.Printf("live snapshot %s: %v", pageID, err)
	}
}

func (s *Server) claimSnapshot(pageID string) (chan struct{}, bool) {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	if done, ok := s.hist.running[pageID]; ok {
		return done, false
	}
	if s.hist.running == nil {
		s.hist.running = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	s.hist.running[pageID] = done
	return done, true
}

func (s *Server) releaseSnapshot(pageID string, done chan struct{}) {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	delete(s.hist.running, pageID)
	close(done)
}

func (s *Server) forgetGap(m *map[checkpointKey]time.Time, key checkpointKey) {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	delete(*m, key)
}

func (s *Server) gapPassed(m *map[checkpointKey]time.Time, key checkpointKey, gap time.Duration) bool {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	now := s.now()
	if last, ok := (*m)[key]; ok && now.Sub(last) < gap {
		return false
	}
	if *m == nil || len(*m) > 1000 {
		*m = map[checkpointKey]time.Time{}
	}
	(*m)[key] = now
	return true
}

func (s *Server) AllowPreview(uid int64) bool {
	return s.allow(rateKey{uid, "\x00preview", false}, previewPerSecond)
}

func (s *Server) lastSnapshot(ctx context.Context, pageID string) (time.Time, bool) {
	s.hist.mu.Lock()
	t, ok := s.hist.last[pageID]
	s.hist.mu.Unlock()
	if ok {
		return t, true
	}
	var at sql.NullInt64
	if err := s.store.db.QueryRowContext(ctx, `SELECT max(created_at) FROM live_snapshots WHERE page_id = ?`, pageID).Scan(&at); err != nil || !at.Valid {
		return time.Time{}, false
	}
	s.markSnapshot(pageID, time.Unix(at.Int64, 0))
	return time.Unix(at.Int64, 0), true
}

func (s *Server) markSnapshot(pageID string, at time.Time) {
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	if s.hist.last == nil || len(s.hist.last) > 1000 {
		s.hist.last = map[string]time.Time{}
	}
	s.hist.last[pageID] = at
}

func (s *Server) takeSnapshot(ctx context.Context, pageID string, k Kind, reason string) error {
	for {
		done, claimed := s.claimSnapshot(pageID)
		if claimed {
			defer s.releaseSnapshot(pageID, done)
			return s.snapshotNow(ctx, pageID, k, reason)
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Server) snapshotNow(ctx context.Context, pageID string, k Kind, reason string) error {
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil || seq == 0 {
		return err
	}
	now := s.now()
	var newest sql.NullInt64
	if err := s.store.db.QueryRowContext(ctx, `SELECT seq FROM live_snapshots WHERE page_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, pageID).Scan(&newest); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if newest.Valid && newest.Int64 == seq {
		s.markSnapshot(pageID, now)
		return nil
	}
	recs = k.public(recs)
	raw, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	private, err := json.Marshal(k.Private)
	if err != nil {
		return err
	}
	var authorID int64
	if err := s.store.db.QueryRowContext(ctx, `SELECT updated_by FROM live_records WHERE page_id = ?
		AND NOT EXISTS (SELECT 1 FROM json_each(?) WHERE value = coll) ORDER BY seq DESC LIMIT 1`, pageID, string(private)).Scan(&authorID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	name := ""
	if authorID > 0 {
		if name, err = s.pages.UserName(ctx, authorID); err != nil {
			return err
		}
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, _, _, err := claim(ctx, tx, pageID, k.Name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_snapshots (page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, pageID, k.Name, seq, authorID, name, reason, len(recs), len(raw), buf.Bytes(), now.Unix()); err != nil {
		return err
	}
	if err := thinTx(ctx, tx, pageID, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.markSnapshot(pageID, now)
	return nil
}

type snapRow struct{ id, at int64 }

func thinTx(ctx context.Context, tx *sql.Tx, pageID string, now time.Time) error {
	rs, err := tx.QueryContext(ctx, `SELECT id, created_at FROM live_snapshots WHERE page_id = ?`, pageID)
	if err != nil {
		return err
	}
	var rows []snapRow
	for rs.Next() {
		var r snapRow
		if err := rs.Scan(&r.id, &r.at); err != nil {
			rs.Close()
			return err
		}
		rows = append(rows, r)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return err
	}
	for _, id := range thin(rows, now, KeepSnapshots, KeepDaily) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM live_snapshots WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func thin(rows []snapRow, now time.Time, keep, daily int) []int64 {
	sorted := slices.SortedFunc(slices.Values(rows), func(a, b snapRow) int {
		return cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(b.id, a.id))
	})
	days := map[string]bool{}
	recent, older := map[int64]bool{}, map[int64]bool{}
	for _, r := range sorted {
		at := time.Unix(r.at, 0)
		if now.Sub(at) < 24*time.Hour {
			recent[r.id] = true
		}
		days[at.In(historyZone).Format(time.DateOnly)] = days[at.In(historyZone).Format(time.DateOnly)] || recent[r.id]
	}
	for _, r := range sorted {
		day := time.Unix(r.at, 0).In(historyZone).Format(time.DateOnly)
		if recent[r.id] || days[day] || len(older) >= daily {
			continue
		}
		days[day] = true
		older[r.id] = true
	}
	room := keep - len(older)
	var drop []int64
	for _, r := range sorted {
		switch {
		case older[r.id]:
		case recent[r.id] && room > 0:
			room--
		default:
			drop = append(drop, r.id)
		}
	}
	return drop
}

func (s *Server) History(ctx context.Context, userID int64, pageID string) ([]Snapshot, error) {
	_, k, err := s.historyPage(ctx, userID, pageID)
	if err != nil {
		return nil, err
	}
	rs, err := s.store.db.QueryContext(ctx, `SELECT id, seq, author_id, author_name, reason, records, bytes, created_at
		FROM live_snapshots WHERE page_id = ? AND kind = ? ORDER BY created_at DESC, id DESC`, pageID, k.Name)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []Snapshot{}
	for rs.Next() {
		var sn Snapshot
		var at int64
		if err := rs.Scan(&sn.ID, &sn.Seq, &sn.AuthorID, &sn.Author, &sn.Reason, &sn.Records, &sn.Bytes, &at); err != nil {
			return nil, err
		}
		sn.At = time.Unix(at, 0).UTC()
		out = append(out, sn)
	}
	return out, rs.Err()
}

func (s *Server) historyPage(ctx context.Context, userID int64, pageID string) (pages.Page, Kind, error) {
	p, err := s.pages.Access(ctx, userID, pageID)
	if err != nil {
		return p, Kind{}, err
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok {
		return p, Kind{}, &NotLiveError{}
	}
	return p, k, nil
}

func (s *Server) loadSnapshot(ctx context.Context, pageID string, k Kind, id int64) (int64, []Record, error) {
	var seq int64
	var blob []byte
	err := s.store.db.QueryRowContext(ctx, `SELECT seq, data FROM live_snapshots WHERE page_id = ? AND kind = ? AND id = ?`, pageID, k.Name, id).Scan(&seq, &blob)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, pages.ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return 0, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(zr, int64(k.MaxBytes)+maxSnapshotSlack+1))
	if err != nil {
		return 0, nil, err
	}
	if len(raw) > k.MaxBytes+maxSnapshotSlack {
		return 0, nil, ErrLimit
	}
	var recs []Record
	if err := json.Unmarshal(raw, &recs); err != nil {
		return 0, nil, err
	}
	return seq, slices.DeleteFunc(recs, func(r Record) bool { return !s.store.serves(k.Name, r.Coll) }), nil
}

// Restored is the page's seq after a restore and the names of what it left alone because of answers people gave since, such as a poll with votes.
type Restored struct {
	Seq  int64
	Kept []string
}

func (s *Server) Restore(ctx context.Context, userID int64, pageID string, snapID int64) (Restored, error) {
	p, k, err := s.historyPage(ctx, userID, pageID)
	if err != nil {
		return Restored{}, err
	}
	if p.MyRole < pages.RoleEdit || p.DeletedAt != nil {
		return Restored{}, pages.ErrForbidden
	}
	if p.LockedAt != nil {
		return Restored{}, errLocked()
	}
	if !s.allow(rateKey{userID, pageID, false}, batchesPerSecond) {
		return Restored{}, ErrRate
	}
	_, target, err := s.loadSnapshot(ctx, pageID, k, snapID)
	if err != nil {
		return Restored{}, err
	}
	a, err := s.author(ctx, userID)
	if err != nil {
		return Restored{}, err
	}
	gap := checkpointKey{userID, pageID}
	if !s.gapPassed(&s.hist.restore, gap, restoreGap) {
		return Restored{}, ErrRate
	}
	out, err := s.restoreTo(ctx, pageID, k, a, target)
	if err != nil {
		s.forgetGap(&s.hist.restore, gap)
		return Restored{}, err
	}
	s.audit(ctx, userID, "history_restore", pageID, map[string]any{"snapshot": snapID})
	return out, nil
}

func (s *Server) restoreTo(ctx context.Context, pageID string, k Kind, a Author, target []Record) (out Restored, err error) {
	if err := s.takeSnapshot(ctx, pageID, k, "restore"); err != nil {
		return Restored{}, err
	}
	k.Binds, a.Restore = nil, true
	out.Seq, err = s.edit(ctx, pageID, k, a, 2*k.MaxRecords+1, func(_ int64, recs []Record) ([]Op, error) {
		ops, err := s.ownerOnlyKept(ctx, pageID, k, a, restoreOps(k, recs, target))
		if err != nil {
			return nil, err
		}
		if k.Restored != nil {
			if ops, out.Kept, err = k.Restored(ctx, s.store.db, pageID, recs, ops); err != nil {
				return nil, err
			}
		}
		return ops, s.guard(ctx, pageID, k, a, ops)
	})
	return out, err
}

// ownerOnlyKept drops the ops only the owner may make when someone else restores, so those records stay as they are.
func (s *Server) ownerOnlyKept(ctx context.Context, pageID string, k Kind, a Author, ops []Op) ([]Op, error) {
	if a.System() || k.OwnerOnly == nil || k.OwnerOnly(ops) == nil {
		return ops, nil
	}
	owner, _, err := s.pages.OwnerVersion(ctx, pageID)
	if err != nil || owner == a.ID {
		return ops, err
	}
	return slices.DeleteFunc(ops, func(o Op) bool { return k.OwnerOnly([]Op{o}) != nil }), nil
}

func restoreOps(k Kind, cur, target []Record) []Op {
	want := map[key]json.RawMessage{}
	for _, r := range k.public(target) {
		want[key{r.Coll, r.ID}] = r.Data
	}
	var ops []Op
	for _, r := range k.public(cur) {
		rk := key{r.Coll, r.ID}
		data, ok := want[rk]
		delete(want, rk)
		switch {
		case ok:
			if !bytes.Equal(data, r.Data) {
				ops = append(ops, Op{Op: "set", Coll: r.Coll, ID: r.ID, Data: data})
			}
		case slices.Contains(k.SoftDelete, r.Coll):
			if m, _ := parseObject(r.Data); string(bytes.TrimSpace(m["gone"])) != "1" {
				ops = append(ops, Op{Op: "patch", Coll: r.Coll, ID: r.ID, Fields: map[string]json.RawMessage{"gone": json.RawMessage("1")}})
			}
		default:
			ops = append(ops, Op{Op: "delete", Coll: r.Coll, ID: r.ID})
		}
	}
	for rk, data := range want {
		ops = append(ops, Op{Op: "set", Coll: rk.coll, ID: rk.id, Data: data})
	}
	slices.SortFunc(ops, func(a, b Op) int { return strings.Compare(a.Coll+"\x00"+a.ID, b.Coll+"\x00"+b.ID) })
	return ops
}

func (s *Server) checkpoint(w http.ResponseWriter, r *http.Request, rawTok string) {
	lt, a, ok := s.writer(w, r, rawTok)
	if !ok {
		return
	}
	if !a.canEdit {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "bạn chỉ có quyền xem"})
		return
	}
	if !s.gapPassed(&s.hist.checkpoint, checkpointKey{lt.UserID, lt.PageID}, checkpointGap) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "thao tác quá nhanh, hãy thử lại"})
		return
	}
	if err := s.takeSnapshot(r.Context(), lt.PageID, s.kinds[a.kind], "checkpoint"); err != nil {
		log.Printf("live checkpoint %s: %v", lt.PageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) snapshotStream(w http.ResponseWriter, r *http.Request, pageID string, uid, snapID int64) {
	ctx := r.Context()
	kind, _, status := s.authorize(ctx, pageID, uid, false)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	if !s.allow(rateKey{uid, "\x00snapshot", false}, previewPerSecond) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "thao tác quá nhanh, hãy thử lại"})
		return
	}
	seq, recs, err := s.loadSnapshot(ctx, pageID, s.kinds[kind], snapID)
	if errors.Is(err, pages.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "không tìm thấy bản lưu"})
		return
	}
	if err != nil {
		log.Printf("live snapshot %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	c := NewClient(Author{Name: publicName}, false, true)
	h := hello{Seq: seq, Snapshot: &recs, Final: true, Me: self{Name: publicName, Color: colorForClient(c.ID), Client: c.ID}}
	h.Now = s.now().UnixMilli()
	data, err := json.Marshal(h)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	s.sendEvent(w, startSSE(w), "hello", data)
}

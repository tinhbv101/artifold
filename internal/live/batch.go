package live

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxMoves is how many splits and joins since an edit was made its text is followed through; past it the edit stays where it was made.
const maxMoves = 100

// Move is one split (the end of ID went to To) or join (all of ID went to To).
type Move struct {
	Op   string `json:"op"`
	Coll string `json:"coll"`
	ID   string `json:"id"`
	To   string `json:"to"`
	Seq  int64  `json:"seq"`
	// Tab and Num are the browser tab it came from and its place among that tab's ops; Client is the tab of one author.
	Tab    string `json:"tab,omitempty"`
	Num    int64  `json:"num,omitempty"`
	Client string `json:"-"`
	// Head and Tail are the texts on both sides of the place a join put them together, as far as they tell that place from others.
	Head json.RawMessage `json:"head,omitempty"`
	Tail json.RawMessage `json:"tail,omitempty"`
	// Rest are the blocks after ID that hold more of the text a split was made in, so it belongs to To for the author. Named is the block
	// the author split or joined to, when the text was in another by then.
	Rest  []string `json:"rest,omitempty"`
	Named string   `json:"named,omitempty"`
	// Made is the page seq the author's op with a Named was made on.
	Made int64 `json:"made,omitempty"`
	// Bare marks a move no edit is led along: it carried no text, or it could not be logged.
	Bare bool `json:"bare,omitempty"`
	// Done marks a join someone else had made before. It moved nothing, but what its author wrote after it counts on it.
	Done bool `json:"done,omitempty"`
}

// Expansion is what an op does: plain ops applied together, and the move they make, if any.
type Expansion struct {
	Ops  []Op
	Move *Move
	// Unfollowed marks an op left on its own record though the text it is about may have moved on.
	Unfollowed bool
	// Skip: there was no record left to act on, though Move is kept.
	Skip bool
}

// Reader is what Kind.Expand may read of the records in the op's collection, as the batch leaves them so far.
type Reader struct {
	// Get returns a live record, or nil.
	Get func(id string) (map[string]json.RawMessage, error)
	// At returns the "at" key of every live record.
	At func() (map[string]string, error)
	// Into returns the record a join moved a deleted one into, or "".
	Into func(id string) (string, error)
	// Moves returns the splits and joins after seq, oldest first. When they are too many to follow it returns none, and whether id was
	// in one of them.
	Moves func(seq int64, id string) (moves []Move, lost bool, err error)
	// Client names the browser tab that sent the op.
	Client string
	// Budget is the merge work left for the batch, and Follow the bytes of text it may still read to follow moves.
	Budget, Follow *int
}

// batch applies one author's ops in order to records it loads as they are named.
type batch struct {
	k     Kind
	by    Author
	now   time.Time
	seq   int64
	rows  map[key]*row
	order []key // changed records, first change first
	work  batchWork
	at    map[string]map[string]string
	moves []Move
	past  map[string][]Move // the newest logged moves of each collection, one more than are followed
	lost  []string
	check func(data map[string]json.RawMessage) error
	src   *storedPage // nil: rows holds every record there is, as in a draft, and nothing is known of moves

	locked bool
}

type storedPage struct {
	ctx    context.Context
	tx     *sql.Tx
	pageID string
}

func (b *batch) row(k key) (*row, error) {
	if r, ok := b.rows[k]; ok {
		return r, nil
	}
	r := &row{}
	if b.src != nil {
		var err error
		if r, err = loadRow(b.src.ctx, b.src.tx, b.src.pageID, k); err != nil {
			return nil, err
		}
	}
	b.rows[k] = r
	return r, nil
}

// run applies one op; done is false when there is no record left for it to act on.
func (b *batch) run(o Op) (done bool, err error) {
	x := &Expansion{Ops: []Op{o}}
	if o.moves() && b.by.ViewOnly {
		return false, refuse(o.Names(), "bạn không có quyền tách hoặc nối khối")
	}
	if o.moves() || o.Settles != "" || o.Base != nil && b.k.Expand != nil && b.src != nil {
		if b.k.Expand == nil {
			return false, refuse(o.Names(), "thao tác không hợp lệ")
		}
		if x, err = b.k.Expand(b.reader(o), o); err != nil {
			return false, b.blame(o, err)
		}
	}
	if x == nil {
		return false, nil
	}
	for _, p := range x.Ops {
		rk := key{p.Coll, p.ID}
		r, err := b.row(rk)
		if err != nil {
			return false, err
		}
		if p.Op != "set" && !r.live {
			return false, nil
		}
		old, sent := r.data, r.live
		if err := applyOp(r, p, b.k, b.by, b.now, &b.work); err != nil {
			return false, b.blame(o, err)
		}
		if b.locked && sent {
			if err := lockedComment(old, r.data); err != nil {
				return false, refuse(o.Names(), err.Error())
			}
		}
		if r.into = ""; !r.changed {
			r.changed = true
			b.order = append(b.order, rk)
		}
		if err := b.applied(rk, r); err != nil {
			return false, refuse(o.Names(), err.Error())
		}
	}
	if x.Unfollowed && o.OpID != "" {
		b.lost = append(b.lost, o.OpID)
	}
	if m := x.Move; m != nil {
		m.Coll, m.Seq, m.Client = o.Coll, b.seq+1, b.client(o)
		if m.Tab, m.Num = opTab(o.OpID); m.Named != "" && o.Seen != nil {
			m.Made = *o.Seen
		}
		b.moves = append(b.moves, *m)
		if m.Op == "join" && !m.Bare && !m.Done {
			b.rows[key{o.Coll, m.ID}].into = m.To
		}
	}
	return !x.Skip, nil
}

func (b *batch) applied(rk key, r *row) error {
	if b.at[rk.coll] == nil && b.check == nil {
		return nil
	}
	obj, ok := parseObject(r.data)
	if at := b.at[rk.coll]; at != nil {
		if delete(at, rk.id); r.live {
			at[rk.id] = text(obj["at"])
		}
	}
	if r.live && ok && b.check != nil {
		return b.check(obj)
	}
	return nil
}

func text(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// blame names the op the author sent in the refusal of one of the ops it became.
func (b *batch) blame(o Op, err error) error {
	var refused *RefusedError
	if errors.As(err, &refused) {
		return refuse(o.Names(), refused.Reason)
	}
	return err
}

// opTab reads an op id "tab.number.random", the number in base 36.
func opTab(id string) (tab string, num int64) {
	tab, rest, _ := strings.Cut(id, ".")
	n, _, _ := strings.Cut(rest, ".")
	num, _ = strconv.ParseInt(n, 36, 64)
	return tab, num
}

func (b *batch) client(o Op) string {
	tab, _ := opTab(o.OpID)
	return opIDKey(tab, b.by.ID)
}

func tabOf(client string) string {
	_, tab, _ := strings.Cut(client, "/")
	return tab
}

func (b *batch) reader(o Op) Reader {
	v := Reader{Client: b.client(o), Budget: &b.work.steps, Follow: &b.work.follow}
	v.Get = func(id string) (map[string]json.RawMessage, error) {
		r, err := b.row(key{o.Coll, id})
		if err != nil || !r.live {
			return nil, err
		}
		if b.work.bytes += len(r.data); b.work.bytes > maxRewriteBytes {
			return nil, refuse(o.Names(), "quá nhiều thay đổi trong một lần gửi")
		}
		m, ok := parseObject(r.data)
		if !ok {
			return nil, refuse(o.Names(), "dữ liệu hiện tại bị hỏng")
		}
		return m, nil
	}
	v.At = func() (map[string]string, error) { return b.keys(o.Coll) }
	v.Into = func(id string) (string, error) {
		r, err := b.row(key{o.Coll, id})
		if err != nil || r.live || r.changed || b.src == nil || !r.existed {
			return r.joined(), err
		}
		return b.src.into(key{o.Coll, id}, r.dbSeq)
	}
	v.Moves = func(seq int64, id string) ([]Move, bool, error) {
		if b.src == nil {
			return nil, false, nil
		}
		past, err := b.logged(o.Coll)
		if err != nil {
			return nil, false, err
		}
		var out []Move
		for _, m := range slices.Concat(past, b.moves) {
			if m.Coll == o.Coll && m.Seq > seq && !m.Bare {
				out = append(out, m)
			}
		}
		if len(out) <= maxMoves {
			return out, false, nil
		}
		lost, err := b.src.moved(o.Coll, id, seq)
		return nil, lost, err
	}
	return v
}

func (b *batch) logged(coll string) ([]Move, error) {
	if past, ok := b.past[coll]; ok {
		return past, nil
	}
	past, err := movesAfter(b.src.ctx, b.src.tx, b.src.pageID, coll, 0)
	if err != nil {
		return nil, err
	}
	if b.past == nil {
		b.past = map[string][]Move{}
	}
	b.past[coll] = past
	return past, nil
}

func (r *row) joined() string {
	if r == nil || r.live {
		return ""
	}
	return r.into
}

func (b *batch) keys(coll string) (map[string]string, error) {
	if at := b.at[coll]; at != nil {
		return at, nil
	}
	at := map[string]string{}
	if b.src != nil {
		if err := b.src.keys(coll, at); err != nil {
			return nil, err
		}
	}
	for rk, r := range b.rows {
		if rk.coll != coll {
			continue
		}
		if delete(at, rk.id); r.live {
			obj, _ := parseObject(r.data)
			at[rk.id] = text(obj["at"])
		}
	}
	if b.at == nil {
		b.at = map[string]map[string]string{}
	}
	b.at[coll] = at
	return at, nil
}

func (p *storedPage) keys(coll string, at map[string]string) error {
	rs, err := p.tx.QueryContext(p.ctx, `SELECT id, json_extract(data, '$.at') FROM live_records
		WHERE page_id = ? AND coll = ? AND deleted = 0 AND json_valid(data)`, p.pageID, coll)
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		var id string
		var key sql.NullString
		if err := rs.Scan(&id, &key); err != nil {
			return err
		}
		at[id] = key.String
	}
	return rs.Err()
}

// into finds the join that deleted the record: one with the seq of its tombstone, so a record deleted for good since leads nowhere.
func (p *storedPage) into(k key, seq int64) (string, error) {
	var to string
	err := p.tx.QueryRowContext(p.ctx, `SELECT CASE op WHEN 'join' THEN dest ELSE '' END FROM live_moves WHERE page_id = ? AND seq = ? AND coll = ?
		AND ? = CASE op WHEN 'join' THEN id ELSE dest END AND done = 0 ORDER BY n DESC LIMIT 1`, p.pageID, seq, k.coll, k.id).Scan(&to)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return to, err
}

// moved reports whether the record was split or joined after seq; it may say so of one that was not when there are very many moves.
func (p *storedPage) moved(coll, id string, seq int64) (bool, error) {
	const look = 5000
	var hits, seen int
	err := p.tx.QueryRowContext(p.ctx, `SELECT count(CASE WHEN id = ? OR dest = ? THEN 1 END), count(*) FROM
		(SELECT id, dest FROM live_moves WHERE page_id = ? AND seq > ? AND coll = ? LIMIT ?)`, id, id, p.pageID, seq, coll, look).Scan(&hits, &seen)
	return hits > 0 || seen == look, err
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// movesAfter returns the newest logged moves after seq, one more than are followed, oldest first; every collection's when coll is "".
func movesAfter(ctx context.Context, q querier, pageID, coll string, seq int64) ([]Move, error) {
	rs, err := q.QueryContext(ctx, `SELECT op, coll, id, dest, client, num, seq, rest, named, made, done, head, tail FROM live_moves WHERE page_id = ? AND seq > ? AND ? IN (coll, '')
		ORDER BY seq DESC, n DESC LIMIT ?`, pageID, seq, coll, maxMoves+1)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []Move
	for rs.Next() {
		var m Move
		var rest string
		var head, tail []byte
		if err := rs.Scan(&m.Op, &m.Coll, &m.ID, &m.To, &m.Client, &m.Num, &m.Seq, &rest, &m.Named, &m.Made, &m.Done, &head, &tail); err != nil {
			return nil, err
		}
		m.Head, m.Tail = head, tail
		if rest != "" {
			m.Rest = strings.Split(rest, ",")
		}
		m.Tab = tabOf(m.Client)
		out = append(out, m)
	}
	slices.Reverse(out)
	return out, rs.Err()
}

// MovesSince returns the logged moves after since, up to seq, for a browser that reconnects.
func (s *Store) MovesSince(ctx context.Context, pageID string, since, seq int64) ([]Move, error) {
	out, err := movesAfter(ctx, s.db, pageID, "", since)
	return slices.DeleteFunc(out, func(m Move) bool { return m.Seq > seq }), err
}

// logs reports whether edits may be led along the move later: not along one no tab can be told of, nor along a join whose block came
// back or was deleted for good after it. A join that a split took back is kept beside that split, which undoes it for those who follow.
func (b *batch) logs(m Move) bool {
	return !m.Bare && m.Tab != "" && (m.Op != "join" || m.Done || b.rows[key{m.Coll, m.ID}].joined() == m.To ||
		slices.ContainsFunc(b.moves, func(k Move) bool { return k.Op == "split" && k.Coll == m.Coll && k.To == m.ID && k.ID == m.To }))
}

// saveMoves keeps the moves of the batch, which left the page at seq, for later edits, and the texts of only as many joins as edits are led
// along.
func (b *batch) saveMoves(seq int64) error {
	if len(b.moves) == 0 {
		return nil
	}
	saved := false
	var n int
	if err := b.src.tx.QueryRowContext(b.src.ctx, `SELECT coalesce(max(n) + 1, 0) FROM live_moves WHERE page_id = ? AND seq = ?`, b.src.pageID, seq).Scan(&n); err != nil {
		return err
	}
	for _, m := range b.moves {
		if !b.logs(m) {
			continue
		}
		if _, err := b.src.tx.ExecContext(b.src.ctx, `INSERT INTO live_moves (page_id, seq, n, op, coll, id, dest, client, num, rest, named, made, done, head, tail, moved_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, b.src.pageID, seq, n, m.Op, m.Coll, m.ID, m.To, m.Client, m.Num, strings.Join(m.Rest, ","), m.Named, m.Made, m.Done,
			textOrNull(m.Head), textOrNull(m.Tail), b.now.Unix()); err != nil {
			return err
		}
		saved = true
		n++
	}
	if !saved {
		return nil
	}
	_, err := b.src.tx.ExecContext(b.src.ctx, `UPDATE live_moves SET head = NULL, tail = NULL WHERE (page_id, seq, n) IN
		(SELECT page_id, seq, n FROM live_moves WHERE page_id = ? AND head IS NOT NULL ORDER BY seq DESC, n DESC LIMIT -1 OFFSET ?)`, b.src.pageID, maxMoves)
	return err
}

func textOrNull(raw json.RawMessage) any {
	if raw == nil {
		return nil
	}
	return string(raw)
}

// told is what the browsers hear of the batch's moves.
func (b *batch) told(logged bool) []Move {
	out := slices.Clone(b.moves)
	for i, m := range out {
		if !logged || !b.logs(m) {
			out[i].Bare, out[i].Head, out[i].Tail = true, nil, nil
		}
	}
	return out
}

func (r *Result) skip(o Op) {
	r.Skipped = append(r.Skipped, o.Names())
	if o.OpID != "" {
		r.SkippedOps = append(r.SkippedOps, o.OpID)
	}
}

// ByAt orders record ids the way kinds with an "at" key do.
func ByAt(at map[string]string) func(a, b string) int {
	return func(a, b string) int { return cmp.Or(strings.Compare(at[a], at[b]), strings.Compare(a, b)) }
}

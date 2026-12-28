package doc

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"teampages/internal/live"
)

// maxPollWords bounds how many wordings of one choice are remembered while its votes stand.
const maxPollWords = 20

var errPollTool = errors.New("thay đổi này làm mất phiếu của bình chọn; hãy hỏi người dùng, rồi gửi lại với clear_votes: true để xoá mọi phiếu")

// pollTerms is a poll as its voters were shown it, kept from the first vote until the votes are cleared, whatever happens to the block.
type pollTerms struct {
	round  string
	poll   *Poll
	words  map[string][]string
	edited bool
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func termsOf(ctx context.Context, q querier, page string, blocks ...string) (map[string]*pollTerms, error) {
	if len(blocks) == 0 {
		return nil, nil
	}
	ids, err := json.Marshal(blocks)
	if err != nil {
		return nil, err
	}
	rs, err := q.QueryContext(ctx, `SELECT block_id, round, poll, words, edited FROM poll_terms WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?))`, page, string(ids))
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]*pollTerms{}
	for rs.Next() {
		var id, poll, words string
		t := &pollTerms{}
		if err := rs.Scan(&id, &t.round, &poll, &words, &t.edited); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(poll), &t.poll), json.Unmarshal([]byte(words), &t.words)); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rs.Err()
}

func startTerms(ctx context.Context, tx *sql.Tx, page, block string, p *Poll) error {
	t := &pollTerms{round: rand.Text(), poll: p, words: map[string][]string{}}
	return t.save(ctx, tx, page, block, `ON CONFLICT DO NOTHING`)
}

func (t *pollTerms) save(ctx context.Context, tx *sql.Tx, page, block, conflict string) error {
	for _, c := range t.poll.Choices {
		if !hasWords(t.words[c.ID], c.T) {
			t.words[c.ID] = append(t.words[c.ID], c.T)
		}
	}
	poll, err := Marshal(t.poll)
	if err != nil {
		return err
	}
	words, err := Marshal(t.words)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO poll_terms(page_id, block_id, round, poll, words, edited) VALUES (?, ?, ?, ?, ?, ?) `+conflict,
		page, block, t.round, string(poll), string(words), t.edited)
	return err
}

func hasWords(list []string, s string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return looksSame(x, s) })
}

func dropTerms(ctx context.Context, tx *sql.Tx, page, block string, uid int64, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM poll_terms WHERE page_id = ? AND block_id = ?`, page, block); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO poll_cleared(page_id, block_id, at) VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET at = excluded.at`, page, block, now.Unix()); err != nil {
		return err
	}
	return auditPoll(ctx, tx, now, uid, "poll_clear", page, map[string]any{"block": block})
}

func auditPoll(ctx context.Context, tx *sql.Tx, now time.Time, uid int64, action, page string, details map[string]any) error {
	data, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_log(at, actor_id, action, page_id, details) VALUES (?, ?, ?, ?, ?)`, now.Unix(), uid, action, page, string(data))
	return err
}

// is tells whether raw, a poll as someone was shown it, is this poll.
func (p *Poll) is(raw json.RawMessage) bool {
	saw, err := decodePoll(raw)
	if err != nil {
		return false
	}
	return p.same(saw)
}

func (p *Poll) same(q *Poll) bool {
	a, errA := Marshal(p.clean())
	b, errB := Marshal(q.clean())
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

func (p *Poll) openness() int { return slices.Index([]string{showClosed, "", showNow}, p.Show) }

// takes tells whether p may take the place of the poll under its votes: no other choices, no choice with the words another one had, nobody
// named who voted unnamed, no results earlier or to more people, and no end but a later one or now, or a first one when results show from
// the start. A closed poll stays closed.
func (t *pollTerms) takes(p *Poll, now time.Time) bool {
	old := t.poll
	if len(p.Choices) != len(old.Choices) || p.Multi < old.Multi || p.Anon < old.Anon || p.Public > old.Public || p.openness() > old.openness() {
		return false
	}
	for _, c := range p.Choices {
		if !old.has(c.ID) || len(t.words[c.ID]) >= maxPollWords && !hasWords(t.words[c.ID], c.T) {
			return false
		}
		for id, words := range t.words {
			if id != c.ID && hasWords(words, c.T) {
				return false
			}
		}
	}
	switch {
	case p.Close == old.Close:
		return true
	case old.closed(now):
		return false
	}
	return p.Close == 0 || p.closed(now) || p.Close > old.Close && (old.Close > 0 || old.Show == showNow)
}

func (p *Poll) sameWords(q *Poll) bool {
	return p.Q == q.Q && !slices.ContainsFunc(p.Choices, func(c Choice) bool { return !slices.Contains(q.Choices, c) })
}

type clearing struct{}

type clearVotes struct {
	blocks []string
	round  string
	// bound keeps the votes of any other round than the one named; tool marks a caller with no undo, which may drop votes only with leave.
	bound, tool, leave bool
}

// ForTool marks writes with ctx as made by a program that cannot undo: one that would lose votes is refused, unless leave is set or the
// block is in clear, whose votes go in any case.
func ForTool(ctx context.Context, leave bool, clear []string) context.Context {
	return context.WithValue(ctx, clearing{}, clearVotes{blocks: clear, tool: true, leave: leave})
}

func indexBlocks(ctx context.Context, tx *sql.Tx, b live.IndexBatch) ([]live.Assigned, error) {
	if err := guardVotes(ctx, tx, b); err != nil {
		return nil, err
	}
	if err := indexDecisions(ctx, tx, b); err != nil {
		return nil, err
	}
	return indexTasks(ctx, tx, b)
}

// guardVotes checks every write, by whatever path, against the polls as their voters saw them.
func guardVotes(ctx context.Context, tx *sql.Tx, b live.IndexBatch) error {
	var blocks []string
	for _, r := range b.Changed {
		if r.Coll == "blocks" {
			blocks = append(blocks, r.ID)
		}
	}
	terms, err := termsOf(ctx, tx, b.PageID, blocks...)
	if err != nil || len(terms) == 0 {
		return err
	}
	how, _ := ctx.Value(clearing{}).(clearVotes)
	for _, r := range b.Changed {
		t := terms[r.ID]
		if r.Coll != "blocks" || t == nil {
			continue
		}
		clear := slices.Contains(how.blocks, r.ID)
		if clear && how.bound && how.round != t.round {
			return refusePoll(r.ID, errPollChanged)
		}
		if !clear {
			p, ok, err := t.next(ctx, tx, b, r, how.tool)
			switch {
			case err != nil:
				return err
			case ok:
				if err := t.follow(ctx, tx, b, r.ID, p); err != nil {
					return err
				}
				continue
			case how.tool && !how.leave:
				return refusePoll(r.ID, errPollTool)
			case !how.tool:
				return refusePoll(r.ID, errPollVotes)
			}
		}
		if err := dropTerms(ctx, tx, b.PageID, r.ID, b.By.ID, b.Now); err != nil {
			return err
		}
	}
	return nil
}

// next is the poll a write leaves in the block, nil when there is none, and whether the votes can stay beside it.
func (t *pollTerms) next(ctx context.Context, tx *sql.Tx, b live.IndexBatch, r live.Record, tool bool) (*Poll, bool, error) {
	if r.Deleted && !tool {
		return nil, true, nil
	}
	if x, ok := decodeBlock(r.Data); !r.Deleted && ok && x.Poll != nil {
		return x.Poll, t.takes(x.Poll, b.Now), nil
	}
	old, err := storedPoll(ctx, tx, b.PageID, r.ID)
	return nil, old == nil, err
}

func (t *pollTerms) follow(ctx context.Context, tx *sql.Tx, b live.IndexBatch, id string, p *Poll) error {
	if p == nil {
		return nil
	}
	if p.Anon > t.poll.Anon {
		if _, err := tx.ExecContext(ctx, `UPDATE poll_votes SET anon = 1 WHERE page_id = ? AND block_id = ?`, b.PageID, id); err != nil {
			return err
		}
	}
	if p.closed(b.Now) && !t.poll.closed(b.Now) {
		if err := auditPoll(ctx, tx, b.Now, b.By.ID, "poll_close", b.PageID, map[string]any{"block": id}); err != nil {
			return err
		}
	}
	t.edited = t.edited || !p.sameWords(t.poll)
	t.poll = p
	return t.save(ctx, tx, b.PageID, id, `ON CONFLICT(page_id, block_id) DO UPDATE SET poll = excluded.poll, words = excluded.words, edited = excluded.edited`)
}

func opBlocks(ops []live.Op) (ids []string) {
	for _, o := range ops {
		if o.Coll == "blocks" {
			ids = append(ids, o.ID)
		}
	}
	return ids
}

// keepPolls lets a restore change everything but the polls that have votes: a poll that is there stays as it is, and one that was deleted
// comes back only as its voters saw it. It returns the questions of the polls that differ from the restored version for that reason.
func keepPolls(ctx context.Context, d *sql.DB, page string, cur []live.Record, ops []live.Op) ([]live.Op, []string, error) {
	how, _ := ctx.Value(clearing{}).(clearVotes)
	if how.leave {
		return ops, nil, nil
	}
	terms, err := termsOf(ctx, d, page, opBlocks(ops)...)
	if err != nil || len(terms) == 0 {
		return ops, nil, err
	}
	blocks, out, kept := blockMap(cur), []live.Op{}, []string(nil)
	for _, o := range ops {
		t := terms[o.ID]
		if o.Coll != "blocks" || t == nil {
			out = append(out, o)
			continue
		}
		there := blocks[o.ID].Poll != nil
		b, ok := decodeBlock(o.Data)
		wants := o.Op == "set" && ok && b.Poll != nil
		if !there && !wants || wants && b.Poll.same(t.poll) {
			out = append(out, o)
			continue
		}
		kept = append(kept, t.poll.Q)
		if there {
			continue
		}
		b.Poll, b.Runs = t.poll, t.poll.Runs()
		if o.Data, err = Marshal(b); err != nil {
			return nil, nil, err
		}
		out = append(out, o)
	}
	return out, kept, nil
}

// heldPolls turns each change of a draft that the votes of a poll do not allow into a conflict, which only keeping the poll resolves.
// A tool is refused later instead, with the way to delete the votes.
func heldPolls(ctx context.Context, d *sql.DB, page string, now time.Time, theirs []live.Record, m live.DraftMerge, picks map[string]live.DraftPick) (live.DraftMerge, error) {
	how, _ := ctx.Value(clearing{}).(clearVotes)
	terms, err := termsOf(ctx, d, page, opBlocks(m.Ops)...)
	if err != nil || len(terms) == 0 {
		return m, err
	}
	blocks, ops := blockMap(theirs), []live.Op{}
	for _, o := range m.Ops {
		t := terms[o.ID]
		if t == nil || o.Op != "set" && (o.Op != "delete" || !how.tool) {
			ops = append(ops, o)
			continue
		}
		cur := blocks[o.ID]
		b, _ := decodeBlock(o.Data)
		if o.Op == "set" && (b.Poll == nil && cur.Poll == nil || b.Poll != nil && t.takes(b.Poll, now)) {
			ops = append(ops, o)
			continue
		}
		switch {
		case picks[o.ID].Pick == "theirs":
			m.Dropped = slices.DeleteFunc(m.Dropped, func(id string) bool { return id == o.ID })
		case how.tool:
			ops = append(ops, o)
		default:
			ours, now := styleDiff(b, cur)
			m.Conflicts = append(m.Conflicts, live.DraftConflict{ID: o.ID, Kind: "votes", Type: "poll", Ours: preview(b), Theirs: preview(cur), OursStyle: ours, TheirsStyle: now})
		}
	}
	m.Ops = ops
	return m, nil
}

package doc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	// MaxDecisions is the most decisions one List call returns.
	MaxDecisions = 200
	// FillAtOnce is how many documents one Fill reads.
	FillAtOnce       = 200
	maxDecisionRunes = 500
	maxFoldedRunes   = 5000
	// MaxLinks is the most links one List call looks up.
	MaxLinks         = 50
	catchUpAtOnce    = 20
	maxDecisionPicks = 200
)

func foldForSearch(s string) string { return pages.FoldVietnamese(glossary.Compose(s)) }

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

type decisionRow struct {
	text, folded          string
	who                   int64
	day, status           string
	newerPage, newerBlock string
	gone                  int64
}

func decisionWords(runs []Run) string {
	return cutRunes(strings.Join(strings.Fields(PlainText(BaseRuns(runs))), " "), maxDecisionRunes)
}

func decisionRowOf(page string, r live.Record) (decisionRow, bool) {
	b, ok := decodeBlock(r.Data)
	if r.Deleted || !ok || !b.IsDecision() {
		return decisionRow{}, false
	}
	text := decisionWords(b.Runs)
	if text == "" {
		return decisionRow{}, false
	}
	row := decisionRow{text: text, folded: foldForSearch(cutRunes(PlainText(BaseRuns(b.Runs)), maxFoldedRunes)), who: b.Who, day: b.Due, status: b.StatusNow()}
	row.newerPage, row.newerBlock = SplitNewer(page, b.Newer)
	return row, true
}

const decisionCols = `text, folded, who, day, status, newer_page, newer_block, gone_at`

func (r *decisionRow) into() []any {
	return []any{&r.text, &r.folded, &r.who, &r.day, &r.status, &r.newerPage, &r.newerBlock, &r.gone}
}

func putDecision(ctx context.Context, tx *sql.Tx, page, id string, r decisionRow, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO doc_decisions(page_id, block_id, changed_at, `+decisionCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		page, id, at, r.text, r.folded, r.who, r.day, r.status, r.newerPage, r.newerBlock, r.gone)
	return err
}

func markIndexed(ctx context.Context, tx *sql.Tx, page string, version int) (fresh bool, err error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO doc_decision_pages(page_id, version) VALUES (?, ?)
		ON CONFLICT(page_id) DO UPDATE SET version = excluded.version WHERE version <> excluded.version`, page, version)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM doc_decisions WHERE page_id = ?`, page)
	return err == nil, err
}

func putAll(ctx context.Context, tx *sql.Tx, page string, recs []live.Record) error {
	for _, r := range recs {
		if row, ok := decisionRowOf(page, r); ok && r.Coll == "blocks" {
			if err := putDecision(ctx, tx, page, r.ID, row, r.Updated); err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureDecisions(ctx context.Context, tx *sql.Tx, page string) error {
	if fresh, err := markIndexed(ctx, tx, page, 0); err != nil || !fresh {
		return err
	}
	rs, err := tx.QueryContext(ctx, `SELECT id, data, updated_at FROM live_records WHERE page_id = ? AND coll = 'blocks' AND deleted = 0
		AND CASE WHEN json_valid(data) THEN json_extract(data, '$.tone') = 'decision' END`, page)
	if err != nil {
		return err
	}
	defer rs.Close()
	var all []live.Record
	for rs.Next() {
		r := live.Record{Coll: "blocks"}
		var data string
		if err := rs.Scan(&r.ID, &data, &r.Updated); err != nil {
			return err
		}
		r.Data = json.RawMessage(data)
		all = append(all, r)
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return err
	}
	return putAll(ctx, tx, page, all)
}

func indexDecisions(ctx context.Context, tx *sql.Tx, b live.IndexBatch) error {
	var ids []string
	for _, r := range b.Changed {
		if r.Coll == "blocks" {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := ensureDecisions(ctx, tx, b.PageID); err != nil {
		return err
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	was, err := decisionsWas(ctx, tx, b.PageID, string(list))
	if err != nil {
		return err
	}
	now := b.Now.Unix()
	for _, r := range b.Changed {
		if r.Coll != "blocks" {
			continue
		}
		old, had := was[r.ID]
		next, is := decisionRowOf(b.PageID, r)
		if !is {
			if !had || old.gone != 0 {
				continue
			}
			next = old
			next.gone = now
		}
		if had && next == old {
			continue
		}
		if err := putDecision(ctx, tx, b.PageID, r.ID, next, now); err != nil {
			return err
		}
	}
	return nil
}

func decisionsWas(ctx context.Context, tx *sql.Tx, page, ids string) (map[string]decisionRow, error) {
	rs, err := tx.QueryContext(ctx, `SELECT block_id, `+decisionCols+` FROM doc_decisions WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?))`, page, ids)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]decisionRow{}
	for rs.Next() {
		var id string
		var r decisionRow
		if err := rs.Scan(append([]any{&id}, r.into()...)...); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rs.Err()
}

// DecisionIndex reads the decisions of documents without opening the documents.
type DecisionIndex struct {
	db    *sql.DB
	admin string
	live  *live.Server
}

// NewDecisionIndex takes the administrator's e-mail, who may always sign in, and the server that reads the seed of a document never opened.
func NewDecisionIndex(db *sql.DB, admin string, srv *live.Server) *DecisionIndex {
	return &DecisionIndex{db, auth.NormalizeEmail(admin), srv}
}

const (
	storedDoc  = `EXISTS (SELECT 1 FROM live_stores s WHERE s.page_id = p.id AND s.seq > 0)`
	notIndexed = `p.live_kind = 'doc' AND NOT EXISTS (SELECT 1 FROM doc_decision_pages i
		WHERE i.page_id = p.id AND i.version = CASE WHEN ` + storedDoc + ` THEN 0 ELSE p.current_version END)`
	readerOpens = ` AND p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?)`
)

type waitingDoc struct {
	id      string
	version int
	updated int64
	stored  bool
}

// Fill indexes up to FillAtOnce documents after the page id from that have no index yet, one short transaction each. It returns the id to go
// on from, "" when it reached the end; a document that fails is passed over and tried again by the next start from "".
func (x *DecisionIndex) Fill(ctx context.Context, from string) (next string, filled int, err error) {
	docs, err := x.waiting(ctx, ` AND p.id > ?`, from, FillAtOnce)
	if err != nil {
		return "", 0, err
	}
	filled, err = x.fill(ctx, docs)
	if len(docs) == FillAtOnce && ctx.Err() == nil {
		next = docs[len(docs)-1].id
	}
	return next, filled, err
}

// CatchUp indexes a few of the documents viewer can open that have no index yet, such as those just published, and reports whether more wait.
func (x *DecisionIndex) CatchUp(ctx context.Context, viewer int64) (building bool, err error) {
	docs, err := x.waiting(ctx, readerOpens, viewer, catchUpAtOnce+1)
	if err != nil || len(docs) == 0 {
		return false, err
	}
	now := docs[:min(len(docs), catchUpAtOnce)]
	n, err := x.fill(ctx, now)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		log.Printf("decision index of documents: %v", err)
	}
	return n < len(docs), nil
}

func (x *DecisionIndex) fill(ctx context.Context, docs []waitingDoc) (filled int, err error) {
	var failed []error
	for _, d := range docs {
		if ctx.Err() != nil {
			return filled, errors.Join(append(failed, ctx.Err())...)
		}
		if err := x.fillPage(ctx, d); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", d.id, err))
			continue
		}
		filled++
	}
	return filled, errors.Join(failed...)
}

func (x *DecisionIndex) waiting(ctx context.Context, which string, arg any, limit int) ([]waitingDoc, error) {
	rs, err := x.db.QueryContext(ctx, `SELECT p.id, p.current_version, p.updated_at, `+storedDoc+` FROM pages p WHERE `+notIndexed+which+` ORDER BY p.id LIMIT ?`, arg, limit)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var docs []waitingDoc
	for rs.Next() {
		var d waitingDoc
		if err := rs.Scan(&d.id, &d.version, &d.updated, &d.stored); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rs.Err()
}

func (x *DecisionIndex) fillPage(ctx context.Context, d waitingDoc) error {
	var seed []live.Record
	if !d.stored {
		v, err := x.live.PeekPage(ctx, pages.Page{ID: d.id, LiveKind: Kind.Name, CurrentVersion: d.version})
		if err != nil {
			return err
		}
		seed = v.Records
		for i := range seed {
			seed[i].Updated = d.updated
		}
	}
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var stored bool
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT `+storedDoc+`, p.current_version FROM pages p WHERE p.id = ?`, d.id).Scan(&stored, &version); err != nil {
		return err
	}
	switch {
	case stored:
		err = ensureDecisions(ctx, tx, d.id)
	case d.stored || version != d.version:
		return nil
	default:
		if _, err = markIndexed(ctx, tx, d.id, version); err == nil {
			err = putAll(ctx, tx, d.id, seed)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Purge forgets decisions taken off their page before olderThan.
func (x *DecisionIndex) Purge(ctx context.Context, olderThan time.Time) error {
	_, err := x.db.ExecContext(ctx, `DELETE FROM doc_decisions WHERE gone_at <> 0 AND gone_at < ?`, olderThan.Unix())
	return err
}

// DecisionQuery picks decisions; zero fields do not filter.
type DecisionQuery struct {
	// Viewer is who asks: only pages they can open now count.
	Viewer int64
	Words  string
	Status string
	Page   string
	// Except leaves out one page, and documents never opened, whose block ids a new version still changes.
	Except string
	Who    int64
	// Links picks these decisions, each as page#block, at most MaxLinks.
	Links []string
	// Limit is 1 to MaxDecisions; 0 means MaxDecisions.
	Limit int
}

// Decision is one decision of a document the reader can open.
type Decision struct {
	Page, Title string
	Block, Text string
	// Who and Name are zero when nobody is named or that person can no longer open the page; Lost tells the two apart.
	Who     int64
	Name    string
	Lost    bool
	Day     string
	Status  string
	Changed time.Time
	// Newer is the decision that replaced this one, nil when there is none the reader can open.
	Newer *DecisionRef
}

// DecisionRef points to a decision.
type DecisionRef struct{ Page, Title, Block, Text string }

// Path is where the decision opens.
func (d Decision) Path() string { return decisionPath(d.Page, d.Block) }

// Path is where the decision opens.
func (r DecisionRef) Path() string { return decisionPath(r.Page, r.Block) }

func decisionPath(page, block string) string { return "/a/" + page + "#block=" + block }

// DecisionPage and DecisionPerson are choices to narrow a list by.
type (
	DecisionPage   struct{ ID, Title string }
	DecisionPerson struct {
		ID   int64
		Name string
	}
)

const (
	openDecisions = ` FROM doc_decisions d JOIN pages p ON p.id = d.page_id JOIN (SELECT DISTINCT page_id FROM page_access WHERE user_id = ?) a ON a.page_id = d.page_id
		WHERE d.gone_at = 0 AND p.deleted_at IS NULL AND p.live_kind = 'doc'`
	deciderSees = `EXISTS (SELECT 1 FROM page_access w JOIN users m ON m.id = w.user_id WHERE w.page_id = d.page_id AND w.user_id = d.who
		AND (m.email = ? OR m.email IN (SELECT email FROM allowed_emails) OR EXISTS (SELECT 1 FROM page_guests g JOIN pages o ON o.id = g.page_id
			WHERE g.email = m.email AND g.expires_at > unixepoch() AND o.deleted_at IS NULL)))`
)

// List returns the decisions q picks, the newest day first and those without a day last; more says that the limit cut some off.
func (x *DecisionIndex) List(ctx context.Context, q DecisionQuery) (out []Decision, more bool, err error) {
	limit := min(cmp.Or(max(q.Limit, 0), MaxDecisions), MaxDecisions)
	where, args := openDecisions, []any{q.Viewer}
	add := func(cond string, arg any) { where, args = where+" AND "+cond, append(args, arg) }
	if q.Page != "" {
		add(`d.page_id = ?`, q.Page)
	}
	if q.Except != "" {
		add(`d.page_id <> ? AND EXISTS (SELECT 1 FROM doc_decision_pages i WHERE i.page_id = d.page_id AND i.version = 0)`, q.Except)
	}
	if q.Links != nil {
		list, err := json.Marshal(q.Links)
		if err != nil {
			return nil, false, err
		}
		add(`(d.page_id, d.block_id) IN (SELECT substr(value, 1, instr(value, '#') - 1), substr(value, instr(value, '#') + 1) FROM json_each(?))`, string(list))
	}
	if q.Status != "" {
		add(`d.status = ?`, q.Status)
	}
	if q.Who != 0 {
		add(`d.who = ? AND `+deciderSees, q.Who)
		args = append(args, x.admin)
	}
	for _, w := range strings.Fields(foldForSearch(q.Words)) {
		add(`instr(d.folded, ?) > 0`, w)
	}
	rs, err := x.db.QueryContext(ctx, `WITH found AS MATERIALIZED (SELECT d.*, p.title`+where+` ORDER BY d.day = '', d.day DESC, d.changed_at DESC, d.page_id, d.block_id LIMIT ?)
		SELECT d.page_id, d.title, d.block_id, d.text, d.who, d.who <> 0 AND NOT `+deciderSees+`, COALESCE((SELECT u.name FROM users u WHERE u.id = d.who), ''), d.day, d.status, d.changed_at,
			COALESCE(n.page_id, ''), COALESCE(n.block_id, ''), COALESCE(n.text, ''), COALESCE(np.title, '')
		FROM found d LEFT JOIN doc_decisions n ON d.status = 'replaced' AND d.newer_block <> '' AND n.page_id = d.newer_page AND n.block_id = d.newer_block
			AND n.gone_at = 0 AND NOT (n.page_id = d.page_id AND n.block_id = d.block_id)
			AND EXISTS (SELECT 1 FROM pages o WHERE o.id = n.page_id AND o.deleted_at IS NULL AND o.live_kind = 'doc')
			AND EXISTS (SELECT 1 FROM page_access r WHERE r.page_id = n.page_id AND r.user_id = ?)
		LEFT JOIN pages np ON np.id = n.page_id
		ORDER BY d.day = '', d.day DESC, d.changed_at DESC, d.page_id, d.block_id`, append(args, limit+1, x.admin, q.Viewer)...)
	if err != nil {
		return nil, false, err
	}
	defer rs.Close()
	for rs.Next() {
		var d Decision
		var n DecisionRef
		var at int64
		if err := rs.Scan(&d.Page, &d.Title, &d.Block, &d.Text, &d.Who, &d.Lost, &d.Name, &d.Day, &d.Status, &at, &n.Page, &n.Block, &n.Text, &n.Title); err != nil {
			return nil, false, err
		}
		if d.Lost {
			d.Who, d.Name = 0, ""
		}
		if n.Block != "" {
			d.Newer = &n
		}
		d.Changed = time.Unix(at, 0)
		out = append(out, d)
	}
	if len(out) > limit {
		out, more = out[:limit], true
	}
	return out, more, rs.Err()
}

// Choices lists the pages and people that have a decision viewer can open now, at most 200 of each, by name; more says that some were left out.
func (x *DecisionIndex) Choices(ctx context.Context, viewer int64) (docs []DecisionPage, people []DecisionPerson, more bool, err error) {
	where := openDecisions
	docs, moreDocs, err := choices(ctx, x.db, `SELECT DISTINCT p.id, p.title`+where+` ORDER BY p.title COLLATE NOCASE, p.id LIMIT ?`,
		func(rs *sql.Rows, p *DecisionPage) error { return rs.Scan(&p.ID, &p.Title) }, viewer)
	if err != nil {
		return nil, nil, false, err
	}
	people, morePeople, err := choices(ctx, x.db, `SELECT u.id, u.name FROM users u WHERE u.id IN (SELECT d.who`+where+` AND d.who <> 0 AND `+deciderSees+`) ORDER BY u.name COLLATE NOCASE, u.id LIMIT ?`,
		func(rs *sql.Rows, p *DecisionPerson) error { return rs.Scan(&p.ID, &p.Name) }, viewer, x.admin)
	return docs, people, moreDocs || morePeople, err
}

func choices[T any](ctx context.Context, db *sql.DB, query string, scan func(*sql.Rows, *T) error, args ...any) (out []T, more bool, err error) {
	rs, err := db.QueryContext(ctx, query, append(args, maxDecisionPicks+1)...)
	if err != nil {
		return nil, false, err
	}
	defer rs.Close()
	for rs.Next() {
		var v T
		if err := scan(rs, &v); err != nil {
			return nil, false, err
		}
		out = append(out, v)
	}
	if len(out) > maxDecisionPicks {
		out, more = out[:maxDecisionPicks], true
	}
	return out, more, rs.Err()
}

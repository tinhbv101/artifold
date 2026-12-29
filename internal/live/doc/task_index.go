package doc

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"teampages/internal/live"
)

const (
	maxTaskRunes = 200
	// MaxTasks is the most tasks one List call returns.
	MaxTasks    = 2000
	sameTaskFor = 24 * time.Hour
)

var errAssignee = errors.New("người được giao phải là thành viên xem được trang")

type taskRow struct {
	text      string
	who, last int64
	due       string
	done      bool
	changed   int64
	gone      int64
}

func taskText(runs []Run) string {
	words := strings.Join(strings.Fields(PlainText(BaseRuns(runs))), " ")
	if r := []rune(words); len(r) > maxTaskRunes {
		return string(r[:maxTaskRunes-1]) + "…"
	}
	return words
}

func rowOf(r live.Record) (taskRow, bool) {
	b, ok := decodeBlock(r.Data)
	if r.Deleted || !ok || b.Type != "check" || b.Who == 0 && b.Due == "" {
		return taskRow{}, false
	}
	return taskRow{text: taskText(b.Runs), who: b.Who, last: b.Who, due: b.Due, done: b.Checked == 1}, true
}

func putRow(ctx context.Context, tx *sql.Tx, pageID, id string, r taskRow) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO doc_tasks(page_id, block_id, text, who, last_who, due, done, changed_at, gone_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(page_id, block_id) DO UPDATE SET text = excluded.text, who = excluded.who, last_who = excluded.last_who, due = excluded.due,
			done = excluded.done, changed_at = excluded.changed_at, gone_at = excluded.gone_at`,
		pageID, id, r.text, r.who, r.last, r.due, r.done, r.changed, r.gone)
	return err
}

func rowsOf(ctx context.Context, tx *sql.Tx, pageID string, ids []string) (map[string]taskRow, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rs, err := tx.QueryContext(ctx, `SELECT block_id, text, who, last_who, due, done, changed_at, gone_at FROM doc_tasks
		WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?))`, pageID, string(list))
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]taskRow{}
	for rs.Next() {
		var id string
		var r taskRow
		if err := rs.Scan(&id, &r.text, &r.who, &r.last, &r.due, &r.done, &r.changed, &r.gone); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rs.Err()
}

func ensureIndexed(ctx context.Context, tx *sql.Tx, pageID string) error {
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO doc_task_pages(page_id) VALUES (?)`, pageID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM doc_tasks WHERE page_id = ?`, pageID); err != nil {
		return err
	}
	rs, err := tx.QueryContext(ctx, `SELECT id, data, updated_at FROM live_records WHERE page_id = ? AND coll = 'blocks' AND deleted = 0
		AND CASE WHEN json_valid(data) THEN json_extract(data, '$.type') = 'check' AND (json_extract(data, '$.who') IS NOT NULL OR json_extract(data, '$.due') IS NOT NULL) END`, pageID)
	if err != nil {
		return err
	}
	defer rs.Close()
	found := map[string]taskRow{}
	for rs.Next() {
		var id, data string
		var at int64
		if err := rs.Scan(&id, &data, &at); err != nil {
			return err
		}
		if r, ok := rowOf(live.Record{Data: json.RawMessage(data)}); ok {
			r.changed = at
			found[id] = r
		}
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return err
	}
	for id, r := range found {
		if err := putRow(ctx, tx, pageID, id, r); err != nil {
			return err
		}
	}
	return nil
}

func indexTasks(ctx context.Context, tx *sql.Tx, b live.IndexBatch) ([]live.Assigned, error) {
	var ids []string
	for _, r := range b.Changed {
		if r.Coll == "blocks" {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if err := ensureIndexed(ctx, tx, b.PageID); err != nil {
		return nil, err
	}
	was, err := rowsOf(ctx, tx, b.PageID, ids)
	if err != nil {
		return nil, err
	}
	now := b.Now.Unix()
	recent := now - int64(sameTaskFor/time.Second)
	silent := b.By.System() || b.By.Restore
	put := map[string]taskRow{}
	var fresh []string
	for _, r := range b.Changed {
		if r.Coll != "blocks" {
			continue
		}
		old, had := was[r.ID]
		next, is := rowOf(r)
		switch {
		case !is && (!had || old.gone != 0):
			continue
		case !is:
			next = old
			next.gone = now
		case next.who == 0 && had:
			next.last = old.last
		}
		next.changed = now
		if had && next.gone == old.gone && next.text == old.text && next.who == old.who && next.due == old.due && next.done == old.done {
			continue
		}
		put[r.ID] = next
		told := had && old.last == next.who && (old.gone == 0 && old.who == next.who || old.changed > recent)
		if next.gone == 0 && next.who != 0 && !told {
			fresh = append(fresh, r.ID)
		}
	}
	var given []live.Assigned
	if len(fresh) > 0 {
		gone, err := takenOff(ctx, tx, b.PageID, put, recent)
		if err != nil {
			return nil, err
		}
		for _, id := range fresh {
			next := put[id]
			from := gone.take(next)
			if from != "" {
				used := gone.rows[from]
				used.last = 0
				put[from] = used
			}
			switch {
			case from != "" || silent || next.who == b.By.ID:
			case next.done:
				next.last = 0
				put[id] = next
			default:
				given = append(given, live.Assigned{Block: id, Who: next.who})
			}
		}
	}
	for id, r := range put {
		if err := putRow(ctx, tx, b.PageID, id, r); err != nil {
			return nil, err
		}
	}
	return given, nil
}

type taskWords struct {
	who  int64
	text string
	done bool
}

type goneTasks struct {
	rows map[string]taskRow
	ids  map[taskWords][]string
}

func takenOff(ctx context.Context, tx *sql.Tx, pageID string, put map[string]taskRow, recent int64) (goneTasks, error) {
	g := goneTasks{map[string]taskRow{}, map[taskWords][]string{}}
	rs, err := tx.QueryContext(ctx, `SELECT block_id, text, who, last_who, due, done, changed_at, gone_at FROM doc_tasks WHERE page_id = ? AND gone_at > ?`, pageID, recent)
	if err != nil {
		return g, err
	}
	defer rs.Close()
	for rs.Next() {
		var id string
		var r taskRow
		if err := rs.Scan(&id, &r.text, &r.who, &r.last, &r.due, &r.done, &r.changed, &r.gone); err != nil {
			return g, err
		}
		g.rows[id] = r
	}
	maps.Copy(g.rows, put)
	for id, r := range g.rows {
		if r.gone != 0 && r.who != 0 && r.last == r.who && r.text != "" {
			k := taskWords{r.who, r.text, r.done}
			g.ids[k] = append(g.ids[k], id)
		}
	}
	return g, rs.Err()
}

func (g goneTasks) take(r taskRow) string {
	for _, done := range []bool{true, false} {
		k := taskWords{r.who, r.text, done}
		if ids := g.ids[k]; len(ids) > 0 && (r.done || !done) {
			g.ids[k] = ids[1:]
			return ids[0]
		}
	}
	return ""
}

type namedTask struct {
	block, text, words string
	who                int64
}

func namedIn(ops []live.Op) []namedTask {
	var out []namedTask
	for _, o := range ops {
		if o.Coll != "blocks" {
			continue
		}
		b, _ := decodeBlock(o.Data)
		if raw := o.Fields["who"]; raw != nil {
			b = Block{}
			_ = json.Unmarshal(raw, &b.Who)
		}
		if b.Who > 0 {
			out = append(out, namedTask{o.Names(), taskText(b.Runs), decisionWords(b.Runs), b.Who})
		}
	}
	return out
}

func newAssignees(ctx context.Context, db *sql.DB, pageID string, ops []live.Op) ([]live.Assigned, error) {
	var out []live.Assigned
	for _, n := range namedIn(ops) {
		var known bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM doc_tasks WHERE page_id = ? AND (who = ? OR last_who = ?) AND (block_id = ? OR text = ? AND text <> ''))
			OR EXISTS (SELECT 1 FROM doc_decisions WHERE page_id = ? AND who = ? AND (block_id = ? OR text = ? AND text <> ''))
			OR EXISTS (SELECT 1 FROM live_records WHERE page_id = ? AND coll = 'blocks' AND id = ? AND deleted = 0 AND CASE WHEN json_valid(data) THEN json_extract(data, '$.who') END = ?)`,
			pageID, n.who, n.who, n.block, n.text, pageID, n.who, n.block, n.words, pageID, n.block, n.who).Scan(&known); err != nil {
			return nil, err
		}
		if !known {
			out = append(out, live.Assigned{Block: n.block, Who: n.who})
		}
	}
	return out, nil
}

// TaskIndex reads the tasks that people were given in documents, without opening the documents.
type TaskIndex struct{ db *sql.DB }

func NewTaskIndex(db *sql.DB) *TaskIndex { return &TaskIndex{db} }

// Fill indexes every document that has no index yet, one short transaction each, and returns how many it filled.
func (x *TaskIndex) Fill(ctx context.Context) (int, error) {
	rs, err := x.db.QueryContext(ctx, `SELECT p.id FROM pages p JOIN live_stores s ON s.page_id = p.id
		WHERE p.live_kind = ? AND s.kind = p.live_kind AND p.id NOT IN (SELECT page_id FROM doc_task_pages)`, Kind.Name)
	if err != nil {
		return 0, err
	}
	defer rs.Close()
	var ids []string
	for rs.Next() {
		var id string
		if err := rs.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return 0, err
	}
	filled := 0
	var failed []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return filled, errors.Join(append(failed, ctx.Err())...)
		}
		if err := x.fillPage(ctx, id); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", id, err))
			continue
		}
		filled++
	}
	return filled, errors.Join(failed...)
}

func (x *TaskIndex) fillPage(ctx context.Context, pageID string) error {
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureIndexed(ctx, tx, pageID); err != nil {
		return err
	}
	return tx.Commit()
}

// Purge forgets tasks taken off their page before olderThan.
func (x *TaskIndex) Purge(ctx context.Context, olderThan time.Time) error {
	_, err := x.db.ExecContext(ctx, `DELETE FROM doc_tasks WHERE gone_at <> 0 AND gone_at < ?`, olderThan.Unix())
	return err
}

// TaskQuery picks tasks of documents; zero fields do not filter.
type TaskQuery struct {
	// Viewer is who asks: only pages they can open now count.
	Viewer int64
	Who    int64
	Page   string
	// From and To are the first and last day (YYYY-MM-DD); either leaves out tasks without a day.
	From, To string
	// Done also returns ticked tasks.
	Done bool
	// Limit is 1 to MaxTasks; 0 means MaxTasks.
	Limit int
}

// Task is one line of a document given to someone or with a day.
type Task struct {
	Page, Title string
	Block, Text string
	Who         int64
	// Lost says that Who can no longer open the page: name nobody.
	Lost    bool
	Due     string
	Done    bool
	Changed time.Time
}

// List returns the tasks q picks, soonest day first and those without a day last; more says that the limit cut some off.
func (x *TaskIndex) List(ctx context.Context, q TaskQuery) (out []Task, more bool, err error) {
	limit := min(cmp.Or(max(q.Limit, 0), MaxTasks), MaxTasks)
	where, args := []string{`t.gone_at = 0`, `p.deleted_at IS NULL`, `p.live_kind = ?`, `EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = t.page_id AND a.user_id = ?)`}, []any{Kind.Name, q.Viewer}
	add := func(cond string, arg any) { where, args = append(where, cond), append(args, arg) }
	if q.Who != 0 {
		add(`t.who <> 0 AND t.who = ?`, q.Who)
	}
	if q.Page != "" {
		add(`t.page_id = ?`, q.Page)
	}
	if q.From != "" {
		add(`t.due <> '' AND t.due >= ?`, q.From)
	}
	if q.To != "" {
		add(`t.due <> '' AND t.due <= ?`, q.To)
	}
	if !q.Done {
		where = append(where, `t.done = 0`)
	}
	rs, err := x.db.QueryContext(ctx, `SELECT t.page_id, p.title, t.block_id, t.text, t.who,
			t.who <> 0 AND NOT EXISTS (SELECT 1 FROM page_access w WHERE w.page_id = t.page_id AND w.user_id = t.who), t.due, t.done, t.changed_at
		FROM doc_tasks t JOIN pages p ON p.id = t.page_id WHERE `+strings.Join(where, " AND ")+`
		ORDER BY t.due = '', t.due, t.page_id, t.block_id LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	defer rs.Close()
	for rs.Next() {
		var t Task
		var at int64
		if err := rs.Scan(&t.Page, &t.Title, &t.Block, &t.Text, &t.Who, &t.Lost, &t.Due, &t.Done, &at); err != nil {
			return nil, false, err
		}
		t.Changed = time.Unix(at, 0)
		out = append(out, t)
	}
	if len(out) > limit {
		out, more = out[:limit], true
	}
	return out, more, rs.Err()
}

// DueTask is a task whose person should hear that its day comes.
type DueTask struct {
	Page, Block, Text string
	Who               int64
	Due               string
}

// DueOn is DueBetween for one day.
func (x *TaskIndex) DueOn(ctx context.Context, day time.Time) ([]DueTask, error) {
	d := day.Format(time.DateOnly)
	return x.DueBetween(ctx, d, d)
}

// DueBetween lists the open tasks of documents, on any page not in the trash, given to someone and due from one day through another.
func (x *TaskIndex) DueBetween(ctx context.Context, from, to string) ([]DueTask, error) {
	rs, err := x.db.QueryContext(ctx, `SELECT t.page_id, t.block_id, t.text, t.who, t.due FROM doc_tasks t JOIN pages p ON p.id = t.page_id
		WHERE t.gone_at = 0 AND t.due <> '' AND t.due >= ? AND t.due <= ? AND t.done = 0 AND t.who <> 0 AND p.deleted_at IS NULL AND p.live_kind = ?`, from, to, Kind.Name)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []DueTask
	for rs.Next() {
		var t DueTask
		if err := rs.Scan(&t.Page, &t.Block, &t.Text, &t.Who, &t.Due); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rs.Err()
}

package doc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	pollEvent = "polls"
	// pollSignalEvery is the shortest gap between two signals that the results of a page's polls changed.
	pollSignalEvery = 2 * time.Second
	maxPollNames    = 100
)

// clearedShown is how long readers are told that votes were cleared once there are new ones.
const clearedShown = 7 * 24 * time.Hour

var (
	errPollChanged = errors.New("bình chọn vừa thay đổi; hãy xem lại rồi chọn lại")
	errPollGone    = errors.New("bình chọn này không còn")
	errPollClosed  = errors.New("bình chọn đã đóng")
	errPollChoice  = errors.New("lựa chọn này không còn; hãy xem lại bình chọn rồi chọn lại")
	errPollOne     = errors.New("bình chọn này chỉ nhận một lựa chọn")
	errPollVotes   = errors.New("bình chọn đã có phiếu nên chỉ sửa được chữ, hiện kết quả muộn hơn, lùi giờ đóng hoặc đóng ngay; muốn đổi khác, hãy xoá mọi phiếu")
)

// PollResult is what one reader may know of a poll now; Result is nil while results are hidden from them.
type PollResult struct {
	Open bool `json:"open"`
	// Can tells whether this reader may vote now, Anon whether names are hidden, also when only the votes cast so far say so.
	Can  bool `json:"can"`
	Anon bool `json:"anon"`
	// Mine is the reader's own vote and never anyone else's.
	Mine   []string   `json:"mine"`
	Result *PollCount `json:"result,omitempty"`
	// Poll is what the answer is about, and what a vote must name; Edited tells that its words changed after the first vote.
	Poll   *Poll `json:"poll"`
	Edited bool  `json:"edited,omitempty"`
	// Cleared is when the votes were last cleared, told until the first new vote and at least for a week.
	Cleared int64 `json:"cleared,omitempty"`
}

// PollCount holds how many people voted, the votes of each choice and, unless the poll is anonymous, the names in alphabetical order.
type PollCount struct {
	Voters int                 `json:"voters"`
	Counts map[string]int      `json:"counts"`
	Names  map[string][]string `json:"names,omitempty"`
}

// PollsOut is the polls of one page by block; Now is the server's clock in Unix seconds, for the closing time.
type PollsOut struct {
	Now int64 `json:"now"`
	// Help is the address of what the app says about polls.
	Help  string                `json:"help"`
	Polls map[string]PollResult `json:"polls"`
}

// Polls keeps the votes of document polls in a table of their own, outside the page's records and history.
type Polls struct {
	db       *sql.DB
	admin    string
	now      func() time.Time
	hub      *live.Hub
	watching func(source string) []string
	write    Update
	origin   string
	every    time.Duration

	mu    sync.Mutex
	held  map[string]bool
	dirty map[string]map[string]bool
}

// Update writes to the document as a member; live.Server.Update.
type Update func(ctx context.Context, userID int64, pageID, kind string, maxOps int, fn live.EditFunc) (int64, error)

// NewPolls keeps votes in d; admin is the e-mail that is a member without being on the list, origin the address of the app, watching names
// the readers ("page|user") who see blocks of a source page on another page.
func NewPolls(d *sql.DB, admin, origin string, now func() time.Time, hub *live.Hub, watching func(source string) []string, write Update) *Polls {
	return &Polls{db: d, admin: admin, origin: origin, now: now, hub: hub, watching: watching, write: write, every: pollSignalEvery,
		held: map[string]bool{}, dirty: map[string]map[string]bool{}}
}

// shows is the one rule for results: whether a reader sees numbers now.
func (p *Poll) shows(voted, public bool, now time.Time) bool {
	switch {
	case public && p.Public == 0:
		return false
	case p.closed(now) || p.Show == showNow:
		return true
	}
	return p.Show != showClosed && voted && !public
}

// resultsOf is what the asker may know of polls, each with only the numbers it may show; the votes themselves are counted by the database.
func (s *Polls) resultsOf(ctx context.Context, tx *sql.Tx, page string, polls map[string]*Poll, ask live.PollAsk, now time.Time) (map[string]PollResult, error) {
	out, edited, mine, cleared := make(map[string]PollResult, len(polls)), map[string]bool{}, map[string][]string{}, map[string]int64{}
	err := each(ctx, tx, func(id, _ string, _ int) { edited[id] = true }, `SELECT block_id, '', 0 FROM poll_terms WHERE page_id = ? AND edited = 1`, page)
	if err == nil {
		err = each(ctx, tx, func(id, _ string, at int) { cleared[id] = int64(at) }, `SELECT block_id, '', at FROM poll_cleared c WHERE page_id = ?
			AND (at > ? OR NOT EXISTS (SELECT 1 FROM poll_terms t WHERE t.page_id = c.page_id AND t.block_id = c.block_id))`, page, now.Add(-clearedShown).Unix())
	}
	if err == nil && !ask.Public {
		err = each(ctx, tx, func(id, choice string, _ int) { mine[id] = append(mine[id], choice) },
			`SELECT block_id, choice_id, 0 FROM poll_votes WHERE user_id = ? AND page_id = ?`, ask.UID, page)
	}
	if err != nil {
		return nil, err
	}
	var shown, several, named []string
	for id, p := range polls {
		r := PollResult{Open: !p.closed(now), Anon: p.Anon == 1, Mine: append([]string{}, mine[id]...), Poll: p}
		r.Can = r.Open && !ask.Public && !ask.Look
		r.Cleared = cleared[id]
		if p.shows(len(r.Mine) > 0, ask.Public, now) {
			r.Result = &PollCount{Counts: map[string]int{}}
			for _, c := range p.Choices {
				r.Result.Counts[c.ID] = 0
			}
			shown = append(shown, id)
			if p.Multi == 1 {
				several = append(several, id)
			}
			if p.Anon == 0 && !ask.Public {
				r.Result.Names = map[string][]string{}
				named = append(named, id)
			}
		}
		r.Edited = edited[id] && (!ask.Public || r.Result != nil)
		out[id] = r
	}
	return out, errors.Join(
		eachOf(ctx, tx, shown, func(id, choice string, n int) {
			c := out[id].Result
			if c.Counts[choice] = n; polls[id].Multi == 0 {
				c.Voters += n
			}
		}, `SELECT block_id, choice_id, count(*) FROM poll_votes WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?)) GROUP BY block_id, choice_id`, page),
		eachOf(ctx, tx, several, func(id, _ string, n int) { out[id].Result.Voters = n },
			`SELECT block_id, '', count(DISTINCT user_id) FROM poll_votes WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?)) GROUP BY block_id`, page),
		namesOf(ctx, tx, page, named, out))
}

func namesOf(ctx context.Context, tx *sql.Tx, page string, polls []string, out map[string]PollResult) error {
	for _, id := range polls {
		r := out[id].Result
		for choice, n := range r.Counts {
			if n == 0 {
				continue
			}
			err := each(ctx, tx, func(_, name string, _ int) { r.Names[choice] = append(r.Names[choice], name) },
				`SELECT '', COALESCE(NULLIF(u.name, ''), 'Thành viên'), 0 FROM
					(SELECT user_id FROM poll_votes WHERE page_id = ? AND block_id = ? AND choice_id = ? AND anon = 0 ORDER BY user_id LIMIT ?) v
					JOIN users u ON u.id = v.user_id ORDER BY lower(u.name), u.name`, page, id, choice, maxPollNames)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func eachOf(ctx context.Context, tx *sql.Tx, ids []string, fn func(id, key string, n int), query, page string) error {
	if len(ids) == 0 {
		return nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return each(ctx, tx, fn, query, page, string(list))
}

func each(ctx context.Context, tx *sql.Tx, fn func(id, key string, n int), query string, args ...any) error {
	rs, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		var id, key string
		var n int
		if err := rs.Scan(&id, &key, &n); err != nil {
			return err
		}
		fn(id, key, n)
	}
	return rs.Err()
}

// Read answers with every poll of the page that is open, or of a source page it shows a block of.
func (s *Polls) Read(ctx context.Context, ask live.PollAsk) (any, error) {
	out, err := s.Results(ctx, ask)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Results is Read for the server's own callers.
func (s *Polls) Results(ctx context.Context, ask live.PollAsk) (PollsOut, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PollsOut{}, err
	}
	defer tx.Rollback()
	page, _, err := s.enter(ctx, tx, ask)
	if err != nil {
		return PollsOut{}, err
	}
	polls, err := pollsOf(ctx, tx, page)
	if err != nil {
		return PollsOut{}, err
	}
	now := s.now()
	out := PollsOut{Now: now.Unix(), Help: s.origin + "/help/doc-blocks"}
	if out.Polls, err = s.resultsOf(ctx, tx, page, polls, ask, now); err != nil {
		return PollsOut{}, err
	}
	return out, nil
}

// Act votes, or for an editor tells about or clears the votes of one poll.
func (s *Polls) Act(ctx context.Context, ask live.PollAsk, act live.PollAct) (any, error) {
	if act.Act == "clear" && len(act.Next) > 0 && !isNull(act.Next) {
		return s.replace(ctx, ask, act)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	page, role, err := s.enter(ctx, tx, ask)
	if err != nil {
		return nil, err
	}
	p, err := storedPoll(ctx, tx, page, act.Block)
	if err != nil {
		return nil, err
	}
	switch {
	case act.Act != "vote" && role < int(pages.RoleEdit):
		return nil, pages.ErrForbidden
	case act.Act == "held":
		return s.standing(ctx, tx, page, act)
	case act.Act == "clear":
		return s.clear(ctx, tx, page, p, ask.UID, act)
	case act.Act != "vote":
		return nil, refusePoll(act.Block, errPollShape)
	case p == nil:
		return nil, refusePoll(act.Block, errPollGone)
	}
	now := s.now()
	picks := slices.Compact(slices.Sorted(slices.Values(act.Choices)))
	switch {
	case p.closed(now):
		return nil, refusePoll(act.Block, errPollClosed)
	case len(picks) > 0 && !p.is(act.Poll):
		return nil, refusePoll(act.Block, errPollChanged)
	case p.Multi == 0 && len(picks) > 1:
		return nil, refusePoll(act.Block, errPollOne)
	case slices.ContainsFunc(picks, func(c string) bool { return !p.has(c) }):
		return nil, refusePoll(act.Block, errPollChoice)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM poll_votes WHERE user_id = ? AND page_id = ? AND block_id = ?`, ask.UID, page, act.Block); err != nil {
		return nil, err
	}
	if len(picks) > 0 {
		if err := startTerms(ctx, tx, page, act.Block, p); err != nil {
			return nil, err
		}
	}
	for _, c := range picks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO poll_votes(page_id, block_id, choice_id, user_id, anon) VALUES (?, ?, ?, ?, ?)`, page, act.Block, c, ask.UID, p.Anon); err != nil {
			return nil, err
		}
	}
	out, err := s.resultsOf(ctx, tx, page, map[string]*Poll{act.Block: p}, live.PollAsk{UID: ask.UID}, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.tell(page, func(uid int64) bool { return uid == ask.UID })
	s.changed(page, act.Block)
	return out[act.Block], nil
}

// PollStanding tells an editor whether a poll has votes, whether Next could be saved beside them, and which votes a clear would be about.
type PollStanding struct {
	Held  bool   `json:"held"`
	Fits  bool   `json:"fits"`
	Round string `json:"round,omitempty"`
}

func (s *Polls) standing(ctx context.Context, tx *sql.Tx, page string, act live.PollAct) (any, error) {
	terms, err := termsOf(ctx, tx, page, act.Block)
	if err != nil {
		return nil, err
	}
	t := terms[act.Block]
	if t == nil {
		return PollStanding{Fits: true}, nil
	}
	next, err := decodePoll(act.Next)
	return PollStanding{Held: true, Round: t.round, Fits: err == nil && t.takes(next.clean(), s.now())}, nil
}

func (s *Polls) clear(ctx context.Context, tx *sql.Tx, page string, p *Poll, uid int64, act live.PollAct) (any, error) {
	if err := pages.CheckUnlocked(ctx, tx, page); errors.Is(err, pages.ErrLocked) {
		return nil, &live.RefusedError{IDs: []string{act.Block}, Reason: err.Error(), Locked: true}
	} else if err != nil {
		return nil, err
	}
	terms, err := termsOf(ctx, tx, page, act.Block)
	if err != nil {
		return nil, err
	}
	if t := terms[act.Block]; t == nil || t.round != act.Round || p != nil && !p.is(act.Poll) {
		return nil, refusePoll(act.Block, errPollChanged)
	}
	if err := dropTerms(ctx, tx, page, act.Block, uid, s.now()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.Cleared(page)
	return PollStanding{Fits: true}, nil
}

// replace clears the votes of the round the author saw and saves the new poll in one write; a repeat finds another poll or another round.
func (s *Polls) replace(ctx context.Context, ask live.PollAsk, act live.PollAct) (any, error) {
	if ask.Source != "" {
		return nil, pages.ErrForbidden
	}
	ctx = context.WithValue(ctx, clearing{}, clearVotes{blocks: []string{act.Block}, round: act.Round, bound: true})
	_, err := s.write(ctx, ask.UID, ask.Page, Kind.Name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		blocks := Load(recs).Blocks()
		i := slices.IndexFunc(blocks, func(b Block) bool { return b.ID == act.Block && b.Poll != nil })
		if i < 0 {
			return nil, refusePoll(act.Block, errPollGone)
		}
		if !blocks[i].Poll.is(act.Poll) {
			return nil, refusePoll(act.Block, errPollChanged)
		}
		return []live.Op{{Op: "patch", Coll: "blocks", ID: act.Block, Fields: map[string]json.RawMessage{"poll": act.Next}}}, nil
	})
	if err != nil {
		return nil, err
	}
	s.Cleared(ask.Page)
	return PollStanding{Fits: true}, nil
}

// Cleared tells the open pages that votes of page are gone.
func (s *Polls) Cleared(page string) { s.tell(page, func(int64) bool { return true }) }

func refusePoll(block string, err error) error {
	return &live.RefusedError{IDs: []string{block}, Reason: err.Error()}
}

const pollRole = `SELECT COALESCE(max(a.rank), 0) FROM page_access a JOIN users m ON m.id = a.user_id JOIN pages p ON p.id = a.page_id
	WHERE a.page_id = ?1 AND a.user_id = ?2 AND p.deleted_at IS NULL AND p.live_kind = ?3
		AND (m.email = ?4 OR m.email IN (SELECT email FROM allowed_emails) OR m.id IN (SELECT user_id FROM guest_users))`

// enter names the page whose polls are meant and what the asker may do there, as the database stands inside tx.
func (s *Polls) enter(ctx context.Context, tx *sql.Tx, ask live.PollAsk) (page string, role int, err error) {
	if ask.Public {
		if ask.Source != "" && ask.Source != ask.Page {
			return "", 0, pages.ErrNotFound
		}
		return ask.Page, 0, nil
	}
	enter := func(id string) (role int, err error) {
		if err = tx.QueryRowContext(ctx, pollRole, id, ask.UID, Kind.Name, s.admin).Scan(&role); err == nil && role < int(pages.RoleView) {
			err = pages.ErrNotFound
		}
		return role, err
	}
	if role, err = enter(ask.Page); err != nil || ask.Source == "" || ask.Source == ask.Page {
		return ask.Page, role, err
	}
	var shown bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM live_records WHERE page_id = ? AND coll = 'blocks' AND deleted = 0 AND instr(data, ?) > 0
		AND CASE WHEN json_valid(data) THEN json_extract(data, '$.page') = ? AND json_extract(data, '$.block') <> '' END)`, ask.Page, ask.Source, ask.Source).Scan(&shown)
	if err != nil {
		return "", 0, err
	}
	if !shown {
		return "", 0, pages.ErrNotFound
	}
	role, err = enter(ask.Source)
	return ask.Source, role, err
}

func pollsOf(ctx context.Context, tx *sql.Tx, page string) (map[string]*Poll, error) {
	rs, err := tx.QueryContext(ctx, `SELECT id, data FROM live_records WHERE page_id = ? AND coll = 'blocks' AND deleted = 0 AND instr(data, '"poll"') > 0`, page)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]*Poll{}
	for rs.Next() {
		var id, data string
		if err := rs.Scan(&id, &data); err != nil {
			return nil, err
		}
		if b, ok := decodeBlock(json.RawMessage(data)); ok && b.Poll != nil {
			out[id] = b.Poll
		}
	}
	return out, rs.Err()
}

func storedPoll(ctx context.Context, tx *sql.Tx, page, block string) (*Poll, error) {
	var data string
	err := tx.QueryRowContext(ctx, `SELECT data FROM live_records WHERE page_id = ? AND coll = 'blocks' AND id = ? AND deleted = 0`, page, block).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	b, _ := decodeBlock(json.RawMessage(data))
	return b.Poll, err
}

// changed tells the open pages that results may be new, at most once in s.every. The signal carries no numbers and no name, and goes only
// to readers who may see results, so an open page of anyone else does not learn that somebody voted.
func (s *Polls) changed(page, block string) {
	s.mu.Lock()
	if s.dirty[page] == nil {
		s.dirty[page] = map[string]bool{}
	}
	s.dirty[page][block] = true
	held := s.held[page]
	s.held[page] = true
	s.mu.Unlock()
	if !held {
		time.AfterFunc(s.every/4, func() { s.signal(page) })
	}
}

func (s *Polls) signal(page string) {
	s.mu.Lock()
	blocks := s.dirty[page]
	if delete(s.dirty, page); len(blocks) == 0 {
		delete(s.held, page)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if all, public, voters, err := s.audience(ctx, page, blocks); err == nil {
		s.tell(page, func(uid int64) bool { return all || voters[uid] })
		if public {
			s.hub.PublishPublic(page, live.Event{Name: pollEvent, Data: []byte("{}")})
		}
	}
	time.AfterFunc(s.every, func() { s.signal(page) })
}

func (s *Polls) audience(ctx context.Context, page string, blocks map[string]bool) (all, public bool, voters map[int64]bool, err error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, false, nil, err
	}
	defer tx.Rollback()
	voters = map[int64]bool{}
	polls, err := pollsOf(ctx, tx, page)
	if err != nil {
		return false, false, nil, err
	}
	now := s.now()
	var ids []string
	for id := range blocks {
		p := polls[id]
		if p == nil {
			continue
		}
		all = all || p.shows(false, false, now)
		public = public || p.shows(false, true, now)
		if p.shows(true, false, now) {
			ids = append(ids, id)
		}
	}
	err = eachOf(ctx, tx, ids, func(_, _ string, uid int) { voters[int64(uid)] = true },
		`SELECT DISTINCT '', '', user_id FROM poll_votes WHERE page_id = ? AND block_id IN (SELECT value FROM json_each(?))`, page)
	return all, public, voters, err
}

func (s *Polls) tell(page string, want func(uid int64) bool) {
	ev := live.Event{Name: pollEvent, Data: []byte("{}")}
	s.hub.PublishTo(page, ev, want)
	for _, key := range s.watching(page) {
		if host, uid, ok := readerOf(key); ok && want(uid) {
			ev.To = uid
			s.hub.Publish(host, ev)
		}
	}
}

func readerOf(key string) (page string, uid int64, ok bool) {
	page, id, ok := strings.Cut(key, "|")
	uid, err := strconv.ParseInt(id, 10, 64)
	return page, uid, ok && err == nil && uid > 0
}

package pages

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

const (
	noticeHour    = 8
	maxReadPicks  = 500
	maxReadRounds = 50
	maxDayRounds  = 3
	maxToRead     = 200
)

// ErrReadReplaced means a newer request took the place of the round that was shown.
var ErrReadReplaced = errors.New("read round replaced")

// ReadAsk says who is asked to confirm that they read a page: everyone with access, or the named people and groups. Due
// is a YYYY-MM-DD day, or empty.
type ReadAsk struct {
	Everyone bool
	Emails   []string
	Groups   []int64
	Due      string
}

// ReadRound is one request to confirm reading. Done and Total count the people who can open the page now, Lost those who
// cannot; they stay zero for a reader, whose own answer is ConfirmedAt.
type ReadRound struct {
	id                int64
	PageID, PageTitle string
	Number            int
	AskerID           int64
	Asker, Due        string
	Version           int
	CreatedAt         time.Time
	ChangedAt         time.Time
	ConfirmedAt       time.Time
	Overdue           bool
	RemindedToday     bool
	Done, Total, Lost int
	LeftOut           int
}

// Reader is a person on a round's fixed list.
type Reader struct {
	ID          int64
	Name, Email string
	ConfirmedAt time.Time
	Lost        bool
}

// State is "lost" without access to the page, else "read" or "waiting".
func (r Reader) State() string {
	switch {
	case r.Lost:
		return "lost"
	case r.ConfirmedAt.IsZero():
		return "waiting"
	}
	return "read"
}

// ReadReport is one round with the names of its people, and up to 50 rounds its reader may choose from, newest first. Older
// is the number of the next round before them, or 0; Newer says that later rounds were left out.
type ReadReport struct {
	ReadRound
	People    []Reader
	Rounds    []ReadRound
	Older     int
	Newer     bool
	Latest    bool
	CanRemind bool
}

// ReadState is what a page shows u about requests to confirm reading; Mine is the latest round when u is on its list.
type ReadState struct {
	CanAsk, CanSee bool
	Mine           *ReadRound
}

// ReadEvent tells people about a request, or reminds them of it; ActorID is 0 for the automatic reminder.
type ReadEvent struct {
	PageID   string
	ActorID  int64
	Users    []int64
	Reminder bool
}

// OnRead registers fn to tell people about a request to confirm reading, or to remind them; when it fails, that day's
// notice stays free for another try.
func (s *Service) OnRead(fn func(ReadEvent) error) { s.onRead = fn }

func (s *Service) today() string { return s.now().Local().Format(time.DateOnly) }

const readChangedAt = `max(r.changed_at,
	COALESCE((SELECT max(v.created_at) FROM page_versions v WHERE v.page_id = r.page_id AND v.version > r.version), 0),
	COALESCE((SELECT max(l.updated_at) FROM live_records l WHERE l.page_id = r.page_id AND l.seq > max(r.seq, 1)
		AND l.updated_by <> 0 AND l.coll NOT IN ('comments', 'votes', 'retro', 'sys')), 0))`

const latestRound = `r.round = (SELECT max(n.round) FROM read_rounds n WHERE n.page_id = r.page_id)`

// ReadStands is the SQL condition on read_rounds r that a confirmation still counts: it answers the latest request, and the
// page has not changed since.
const ReadStands = latestRound + ` AND ` + readChangedAt + ` = 0`

const pageReaders = `SELECT a.user_id FROM page_access a JOIN users m ON m.id = a.user_id
	WHERE a.page_id = ? AND (m.email = ? OR m.email IN (SELECT email FROM allowed_emails))`

func (s *Service) readPage(ctx context.Context, u auth.User, id string, min Role) (Page, error) {
	if u.External {
		return Page{}, ErrNotFound
	}
	p, err := s.authorize(ctx, u, id, min)
	if err == nil && p.DeletedAt != nil {
		err = ErrNotFound
	}
	return p, err
}

func (s *Service) validDue(due string) (string, error) {
	if due = strings.TrimSpace(due); due == "" {
		return "", nil
	}
	if _, err := time.Parse(time.DateOnly, due); err != nil {
		return "", i18n.Wrap(ErrInvalid, "ngày không hợp lệ")
	}
	if due < s.today() {
		return "", i18n.Wrap(ErrInvalid, "ngày phải từ hôm nay trở đi")
	}
	return due, nil
}

func (s *Service) pageMembers(ctx context.Context, pageID string) ([]Reader, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.name, u.email FROM users u WHERE u.id IN (`+pageReaders+`)
		ORDER BY COALESCE(NULLIF(u.name, ''), u.email) COLLATE NOCASE, u.id`, pageID, s.users.AdminEmail())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reader
	for rows.Next() {
		var p Reader
		if err := rows.Scan(&p.ID, &p.Name, &p.Email); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ReadCandidates lists the members an editor may ask now: those who can open the page, without the editor.
func (s *Service) ReadCandidates(ctx context.Context, u auth.User, id string) ([]Reader, error) {
	if _, err := s.readPage(ctx, u, id, RoleEdit); err != nil {
		return nil, err
	}
	list, err := s.pageMembers(ctx, id)
	return slices.DeleteFunc(list, func(p Reader) bool { return p.ID == u.ID }), err
}

// AskRead starts a new round: the members among q who can open the page now, without u, are asked to confirm that they
// read its current state. Guests and people without access are only counted, in LeftOut. A page takes one round a day, or
// three when it changed after the one before.
func (s *Service) AskRead(ctx context.Context, u auth.User, id string, q ReadAsk) (ReadRound, error) {
	p, err := s.readPage(ctx, u, id, RoleEdit)
	if err != nil {
		return ReadRound{}, err
	}
	due, err := s.validDue(q.Due)
	if err != nil {
		return ReadRound{}, err
	}
	if len(q.Emails)+len(q.Groups) > maxReadPicks {
		return ReadRound{}, i18n.Wrap(ErrInvalid, "chọn tối đa {0} người và nhóm", maxReadPicks)
	}
	emails := []string{}
	for _, e := range q.Emails {
		emails = append(emails, auth.NormalizeEmail(e))
	}
	who, err := json.Marshal(emails)
	if err != nil {
		return ReadRound{}, err
	}
	groups, err := json.Marshal(append([]int64{}, q.Groups...))
	if err != nil {
		return ReadRound{}, err
	}
	now := s.now()
	r := ReadRound{PageID: id, PageTitle: p.Title, AskerID: u.ID, Asker: cmp.Or(u.Name, u.Email), Due: due, CreatedAt: time.Unix(now.Unix(), 0).UTC(), RemindedToday: true}
	users, err := s.insertRound(ctx, &r, q.Everyone, string(who), string(groups))
	if err != nil {
		return ReadRound{}, err
	}
	s.audit(ctx, u.ID, "read_ask", id, map[string]any{"round": r.Number, "people": r.Total, "left_out": r.LeftOut, "due": due})
	if err := s.tellReaders(ctx, r.id, ReadEvent{PageID: id, ActorID: u.ID, Users: users}); err != nil {
		log.Printf("read request %s: %v", id, err)
		r.RemindedToday = false
	}
	return r, nil
}

func (s *Service) checkDayRounds(ctx context.Context, tx *sql.Tx, pageID string) error {
	n := s.now().Local()
	midnight := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, n.Location())
	var today int
	var changed int64
	if err := tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(max(CASE WHEN `+latestRound+` THEN `+readChangedAt+` END), 0)
		FROM read_rounds r WHERE r.page_id = ? AND r.created_at >= ?`, pageID, midnight.Unix()).Scan(&today, &changed); err != nil {
		return err
	}
	switch {
	case today >= maxDayRounds:
		return i18n.Wrap(ErrInvalid, "hôm nay trang này đã có {0} yêu cầu xác nhận, hãy gửi tiếp vào ngày mai", maxDayRounds)
	case today > 0 && changed == 0:
		return i18n.Wrap(ErrInvalid, "hôm nay đã gửi yêu cầu và trang chưa thay đổi từ đó; hãy gửi lại vào ngày mai hoặc sau khi sửa trang")
	}
	return nil
}

func (s *Service) insertRound(ctx context.Context, r *ReadRound, everyone bool, emails, groups string) ([]int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := s.checkDayRounds(ctx, tx, r.PageID); err != nil {
		return nil, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO read_rounds(page_id, round, asker_id, version, seq, due_day, reminded_day, created_at)
		SELECT p.id, COALESCE((SELECT max(round) FROM read_rounds WHERE page_id = p.id), 0) + 1, ?, p.current_version,
			COALESCE((SELECT seq FROM live_stores WHERE page_id = p.id), 0), ?, ?, ? FROM pages p WHERE p.id = ? AND p.deleted_at IS NULL
		RETURNING id, round, version`, r.AskerID, r.Due, s.today(), r.CreatedAt.Unix(), r.PageID).Scan(&r.id, &r.Number, &r.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `INSERT INTO read_recipients(round_id, user_id) SELECT ?, m.id FROM users m
		WHERE m.id IN (`+pageReaders+`) AND m.id <> ? AND (? OR m.email IN (SELECT value FROM json_each(?))
			OR m.id IN (SELECT user_id FROM user_group_members WHERE group_id IN (SELECT value FROM json_each(?))))
		RETURNING user_id`, r.id, r.PageID, s.users.AdminEmail(), r.AskerID, everyone, emails, groups)
	if err != nil {
		return nil, err
	}
	users, err := scanIDs(rows)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, i18n.Wrap(ErrInvalid, "không ai trong danh sách mở được trang này")
	}
	picked := `SELECT m.email FROM users m JOIN page_access a ON a.user_id = m.id WHERE ?1 AND a.page_id = ?2
			AND (m.id IN (SELECT user_id FROM guest_users) OR m.id IN (SELECT user_id FROM read_recipients WHERE round_id = ?7))
		UNION SELECT value FROM json_each(?3) WHERE NOT ?1
		UNION SELECT m.email FROM users m JOIN user_group_members g ON g.user_id = m.id WHERE NOT ?1 AND g.group_id IN (SELECT value FROM json_each(?4))`
	r.Total = len(users)
	err = tx.QueryRowContext(ctx, `UPDATE read_rounds SET left_out = (SELECT count(*) FROM (`+picked+`) x
		WHERE x.email <> (SELECT email FROM users WHERE id = ?5)) - ?6 WHERE id = ?7 RETURNING left_out`,
		everyone, r.PageID, emails, groups, r.AskerID, r.Total, r.id).Scan(&r.LeftOut)
	if err != nil {
		return nil, err
	}
	return users, tx.Commit()
}

func scanIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) tellReaders(ctx context.Context, roundID int64, ev ReadEvent) error {
	if s.onRead == nil {
		return nil
	}
	err := s.onRead(ev)
	if err != nil {
		_, undo := s.db.ExecContext(ctx, `UPDATE read_rounds SET reminded_day = '' WHERE id = ?`, roundID)
		err = errors.Join(err, undo)
	}
	return err
}

const readRoundCols = `r.id, r.page_id, p.title, r.round, r.asker_id, COALESCE(NULLIF(k.name, ''), k.email), r.due_day, r.version, r.created_at,
	` + readChangedAt + `, r.reminded_day, r.left_out`

const readRoundFrom = ` FROM read_rounds r JOIN pages p ON p.id = r.page_id JOIN users k ON k.id = r.asker_id`

func (s *Service) scanRound(row interface{ Scan(...any) error }, more ...any) (ReadRound, error) {
	var r ReadRound
	var created, changed int64
	var reminded string
	if err := row.Scan(append([]any{&r.id, &r.PageID, &r.PageTitle, &r.Number, &r.AskerID, &r.Asker, &r.Due, &r.Version, &created,
		&changed, &reminded, &r.LeftOut}, more...)...); err != nil {
		return ReadRound{}, err
	}
	today := s.today()
	r.CreatedAt, r.ChangedAt = time.Unix(created, 0).UTC(), unixTime(changed)
	r.RemindedToday, r.Overdue = reminded == today, r.Due != "" && r.Due < today
	return r, nil
}

func unixTime(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// ReadState loads what the page shows u, who can open it. A guest and a page in the trash have none.
func (s *Service) ReadState(ctx context.Context, u auth.User, id string) (ReadState, error) {
	p, err := s.readPage(ctx, u, id, RoleView)
	if err != nil {
		return ReadState{}, err
	}
	st := ReadState{CanAsk: p.MyRole >= RoleEdit}
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM read_rounds WHERE page_id = ? AND (? OR asker_id = ?))`,
		id, st.CanAsk, u.ID).Scan(&st.CanSee); err != nil {
		return ReadState{}, err
	}
	var confirmed int64
	mine, err := s.scanRound(s.db.QueryRowContext(ctx, `SELECT `+readRoundCols+`, COALESCE(c.confirmed_at, 0)`+readRoundFrom+`
		JOIN read_recipients c ON c.round_id = r.id AND c.user_id = ? WHERE r.page_id = ? AND `+latestRound, u.ID, id), &confirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return ReadState{}, err
	}
	mine.ConfirmedAt, mine.LeftOut = unixTime(confirmed), 0
	st.Mine = &mine
	return st, nil
}

// ReadRound returns a round with its people for an editor, or for its asker who can still open the page; number 0 is the
// newest one that u may see.
func (s *Service) ReadRound(ctx context.Context, u auth.User, id string, number int) (ReadReport, error) {
	p, err := s.readPage(ctx, u, id, RoleView)
	if err != nil {
		return ReadReport{}, err
	}
	edits := p.MyRole >= RoleEdit
	rounds, err := s.readRounds(ctx, id, edits, u.ID, 0)
	at := 0
	if err == nil && number != 0 {
		at = slices.IndexFunc(rounds, func(r ReadRound) bool { return r.Number == number })
	}
	windowed := at < 0 && number > 0 || at >= maxReadRounds
	if windowed {
		rounds, err = s.readRounds(ctx, id, edits, u.ID, number)
		at = slices.IndexFunc(rounds, func(r ReadRound) bool { return r.Number == number })
	}
	if err != nil {
		return ReadReport{}, err
	}
	if len(rounds) == 0 {
		if edits {
			return ReadReport{}, ErrNotFound
		}
		return ReadReport{}, ErrForbidden
	}
	if at < 0 {
		return ReadReport{}, ErrNotFound
	}
	out := ReadReport{ReadRound: rounds[at], Rounds: rounds, Newer: windowed}
	if len(rounds) > maxReadRounds {
		out.Rounds, out.Older = rounds[:maxReadRounds], rounds[maxReadRounds].Number
	}
	if out.People, err = s.readPeople(ctx, out.ReadRound); err != nil {
		return ReadReport{}, err
	}
	var newest int
	if err := s.db.QueryRowContext(ctx, `SELECT max(round) FROM read_rounds WHERE page_id = ?`, id).Scan(&newest); err != nil {
		return ReadReport{}, err
	}
	out.Latest = out.Number == newest
	out.CanRemind = out.Latest && !out.RemindedToday && out.Done < out.Total
	return out, nil
}

func (s *Service) readRounds(ctx context.Context, id string, all bool, askerID int64, from int) ([]ReadRound, error) {
	rows, err := s.db.QueryContext(ctx, `WITH readers(id) AS (`+pageReaders+`)
		SELECT `+readRoundCols+`, count(c.confirmed_at) FILTER (WHERE c.user_id IN readers),
			count(c.user_id) FILTER (WHERE c.user_id IN readers), count(c.user_id) FILTER (WHERE c.user_id NOT IN readers)`+readRoundFrom+`
		LEFT JOIN read_recipients c ON c.round_id = r.id
		WHERE r.page_id = ? AND (? OR r.asker_id = ?) AND (? = 0 OR r.round <= ?) GROUP BY r.id ORDER BY r.round DESC LIMIT ?`,
		id, s.users.AdminEmail(), id, all, askerID, from, from, maxReadRounds+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReadRound
	for rows.Next() {
		var done, total, lost int
		r, err := s.scanRound(rows, &done, &total, &lost)
		if err != nil {
			return nil, err
		}
		r.Done, r.Total, r.Lost = done, total, lost
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) readPeople(ctx context.Context, r ReadRound) ([]Reader, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.name, u.email, COALESCE(c.confirmed_at, 0), u.id NOT IN (`+pageReaders+`) AS lost
		FROM read_recipients c JOIN users u ON u.id = c.user_id WHERE c.round_id = ?
		ORDER BY lost, c.confirmed_at IS NOT NULL, COALESCE(NULLIF(u.name, ''), u.email) COLLATE NOCASE, u.id`, r.PageID, s.users.AdminEmail(), r.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reader
	for rows.Next() {
		var p Reader
		var confirmed int64
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &confirmed, &p.Lost); err != nil {
			return nil, err
		}
		p.ConfirmedAt = unixTime(confirmed)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ConfirmRead records once that u read the page as asked in the given round, which must still be the latest.
func (s *Service) ConfirmRead(ctx context.Context, u auth.User, id string, number int) error {
	if _, err := s.readPage(ctx, u, id, RoleView); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE read_recipients SET confirmed_at = ? WHERE user_id = ? AND confirmed_at IS NULL
		AND round_id = (SELECT r.id FROM read_rounds r WHERE r.page_id = ? AND r.round = ? AND `+latestRound+`)`, s.now().Unix(), u.ID, id, number)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		if err == nil {
			s.audit(ctx, u.ID, "read_confirm", id, map[string]any{"round": number})
		}
		return err
	}
	var latest bool
	err = s.db.QueryRowContext(ctx, `SELECT `+latestRound+` FROM read_rounds r JOIN read_recipients c ON c.round_id = r.id AND c.user_id = ?
		WHERE r.page_id = ? AND r.round = ?`, u.ID, id, number).Scan(&latest)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err == nil && !latest:
		return ErrReadReplaced
	}
	return err
}

// RemindRead tells the people of the latest round who can open the page and have not confirmed, at most once a day; the
// request itself is that day's notice.
func (s *Service) RemindRead(ctx context.Context, u auth.User, id string, number int) error {
	r, err := s.ReadRound(ctx, u, id, number)
	if err != nil {
		return err
	}
	if !r.Latest {
		return ErrReadReplaced
	}
	if r.Done == r.Total {
		return i18n.Wrap(ErrInvalid, "không còn ai cần nhắc")
	}
	sent, err := s.remind(ctx, r.ReadRound, u.ID, r.People)
	if err != nil {
		return err
	}
	if !sent {
		return i18n.Wrap(ErrInvalid, "hôm nay đã gửi thông báo rồi, mỗi ngày chỉ nhắc một lần")
	}
	s.audit(ctx, u.ID, "read_remind", id, map[string]any{"round": r.Number, "people": r.Total - r.Done})
	return nil
}

func (s *Service) remind(ctx context.Context, r ReadRound, actorID int64, people []Reader) (bool, error) {
	var waiting []int64
	for _, p := range people {
		if p.State() == "waiting" {
			waiting = append(waiting, p.ID)
		}
	}
	if len(waiting) == 0 {
		return false, nil
	}
	today := s.today()
	res, err := s.db.ExecContext(ctx, `UPDATE read_rounds AS r SET reminded_day = ? WHERE r.id = ? AND r.reminded_day <> ? AND `+latestRound, today, r.id, today)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	return true, s.tellReaders(ctx, r.id, ReadEvent{PageID: r.PageID, ActorID: actorID, Users: waiting, Reminder: true})
}

// SweepReads keeps when a page changed after its latest request, before old records are cleaned up, and sends the
// automatic reminder of rounds that are due today.
func (s *Service) SweepReads(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE read_rounds AS r SET changed_at = `+readChangedAt+` WHERE r.changed_at = 0 AND `+latestRound+` AND `+readChangedAt+` > 0`); err != nil {
		return err
	}
	if s.now().Local().Hour() < noticeHour {
		return nil
	}
	today := s.today()
	rows, err := s.db.QueryContext(ctx, `SELECT `+readRoundCols+readRoundFrom+` WHERE r.due_day = ? AND r.reminded_day <> ? AND p.deleted_at IS NULL AND `+latestRound,
		today, today)
	if err != nil {
		return err
	}
	var due []ReadRound
	for rows.Next() {
		r, err := s.scanRound(rows)
		if err != nil {
			rows.Close()
			return err
		}
		due = append(due, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var untold []error
	for _, r := range due {
		people, err := s.readPeople(ctx, r)
		if err != nil {
			return err
		}
		if _, err := s.remind(ctx, r, 0, people); err != nil {
			untold = append(untold, err)
		}
	}
	return errors.Join(untold...)
}

// ToRead lists the latest rounds that wait for u's confirmation, the nearest due day first.
func (s *Service) ToRead(ctx context.Context, u auth.User) ([]ReadRound, error) {
	if u.External {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+readRoundCols+readRoundFrom+` JOIN read_recipients c ON c.round_id = r.id AND c.user_id = ?1 AND c.confirmed_at IS NULL
		WHERE p.deleted_at IS NULL AND `+latestRound+` AND r.page_id IN (SELECT page_id FROM page_access WHERE user_id = ?1)
			AND EXISTS (SELECT 1 FROM users m WHERE m.id = ?1 AND (m.email = ?2 OR m.email IN (SELECT email FROM allowed_emails)))
		ORDER BY r.due_day = '', r.due_day, r.id LIMIT ?3`, u.ID, s.users.AdminEmail(), maxToRead)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReadRound
	for rows.Next() {
		r, err := s.scanRound(rows)
		if err != nil {
			return nil, err
		}
		r.LeftOut = 0
		out = append(out, r)
	}
	return out, rows.Err()
}

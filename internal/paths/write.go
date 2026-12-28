package paths

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// ErrStale means that the path was changed since the version the caller read.
var ErrStale = errors.New("reading path changed meanwhile")

// StepInput names a step that is already there by ID, or a new one by PageID. A nil Note or Quiz keeps what is there.
type StepInput struct {
	ID     string  `json:"id,omitempty" jsonschema:"a step that is already on the path"`
	PageID string  `json:"page_id,omitempty" jsonschema:"for a new step: a page the user can open"`
	Note   *string `json:"note,omitempty" jsonschema:"plain text; leave out to keep it"`
	Quiz   *bool   `json:"quiz,omitempty" jsonschema:"the step is done only by passing the quiz of this form"`
}

// Input is a new path. Workspace 0 is the whole team; it never changes afterwards.
type Input struct {
	Title, Note string
	Workspace   int64
	Steps       []StepInput
}

// Patch changes the fields that are set. Steps is the whole list in its new order: what it leaves out goes away. With
// Version it changes nothing once the path has another version.
type Patch struct {
	Title, Note *string
	Steps       []StepInput
	Version     *int64
}

func (s *Service) inTx(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) audit(ctx context.Context, u auth.User, action string, p Path) {
	details := map[string]any{"id": p.ID}
	if p.WorkspaceID != 0 {
		details["workspace"] = p.WorkspaceID
	} else {
		details["name"] = p.Title
	}
	s.d.Audit(ctx, u.ID, action, "", details)
}

func cleanText(s string, most int, lines bool) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !lines {
		s = strings.Join(strings.Fields(s), " ")
	}
	hidden := func(r rune) bool { return !unicode.IsGraphic(r) && r != '\u200d' && (!lines || r != '\n' && r != '\t') }
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, hidden)
}

func cleanNote(s string) (string, error) {
	s, ok := cleanText(s, MaxNote, true)
	if !ok {
		return "", i18n.Wrap(pages.ErrInvalid, "ghi chú dài tối đa {0} ký tự, không có ký tự ẩn", MaxNote)
	}
	return s, nil
}

func clean(p *Path) (err error) {
	var ok bool
	if p.Title, ok = cleanText(p.Title, MaxTitle, false); !ok || p.Title == "" {
		return i18n.Wrap(pages.ErrInvalid, "tên lộ trình phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxTitle)
	}
	p.Note, err = cleanNote(p.Note)
	return err
}

func locked() error {
	return i18n.Wrap(pages.ErrInvalid, "bạn chưa mở được trang này")
}

// Create adds a path without people.
func (s *Service) Create(ctx context.Context, u auth.User, in Input) (Path, error) {
	p := Path{ID: rand.Text(), Title: in.Title, Note: in.Note, WorkspaceID: in.Workspace}
	if err := clean(&p); err != nil {
		return Path{}, err
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		self, err := s.d.Events.Eligible(ctx, tx, in.Workspace, []int64{u.ID})
		if err != nil || u.External || len(self) == 0 {
			return cmp.Or(err, error(pages.ErrNotFound))
		}
		var own int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM paths WHERE author_id = ?`, u.ID).Scan(&own); err != nil {
			return err
		}
		if own >= MaxOwn {
			return i18n.Wrap(pages.ErrInvalid, "bạn đã tạo {0} lộ trình, hãy xoá bớt", MaxOwn)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO paths(id, workspace_id, title, note, author_id, created_at) VALUES (?, NULLIF(?, 0), ?, ?, ?, ?)`,
			p.ID, p.WorkspaceID, p.Title, p.Note, u.ID, s.d.Now().Unix()); err != nil {
			return err
		}
		return s.setSteps(ctx, tx, u, p, in.Steps)
	})
	if err != nil {
		return Path{}, err
	}
	s.audit(ctx, u, "path_add", p)
	return s.Get(ctx, u, p.ID)
}

// Update changes the name, the note and the steps of a path. Ticks stay with their steps, also when these move.
func (s *Service) Update(ctx context.Context, u auth.User, id string, in Patch) (Path, error) {
	var p Path
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = s.one(ctx, tx, u, id); err != nil {
			return err
		}
		if !p.CanEdit {
			return pages.ErrForbidden
		}
		if in.Version != nil && *in.Version != p.Version {
			return ErrStale
		}
		if in.Title != nil {
			p.Title = *in.Title
		}
		if in.Note != nil {
			p.Note = *in.Note
		}
		if err := clean(&p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE paths SET title = ?, note = ?, version = version + 1 WHERE id = ?`, p.Title, p.Note, id); err != nil {
			return err
		}
		if in.Steps == nil {
			return nil
		}
		return s.setSteps(ctx, tx, u, p, in.Steps)
	})
	if err != nil {
		return Path{}, err
	}
	s.audit(ctx, u, "path_edit", p)
	return s.Get(ctx, u, id)
}

type newStep struct {
	id, page, note string
	quiz           bool
	added          bool
}

func (s *Service) setSteps(ctx context.Context, tx *sql.Tx, u auth.User, p Path, in []StepInput) error {
	if len(in) > MaxSteps {
		return i18n.Wrap(pages.ErrInvalid, "mỗi lộ trình có tối đa {0} bước", MaxSteps)
	}
	var keep []string
	steps := make([]newStep, 0, len(in))
	for _, x := range in {
		step, err := s.planStep(ctx, tx, u, p, x)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(steps, func(y newStep) bool { return y.id == step.id || step.page != "" && y.page == step.page }) {
			return i18n.Wrap(pages.ErrInvalid, "mỗi trang chỉ nằm một lần trong lộ trình")
		}
		steps, keep = append(steps, step), append(keep, step.id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM path_steps WHERE path_id = ? AND id NOT IN (SELECT value FROM json_each(?))`, p.ID, list(keep)); err != nil {
		return err
	}
	now := s.d.Now().Unix()
	for i, x := range steps {
		var err error
		switch {
		case x.added:
			_, err = tx.ExecContext(ctx, `INSERT INTO path_steps(id, path_id, pos, page_id, note, quiz, since) VALUES (?, ?, ?, ?, ?, ?, ?)`, x.id, p.ID, i, x.page, x.note, x.quiz, now)
		case x.page == "":
			_, err = tx.ExecContext(ctx, `UPDATE path_steps SET pos = ? WHERE id = ?`, i, x.id)
		default:
			_, err = tx.ExecContext(ctx, `UPDATE path_steps SET pos = ?1, note = ?2, quiz = ?3, since = CASE WHEN ?3 > quiz THEN ?4 ELSE since END WHERE id = ?5`, i, x.note, x.quiz, now, x.id)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) planStep(ctx context.Context, tx *sql.Tx, u auth.User, p Path, in StepInput) (newStep, error) {
	var now Step
	step := newStep{id: in.ID, added: in.ID == ""}
	if step.added {
		id, err := canOpen(ctx, tx, u, in.PageID)
		if err != nil {
			return newStep{}, err
		}
		step.id, step.page = rand.Text(), id
	} else {
		i := slices.IndexFunc(p.Steps, func(x Step) bool { return x.ID == in.ID })
		if i < 0 || in.PageID != "" {
			return newStep{}, i18n.Wrap(pages.ErrInvalid, "mỗi bước cần mã của một bước đã có, hoặc một trang mới")
		}
		if now = p.Steps[i]; !now.Open {
			if in.Note != nil || in.Quiz != nil {
				return newStep{}, locked()
			}
			return step, nil
		}
		step.page, step.note, step.quiz = now.PageID, now.Note, now.Quiz
	}
	if in.Note != nil {
		note, err := cleanNote(*in.Note)
		if err != nil {
			return newStep{}, err
		}
		step.note = note
	}
	if in.Quiz != nil {
		step.quiz = *in.Quiz
	}
	if step.quiz && !now.Quiz {
		var marks bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM form_quizzes z JOIN pages g ON g.id = z.form_id WHERE z.form_id = ? AND z.is_on = 1 AND g.live_kind = 'form')`, step.page).Scan(&marks); err != nil {
			return newStep{}, err
		}
		if !marks {
			return newStep{}, i18n.Wrap(pages.ErrInvalid, "chỉ biểu mẫu đang bật chấm điểm mới làm bước phải đạt bài được")
		}
	}
	return step, nil
}

func canOpen(ctx context.Context, tx *sql.Tx, u auth.User, page string) (id string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT p.id FROM pages p WHERE p.id = ? AND p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?)`, page, u.ID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", locked()
	}
	return id, err
}

// Delete removes a path with its progress. Only its author and administrators do it.
func (s *Service) Delete(ctx context.Context, u auth.User, id string) error {
	var p Path
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = s.one(ctx, tx, u, id); err != nil {
			return err
		}
		if !p.CanDelete {
			return pages.ErrForbidden
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM paths WHERE id = ?`, id)
		return err
	})
	if err == nil {
		s.audit(ctx, u, "path_delete", p)
	}
	return err
}

// SetLeads names who is in charge next to the author: they see everyone's progress, assign people and edit the path. Only
// the author does it, or an administrator once the author has left; those an administrator names see progress from then on.
func (s *Service) SetLeads(ctx context.Context, u auth.User, id string, people []int64) error {
	var p Path
	people = slices.Clone(people)
	slices.Sort(people)
	people = slices.Compact(people)
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = s.one(ctx, tx, u, id); err != nil {
			return err
		}
		if !p.CanLead {
			return pages.ErrForbidden
		}
		people = slices.DeleteFunc(people, func(x int64) bool { return x == p.authorID })
		found, err := s.d.Events.Eligible(ctx, tx, p.WorkspaceID, people)
		if err != nil {
			return err
		}
		if len(people) > MaxLeads || len(found) != len(people) {
			return i18n.Wrap(pages.ErrInvalid, "chọn tối đa {0} người phụ trách, trong số người thấy được lộ trình", MaxLeads)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM path_leads WHERE path_id = ? AND user_id NOT IN (SELECT value FROM json_each(?))`, id, list(people)); err != nil {
			return err
		}
		var since int64
		if p.authorID != u.ID {
			since = s.d.Now().Unix()
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO path_leads(path_id, user_id, since) SELECT ?, value, ? FROM json_each(?) WHERE 1 ON CONFLICT DO NOTHING`, id, since, list(people))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE paths SET version = version + 1 WHERE id = ?`, id)
		return err
	})
	if err == nil {
		s.audit(ctx, u, "path_lead", p)
	}
	return err
}

// AssignInput says who is put on a path: people, and the members a group has at this moment. Due is a YYYY-MM-DD day; an
// empty one leaves the day of those who are on the path already, unless NoDue takes it away. Confirm agrees to people who cannot open some steps.
type AssignInput struct {
	People  []int64
	Groups  []int64
	Due     string
	NoDue   bool
	Confirm bool
}

// Blocked is a step the author can open and the named people cannot.
type Blocked struct {
	Step   string   `json:"step"`
	People []string `json:"people"`
}

// Assigned is what came of AssignInput. Unless Done, nobody was put on the path because of Blocked. LeftOut counts members
// of the groups who cannot see the path.
type Assigned struct {
	Done    bool      `json:"done" jsonschema:"false: nothing changed yet, since some people cannot open the steps in blocked; ask the user, then send it again with confirm"`
	Added   int       `json:"added" jsonschema:"people who were not on the path before"`
	LeftOut int       `json:"left_out" jsonschema:"members of the groups who cannot see the path and are not put on it"`
	Blocked []Blocked `json:"blocked" jsonschema:"steps the user can open and these people cannot"`
}

func (s *Service) validDue(due string) error {
	if due == "" {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, due); err != nil || due < s.Today() || due > s.LastDay() {
		return i18n.Wrap(pages.ErrInvalid, "ngày phải từ hôm nay tới {0} ngày nữa", MaxAhead)
	}
	return nil
}

const remindHour = 8

func (s *Service) remindAt(due string) sql.NullInt64 {
	now := s.d.Now()
	day, err := time.ParseInLocation(time.DateOnly, due, now.Location())
	if err != nil {
		return sql.NullInt64{}
	}
	at := time.Date(day.Year(), day.Month(), day.Day()-1, remindHour, 0, 0, 0, now.Location())
	return sql.NullInt64{Int64: at.Unix(), Valid: at.After(now)}
}

type pick struct{ user, group int64 }

func (s *Service) picked(ctx context.Context, tx *sql.Tx, p Path, in AssignInput) (picks []pick, users []int64, leftOut int, err error) {
	direct, err := s.d.Events.Eligible(ctx, tx, p.WorkspaceID, in.People)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, id := range in.People {
		if !slices.Contains(direct, id) {
			return nil, nil, 0, i18n.Wrap(pages.ErrInvalid, "chỉ giao được cho người thấy lộ trình: thành viên của đội, hoặc của không gian chứa lộ trình")
		}
	}
	for _, id := range direct {
		picks = append(picks, pick{user: id})
	}
	members, err := rowsOf(ctx, tx, func(rows *sql.Rows) (x pick, err error) { return x, rows.Scan(&x.user, &x.group) },
		`SELECT user_id, group_id FROM user_group_members WHERE group_id IN (SELECT value FROM json_each(?)) ORDER BY user_id, group_id`, list(in.Groups))
	if err != nil {
		return nil, nil, 0, err
	}
	var inGroups []int64
	for _, m := range members {
		inGroups = append(inGroups, m.user)
	}
	inGroups = slices.Compact(inGroups)
	able, err := s.d.Events.Eligible(ctx, tx, p.WorkspaceID, inGroups)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, m := range members {
		if slices.Contains(able, m.user) {
			picks = append(picks, m)
		}
	}
	users = slices.Concat(direct, able)
	slices.Sort(users)
	return picks, slices.Compact(users), len(inGroups) - len(able), nil
}

// Assign puts people on a path and tells those who were not on it. It first says who cannot open which step, among the
// steps u can open, and does nothing until that is confirmed.
func (s *Service) Assign(ctx context.Context, u auth.User, id string, in AssignInput) (Assigned, error) {
	out := Assigned{Blocked: []Blocked{}}
	in.Due = strings.TrimSpace(in.Due)
	if err := s.validDue(in.Due); err != nil {
		return out, err
	}
	if in.NoDue && in.Due != "" {
		return out, i18n.Wrap(pages.ErrInvalid, "hãy chọn một ngày, hoặc bỏ hạn")
	}
	if len(in.People)+len(in.Groups) == 0 || len(in.People)+len(in.Groups) > MaxPeople {
		return out, i18n.Wrap(pages.ErrInvalid, "chọn từ 1 đến {0} người và nhóm", MaxPeople)
	}
	var p Path
	var notes []notify.Note
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = s.one(ctx, tx, u, id); err != nil {
			return err
		}
		if !p.CanManage {
			return pages.ErrForbidden
		}
		if len(p.Steps) == 0 {
			return i18n.Wrap(pages.ErrInvalid, "hãy thêm ít nhất một bước trước khi giao")
		}
		picks, users, leftOut, err := s.picked(ctx, tx, p, in)
		if err != nil {
			return err
		}
		if out.LeftOut = leftOut; len(users) == 0 {
			return i18n.Wrap(pages.ErrInvalid, "không ai trong nhóm đã chọn thấy được lộ trình này")
		}
		if out.Blocked, err = blocked(ctx, tx, p, users); err != nil || len(out.Blocked) > 0 && !in.Confirm {
			return err
		}
		added, err := s.put(ctx, tx, p, picks, users, in)
		if err != nil {
			return err
		}
		out.Done, out.Added = true, len(added)
		notes, err = s.tell(ctx, tx, u, p, added, in.Due)
		return err
	})
	if err != nil {
		return Assigned{Blocked: []Blocked{}}, err
	}
	if out.Done {
		s.audit(ctx, u, "path_assign", p)
	}
	s.push(notes)
	return out, nil
}

func blocked(ctx context.Context, tx *sql.Tx, p Path, users []int64) ([]Blocked, error) {
	people, err := rowsOf(ctx, tx, scanPerson, `SELECT id, COALESCE(NULLIF(name, ''), email), email FROM users WHERE id IN (SELECT value FROM json_each(?)) ORDER BY 2 COLLATE NOCASE, 3`, list(users))
	if err != nil {
		return nil, err
	}
	open, err := openTo(ctx, tx, users, []string{p.ID})
	if err != nil {
		return nil, err
	}
	out := []Blocked{}
	for _, step := range p.Steps {
		if !step.Open {
			continue
		}
		b := Blocked{Step: step.Title}
		for _, x := range people {
			if _, ok := open[x.ID][step.ID]; !ok {
				b.People = append(b.People, x.Name)
			}
		}
		if len(b.People) > 0 {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *Service) put(ctx context.Context, tx *sql.Tx, p Path, picks []pick, users []int64, in AssignInput) (added []int64, err error) {
	due, remind := in.Due, s.remindAt(in.Due)
	for _, id := range users {
		res, err := tx.ExecContext(ctx, `INSERT INTO path_people(path_id, user_id, due, remind_at, since) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, p.ID, id, due, remind, s.d.Now().Unix())
		if err != nil {
			return nil, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n == 1 {
			added = append(added, id)
		} else if due != "" || in.NoDue {
			if _, err := tx.ExecContext(ctx, `UPDATE path_people SET due = ?1, remind_at = ?2 WHERE path_id = ?3 AND user_id = ?4 AND due <> ?1`, due, remind, p.ID, id); err != nil {
				return nil, err
			}
		}
	}
	for _, x := range picks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO path_reasons(path_id, user_id, group_id) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, p.ID, x.user, x.group); err != nil {
			return nil, err
		}
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM path_people WHERE path_id = ?`, p.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n > MaxPeople {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi lộ trình giao cho tối đa {0} người", MaxPeople)
	}
	return added, nil
}

func (s *Service) tell(ctx context.Context, tx *sql.Tx, u auth.User, p Path, added []int64, due string) ([]notify.Note, error) {
	now := s.d.Now()
	dayAgo := now.Add(-24 * time.Hour).Unix()
	to, err := rowsOf(ctx, tx, func(rows *sql.Rows) (id int64, err error) { return id, rows.Scan(&id) },
		`SELECT value FROM json_each(?1) WHERE value <> ?2 AND value NOT IN (SELECT user_id FROM path_sent WHERE path_id = ?3 AND at > ?4)`, list(added), u.ID, p.ID, dayAgo)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE notifications SET read_at = NULL WHERE id IN (SELECT max(id) FROM notifications
		WHERE user_id IN (SELECT value FROM json_each(?1) WHERE value NOT IN (SELECT value FROM json_each(?2)))
			AND CASE WHEN kind = 'event' THEN ref ->> '$.e' = ?3 AND ref ->> '$.w' IN (?4, ?5) END GROUP BY user_id)`,
		list(added), list(to), p.ID, notify.PathGiven, notify.PathGivenDue); err != nil {
		return nil, err
	}
	if len(to) == 0 {
		return nil, err
	}
	var sent int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM path_sent WHERE by_id = ? AND at > ?`, u.ID, dayAgo).Scan(&sent); err != nil {
		return nil, err
	}
	if sent+len(to) > MaxTold {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi người giao lộ trình tới tối đa {0} lượt người trong 24 giờ, hãy giao tiếp sau", MaxTold)
	}
	var tired string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(m.name, ''), m.email) FROM path_sent x JOIN users m ON m.id = x.user_id
		WHERE x.by_id = ? AND x.at > ? AND x.user_id IN (SELECT value FROM json_each(?)) GROUP BY m.id HAVING count(*) >= ? ORDER BY 1 LIMIT 1`, u.ID, dayAgo, list(to), MaxSamePerson).Scan(&tired)
	if err == nil {
		return nil, i18n.Wrap(pages.ErrInvalid, "bạn đã giao {0} lộ trình cho {1} trong 24 giờ qua, hãy giao tiếp sau", MaxSamePerson, tired)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO path_sent(path_id, user_id, by_id, at) SELECT ?, value, ?, ? FROM json_each(?)`, p.ID, u.ID, now.Unix(), list(to)); err != nil {
		return nil, err
	}
	notes, err := notify.EventNotes(notify.PathRef(p.ID, p.WorkspaceID, p.Title, due), u.ID, to)
	if err != nil {
		return nil, err
	}
	return s.d.Notify.InsertTx(ctx, tx, notes)
}

func (s *Service) push(notes []notify.Note) {
	if len(notes) > 0 {
		s.d.Push(notes)
	}
}

// Remove takes someone off a path, with their ticks. Nobody is told, but the notice of the assignment stays as a past one.
func (s *Service) Remove(ctx context.Context, u auth.User, id string, user int64) error {
	var p Path
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = s.one(ctx, tx, u, id); err != nil {
			return err
		}
		if !p.CanManage {
			return pages.ErrForbidden
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM path_people WHERE path_id = ? AND user_id = ?`, id, user)
		return err
	})
	if err == nil {
		s.audit(ctx, u, "path_unassign", p)
	}
	return err
}

func (p Path) step(id string) (Step, error) {
	i := slices.IndexFunc(p.Steps, func(x Step) bool { return x.ID == id })
	if i < 0 {
		return Step{}, pages.ErrNotFound
	}
	return p.Steps[i], nil
}

// Tick records that u read the page of a step, or takes that back. It counts on every path of u that has the page.
func (s *Service) Tick(ctx context.Context, u auth.User, id, step string, read bool) (page string, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		p, err := s.one(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if !p.Mine {
			return pages.ErrForbidden
		}
		x, err := p.step(step)
		switch {
		case err != nil:
			return err
		case !x.Open:
			return locked()
		case x.Marked:
			return i18n.Wrap(pages.ErrInvalid, "bước này chỉ xong khi bạn đạt bài chấm điểm")
		}
		if page = x.PageID; !read {
			_, err = tx.ExecContext(ctx, `DELETE FROM path_ticks WHERE user_id = ? AND step_id IN (SELECT id FROM path_steps WHERE page_id = ?)`, u.ID, page)
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO path_ticks(step_id, path_id, user_id, at) SELECT s.id, s.path_id, x.user_id, ?1 FROM path_steps s JOIN path_people x ON x.path_id = s.path_id AND x.user_id = ?2
			WHERE s.page_id = ?3 AND (s.quiz = 0 OR s.id = ?4) ON CONFLICT DO NOTHING`, s.d.Now().Unix(), u.ID, page, step)
		return err
	})
	return page, err
}

// ShowEarlier lets the author and those in charge see those of the given steps that u has done by now, also those done before
// they may see them otherwise. Version is the one u was shown; ErrStale means that the steps or those in charge changed since.
func (s *Service) ShowEarlier(ctx context.Context, u auth.User, id string, version int64, steps []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		p, err := s.one(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if !p.Mine {
			return pages.ErrForbidden
		}
		if version != p.Version {
			return ErrStale
		}
		var done []string
		for _, x := range p.Steps {
			if x.Done && slices.Contains(steps, x.ID) {
				done = append(done, x.ID)
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO path_shown(step_id, path_id, user_id, at) SELECT value, ?, ?, ? FROM json_each(?) WHERE 1 ON CONFLICT DO UPDATE SET at = excluded.at`, id, u.ID, s.d.Now().Unix(), list(done))
		return err
	})
}

// AskAccess asks the owner of a step's page to let u open it, as the page itself does. The answer never tells whether the
// page still exists.
func (s *Service) AskAccess(ctx context.Context, u auth.User, id, step string) error {
	p, err := s.one(ctx, s.d.DB, u, id)
	if err != nil {
		return err
	}
	if _, err := p.step(step); err != nil {
		return err
	}
	var page string
	if err := s.d.DB.QueryRowContext(ctx, `SELECT COALESCE(page_id, '') FROM path_steps WHERE id = ?`, step).Scan(&page); err != nil {
		return err
	}
	return s.d.Pages.AskAccess(ctx, u, page, "")
}

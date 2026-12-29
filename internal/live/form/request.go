package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	StatusRunning   = "running"
	StatusApproved  = "approved"
	StatusRefused   = "refused"
	StatusWithdrawn = "withdrawn"

	DecisionPending = "pending"

	EventAsked  = "asked"
	EventClosed = "closed"
	EventStuck  = "stuck"

	MaxNoteRunes = 2000
	listLimit    = 200
)

// ErrStepClosed means the step a decision, withdrawal or reassignment was made for is no longer open.
var ErrStepClosed = errors.New("this approval step is already closed")

type sheetLocked string

func (e sheetLocked) Error() string        { return string(e) }
func (e sheetLocked) Is(target error) bool { return target == pages.ErrLocked }

// ErrSheetLocked keeps a request open whose approval cannot reach the locked answer sheet; it matches pages.ErrLocked.
const ErrSheetLocked = sheetLocked("Bảng câu trả lời đã chốt nên chưa duyệt xong được. Yêu cầu vẫn mở: hãy duyệt lại sau khi bảng được mở chốt.")

// ApprovalEvent is a committed change of a request. Users are who it concerns: the people asked to decide, the
// submitter of a closed request, or the form's owner when nobody can decide the open step.
type ApprovalEvent struct {
	Kind, PageID, Status string
	Request              int64
	Actor                int64
	Users                []int64
}

// Answer is one question as it was asked and what the submitter answered, kept with the request. The value of a file
// question is the names of its Files.
type Answer struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`

	Files []AnswerFile `json:"files,omitempty"`
}

func (a Answer) Text() string {
	switch v := a.Value.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func (s *Service) cell(a Answer) any {
	if len(a.Files) > 0 {
		return s.fileCell(a.Files)
	}
	if s, ok := a.Value.(string); ok {
		return "'" + s
	}
	return a.Value
}

// Approver is a person named on a step; Lost means that they can no longer decide.
type Approver struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Decision  string     `json:"decision"`
	Note      string     `json:"note,omitempty"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
	Lost      bool       `json:"cannot_decide,omitempty"`
}

// RequestStep is a step copied from the form when the response was sent. Stuck means that nobody left on it can finish it.
type RequestStep struct {
	N         int        `json:"step"`
	Name      string     `json:"name,omitempty"`
	Mode      string     `json:"mode"`
	Approvers []Approver `json:"approvers"`
	Stuck     bool       `json:"stuck,omitempty"`
	allowSelf bool
}

// Request is a response going through approval; Step is the open step, or the one it ended on. Lists leave out Answers
// and Steps.
type Request struct {
	ID          int64         `json:"id"`
	FormID      string        `json:"form_id"`
	Title       string        `json:"title"`
	SubmitterID int64         `json:"submitter_id"`
	Submitter   string        `json:"submitter"`
	Status      string        `json:"status"`
	Step        int           `json:"step"`
	StepCount   int           `json:"step_count"`
	StepName    string        `json:"step_name,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	ClosedAt    *time.Time    `json:"closed_at,omitempty"`
	Trashed     bool          `json:"form_in_trash,omitempty"`
	Stuck       bool          `json:"stuck,omitempty"`
	SheetLocked bool          `json:"sheet_locked,omitempty"`
	Answers     []Answer      `json:"answers,omitempty"`
	Steps       []RequestStep `json:"steps,omitempty"`
	CanDecide   bool          `json:"can_decide,omitempty"`
	CanWithdraw bool          `json:"can_withdraw,omitempty"`
	CanReplace  bool          `json:"-"`
}

// OnApproval registers fn to run after each committed change of a request; call it before serving.
func (s *Service) OnApproval(fn func(ApprovalEvent)) { s.onApproval = fn }

// OnAudit registers where changes of steps and decisions are recorded; call it before serving.
func (s *Service) OnAudit(fn func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) {
	s.onAudit = fn
}

func (s *Service) audit(ctx context.Context, actor int64, action, pageID string, details map[string]any) {
	if s.onAudit != nil {
		s.onAudit(ctx, actor, action, pageID, details)
	}
}

func (s *Service) publish(ev ApprovalEvent) {
	if s.onApproval != nil && len(ev.Users) > 0 {
		s.onApproval(ev)
	}
}

func (s *Service) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func snapshotAnswers(fields []Field, cells map[string]any, files map[string][]pages.FormFile) []Answer {
	out := []Answer{}
	for _, f := range fields {
		if f.Type == "heading" {
			continue
		}
		v := cells[f.ID]
		sent := answerFiles(files[f.ID])
		if t, ok := v.(string); ok {
			v = strings.TrimPrefix(t, "'")
		} else if len(sent) > 0 {
			v = strings.Join(fileNames(sent), ", ")
		}
		out = append(out, Answer{ID: f.ID, Label: f.Label, Type: f.Type, Value: v, Files: sent})
	}
	return out
}

// startRequest stores a response with a copy of the form's steps. A submitter named beside others is left out of the copy.
func (s *Service) startRequest(ctx context.Context, formID string, from live.Submitter, sum string, answers []Answer, fl Flow) (int64, error) {
	by := from.UserID
	data, err := json.Marshal(answers)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	var id int64
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := pages.CheckUnlocked(ctx, tx, formID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `INSERT INTO form_requests(form_id, title, submitter_id, answers, status, step, created_at, mirror_at)
			VALUES (?1, (SELECT title FROM pages WHERE id = ?1), ?, ?, ?, 1, ?, ?) RETURNING id`,
			formID, by, string(data), StatusRunning, now, now).Scan(&id); err != nil {
			return err
		}
		if err := s.remember(ctx, tx, formID, from, sum, id); err != nil {
			return err
		}
		for i, st := range fl.Steps {
			own := slices.Equal(st.Approvers, []int64{by})
			if _, err := tx.ExecContext(ctx, `INSERT INTO form_request_steps(request_id, step, name, mode, allow_self) VALUES (?, ?, ?, ?, ?)`,
				id, i+1, st.Name, st.Mode, own && fl.AllowSelf); err != nil {
				return err
			}
			for _, uid := range st.Approvers {
				if uid == by && !own {
					continue
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO form_request_approvers(request_id, step, user_id) VALUES (?, ?, ?)`, id, i+1, uid); err != nil {
					return err
				}
			}
		}
		for _, a := range answers {
			for _, f := range a.Files {
				if _, err := tx.ExecContext(ctx, `UPDATE form_files SET request_id = ? WHERE id = ?`, id, f.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return id, err
}

const requestCols = `r.id, r.form_id, r.title, r.submitter_id, r.status, r.step, r.created_at, r.closed_at, p.deleted_at IS NOT NULL,
	(SELECT count(*) FROM form_request_steps s WHERE s.request_id = r.id),
	COALESCE((SELECT s.name FROM form_request_steps s WHERE s.request_id = r.id AND s.step = r.step), '')`

func (s *Service) list(ctx context.Context, where string, args ...any) ([]Request, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+requestCols+` FROM form_requests r JOIN pages p ON p.id = r.form_id WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	out := []Request{}
	for rows.Next() {
		var r Request
		var created int64
		var closed sql.NullInt64
		if err := rows.Scan(&r.ID, &r.FormID, &r.Title, &r.SubmitterID, &r.Status, &r.Step, &created, &closed, &r.Trashed, &r.StepCount, &r.StepName); err != nil {
			rows.Close()
			return nil, err
		}
		r.CreatedAt, r.ClosedAt = time.Unix(created, 0).UTC(), unixPtr(closed)
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	names := map[int64]string{}
	for i := range out {
		if out[i].Submitter, err = s.name(ctx, names, out[i].SubmitterID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func unixPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

func (s *Service) name(ctx context.Context, known map[int64]string, id int64) (string, error) {
	if n, ok := known[id]; ok {
		return n, nil
	}
	u, err := s.users.UserByID(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	known[id] = cmp.Or(u.Name, u.Email, "?")
	return known[id], nil
}

const waitingWhere = `r.id IN (SELECT request_id FROM form_request_approvers WHERE user_id = ?1 AND decision = 'pending')
	AND r.status = 'running' AND p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM form_request_approvers a
	JOIN form_request_steps s ON s.request_id = a.request_id AND s.step = a.step
	WHERE a.request_id = r.id AND a.step = r.step AND a.user_id = ?1 AND a.decision = 'pending' AND (r.submitter_id <> ?1 OR s.allow_self = 1))
	ORDER BY r.id`

// Waiting lists the requests u can decide now, oldest first.
func (s *Service) Waiting(ctx context.Context, u auth.User) ([]Request, error) {
	if u.External {
		return []Request{}, nil
	}
	all, err := s.list(ctx, waitingWhere, u.ID)
	if err != nil {
		return nil, err
	}
	open := map[string]bool{}
	for _, r := range all {
		if _, ok := open[r.FormID]; ok {
			continue
		}
		_, err := s.pages.Access(ctx, u.ID, r.FormID)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			return nil, err
		}
		open[r.FormID] = err == nil
	}
	return slices.DeleteFunc(all, func(r Request) bool { return !open[r.FormID] }), nil
}

// Mine lists u's own requests, newest first.
func (s *Service) Mine(ctx context.Context, u auth.User) ([]Request, error) {
	if u.External {
		return []Request{}, nil
	}
	return s.list(ctx, `r.submitter_id = ? ORDER BY r.status = 'running' DESC, r.id DESC LIMIT ?`, u.ID, listLimit)
}

// Running lists a form's open requests for its owner, the stuck ones first.
func (s *Service) Running(ctx context.Context, u auth.User, formID string) ([]Request, error) {
	if _, err := s.owned(ctx, u, formID); err != nil {
		return nil, err
	}
	out, err := s.list(ctx, `r.form_id = ? AND r.status = 'running' ORDER BY r.id`, formID)
	if err != nil {
		return nil, err
	}
	list, err := s.members(ctx, formID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		steps, err := s.steps(ctx, out[i], list, map[int64]string{})
		if err != nil {
			return nil, err
		}
		out[i].Stuck = steps[out[i].Step-1].Stuck
	}
	slices.SortStableFunc(out, func(a, b Request) int { return cmp.Compare(rankStuck(a), rankStuck(b)) })
	return out[:min(len(out), listLimit)], nil
}

func rankStuck(r Request) int {
	if r.Stuck {
		return 0
	}
	return 1
}

func (s *Service) steps(ctx context.Context, r Request, members []auth.User, names map[int64]string) ([]RequestStep, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.step, s.name, s.mode, s.allow_self, a.user_id, a.decision, a.note, a.decided_at
		FROM form_request_steps s JOIN form_request_approvers a ON a.request_id = s.request_id AND a.step = s.step
		WHERE s.request_id = ? ORDER BY s.step, a.user_id`, r.ID)
	if err != nil {
		return nil, err
	}
	var out []RequestStep
	for rows.Next() {
		var st RequestStep
		var a Approver
		var at sql.NullInt64
		if err := rows.Scan(&st.N, &st.Name, &st.Mode, &st.allowSelf, &a.ID, &a.Decision, &a.Note, &at); err != nil {
			rows.Close()
			return nil, err
		}
		a.DecidedAt = unixPtr(at)
		if len(out) == 0 || out[len(out)-1].N != st.N {
			out = append(out, st)
		}
		last := &out[len(out)-1]
		a.Lost = !r.Trashed && a.Decision == DecisionPending && (!among(members, a.ID) || a.ID == r.SubmitterID && !last.allowSelf)
		last.Approvers = append(last.Approvers, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		st := &out[i]
		lost := 0
		for j := range st.Approvers {
			a := &st.Approvers[j]
			if a.Lost {
				lost++
			}
			if a.Name, err = s.name(ctx, names, a.ID); err != nil {
				return nil, err
			}
		}
		st.Stuck = r.Status == StatusRunning && st.N >= r.Step && (lost == len(st.Approvers) || lost > 0 && st.Mode == ModeAll)
	}
	return out, nil
}

// Request returns one request with its answers as they were sent, for its submitter, the form's owner and the approvers
// whose step has come; anyone else gets ErrNotFound.
func (s *Service) Request(ctx context.Context, u auth.User, id int64) (Request, error) {
	list, err := s.list(ctx, `r.id = ?`, id)
	if err != nil {
		return Request{}, err
	}
	if len(list) == 0 || u.External {
		return Request{}, pages.ErrNotFound
	}
	r := list[0]
	p, err := s.pages.Access(ctx, u.ID, r.FormID)
	if err != nil && !errors.Is(err, pages.ErrNotFound) {
		return Request{}, err
	}
	canView, owner := err == nil, err == nil && p.MyRole == pages.RoleOwner
	members, err := s.members(ctx, r.FormID)
	if err != nil {
		return Request{}, err
	}
	if r.Steps, err = s.steps(ctx, r, members, map[int64]string{}); err != nil {
		return Request{}, err
	}
	named := false
	for _, st := range r.Steps {
		for _, a := range st.Approvers {
			if a.ID != u.ID || st.N > r.Step || !canView {
				continue
			}
			named = true
			r.CanDecide = r.CanDecide || r.Status == StatusRunning && st.N == r.Step && a.Decision == DecisionPending && !a.Lost
		}
	}
	if r.SubmitterID != u.ID && !owner && !named {
		return Request{}, pages.ErrNotFound
	}
	r.Stuck = r.Steps[r.Step-1].Stuck
	r.CanWithdraw = r.SubmitterID == u.ID && r.Status == StatusRunning
	r.CanReplace = owner && r.Status == StatusRunning
	if r.CanDecide || r.CanReplace {
		if _, r.SheetLocked, err = pages.FormLocks(ctx, s.db, r.FormID); err != nil {
			return Request{}, err
		}
	}
	var answers string
	if err := s.db.QueryRowContext(ctx, `SELECT answers FROM form_requests WHERE id = ?`, id).Scan(&answers); err != nil {
		return Request{}, err
	}
	return r, json.Unmarshal([]byte(answers), &r.Answers)
}

// Decide records u's decision on the step it was shown for. Repeating one's own decision changes nothing; any other
// decision on a step that is no longer open gives ErrStepClosed.
func (s *Service) Decide(ctx context.Context, u auth.User, id int64, step int, decision, note string) (Request, error) {
	if decision != StatusApproved && decision != StatusRefused {
		return Request{}, invalid("quyết định phải là duyệt hoặc từ chối")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxNoteRunes {
		return Request{}, invalid("ghi chú dài tối đa {0} ký tự", MaxNoteRunes)
	}
	r, err := s.Request(ctx, u, id)
	if err != nil {
		return Request{}, err
	}
	if _, err := s.pages.Access(ctx, u.ID, r.FormID); err != nil {
		return Request{}, err
	}
	done, err := s.decide(ctx, u.ID, id, step, decision, note)
	if err != nil {
		return Request{}, err
	}
	if done {
		s.audit(ctx, u.ID, "approval_decide", r.FormID, map[string]any{"request": id, "step": step, "decision": decision})
		s.after(ctx, r, u.ID, step)
	}
	return s.Request(ctx, u, id)
}

func (s *Service) decide(ctx context.Context, uid, id int64, step int, decision, note string) (bool, error) {
	done := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var status, mode, own, formID string
		var cur, steps, submitter int64
		var allowSelf bool
		err := tx.QueryRowContext(ctx, `SELECT r.status, r.step, r.submitter_id, s.mode, s.allow_self, a.decision, r.form_id,
				(SELECT count(*) FROM form_request_steps x WHERE x.request_id = r.id)
			FROM form_requests r JOIN form_request_steps s ON s.request_id = r.id
			JOIN form_request_approvers a ON a.request_id = s.request_id AND a.step = s.step
			WHERE r.id = ? AND s.step = ? AND a.user_id = ?`, id, step, uid).Scan(&status, &cur, &submitter, &mode, &allowSelf, &own, &formID, &steps)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return pages.ErrForbidden
		case err != nil:
			return err
		case own == decision:
			return nil
		case status != StatusRunning || cur != int64(step) || own != DecisionPending:
			return ErrStepClosed
		case submitter == uid && !allowSelf:
			return pages.ErrForbidden
		}
		now := s.now().Unix()
		if _, err := tx.ExecContext(ctx, `UPDATE form_request_approvers SET decision = ?, note = ?, decided_at = ?
			WHERE request_id = ? AND step = ? AND user_id = ?`, decision, note, now, id, step, uid); err != nil {
			return err
		}
		done = true
		if decision == StatusRefused {
			return closeRequest(ctx, tx, id, StatusRefused, now)
		}
		var left int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM form_request_approvers WHERE request_id = ? AND step = ? AND decision <> ?`,
			id, step, StatusApproved).Scan(&left); err != nil {
			return err
		}
		if mode == ModeAll && left > 0 {
			return nil
		}
		if cur == steps {
			if _, locked, err := pages.FormLocks(ctx, tx, formID); err != nil {
				return err
			} else if locked {
				return ErrSheetLocked
			}
			return closeRequest(ctx, tx, id, StatusApproved, now)
		}
		_, err = tx.ExecContext(ctx, `UPDATE form_requests SET step = step + 1, rev = rev + 1, mirror_at = ? WHERE id = ?`, now, id)
		return err
	})
	return done && err == nil, err
}

func closeRequest(ctx context.Context, tx *sql.Tx, id int64, status string, now int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE form_requests SET status = ?, closed_at = ?, rev = rev + 1, mirror_at = ? WHERE id = ?`, status, now, now, id)
	return err
}

// after tells people what a decision on step led to and brings the answer sheet up to date.
func (s *Service) after(ctx context.Context, was Request, actor int64, step int) {
	ctx = context.WithoutCancel(ctx)
	list, err := s.list(ctx, `r.id = ?`, was.ID)
	if err != nil || len(list) == 0 {
		log.Printf("form request %d: %v", was.ID, err)
		return
	}
	now := list[0]
	switch {
	case now.Status != StatusRunning:
		s.publish(ApprovalEvent{Kind: EventClosed, PageID: now.FormID, Status: now.Status, Request: now.ID, Actor: actor, Users: []int64{now.SubmitterID}})
	case now.Step > step:
		s.ask(ctx, now)
	}
	s.mirror(ctx, now.FormID)
}

// ask tells the people who can decide the open step that it is their turn, and the owner when it is stuck.
func (s *Service) ask(ctx context.Context, r Request) {
	members, err := s.members(ctx, r.FormID)
	if err != nil {
		log.Printf("form request %d: %v", r.ID, err)
		return
	}
	steps, err := s.steps(ctx, r, members, map[int64]string{})
	if err != nil {
		log.Printf("form request %d: %v", r.ID, err)
		return
	}
	var users []int64
	for _, a := range steps[r.Step-1].Approvers {
		if a.Decision == DecisionPending && !a.Lost {
			users = append(users, a.ID)
		}
	}
	s.publish(ApprovalEvent{Kind: EventAsked, PageID: r.FormID, Status: r.Status, Request: r.ID, Actor: r.SubmitterID, Users: users})
	if steps[r.Step-1].Stuck {
		s.tellStuck(ctx, r)
	}
}

// tellStuck tells the form's owner once per step that nobody can finish it.
func (s *Service) tellStuck(ctx context.Context, r Request) {
	owner, _, err := s.pages.OwnerVersion(ctx, r.FormID)
	if err == nil {
		var res sql.Result
		if res, err = s.db.ExecContext(ctx, `UPDATE form_requests SET told_step = ?1 WHERE id = ?2 AND told_step <> ?1`, r.Step, r.ID); err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return
			}
		}
	}
	if err != nil {
		log.Printf("form request %d: %v", r.ID, err)
		return
	}
	s.publish(ApprovalEvent{Kind: EventStuck, PageID: r.FormID, Status: r.Status, Request: r.ID, Actor: r.SubmitterID, Users: []int64{owner}})
}

// Withdraw ends u's own running request; withdrawing it again changes nothing.
func (s *Service) Withdraw(ctx context.Context, u auth.User, id int64) (Request, error) {
	r, err := s.Request(ctx, u, id)
	if err != nil {
		return Request{}, err
	}
	if r.SubmitterID != u.ID {
		return Request{}, pages.ErrForbidden
	}
	done := false
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM form_requests WHERE id = ?`, id).Scan(&status); err != nil {
			return err
		}
		switch status {
		case StatusWithdrawn:
			return nil
		case StatusRunning:
			done = true
			return closeRequest(ctx, tx, id, StatusWithdrawn, s.now().Unix())
		}
		return ErrStepClosed
	})
	if err != nil {
		return Request{}, err
	}
	if done {
		s.audit(ctx, u.ID, "approval_withdraw", r.FormID, map[string]any{"request": id, "step": r.Step})
		s.after(ctx, r, u.ID, r.Step)
	}
	return s.Request(ctx, u, id)
}

// Replace lets the form's owner hand the place of an approver who can no longer decide to another member. It never
// removes a place, so a step cannot pass because someone left.
func (s *Service) Replace(ctx context.Context, u auth.User, id int64, step int, from, to int64) (Request, error) {
	r, err := s.Request(ctx, u, id)
	if err != nil {
		return Request{}, err
	}
	if _, err := s.owned(ctx, u, r.FormID); err != nil {
		return Request{}, err
	}
	if r.Status != StatusRunning || step < r.Step || step > len(r.Steps) {
		return Request{}, ErrStepClosed
	}
	members, err := s.members(ctx, r.FormID)
	if err != nil {
		return Request{}, err
	}
	named := r.Steps[step-1].Approvers
	is := func(id int64) func(Approver) bool { return func(a Approver) bool { return a.ID == id } }
	i := slices.IndexFunc(named, is(from))
	switch {
	case i < 0 || !named[i].Lost:
		return Request{}, invalid("chỉ thay được người không còn duyệt được bước này")
	case !among(members, to) || to == r.SubmitterID || slices.ContainsFunc(named, is(to)):
		return Request{}, invalid("người thay phải là thành viên xem được biểu mẫu, không phải người gửi và chưa có trong bước này")
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := pages.StillOwner(ctx, tx, r.FormID, u.ID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE form_request_approvers SET user_id = ?1 WHERE request_id = ?2 AND step = ?3 AND user_id = ?4 AND decision = 'pending'
			AND EXISTS (SELECT 1 FROM form_requests WHERE id = ?2 AND status = 'running' AND step <= ?3)`, to, id, step, from)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrStepClosed)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE form_request_steps SET allow_self = 0 WHERE request_id = ? AND step = ?`, id, step); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE form_requests SET told_step = 0 WHERE id = ?`, id)
		return err
	})
	if err != nil {
		return Request{}, err
	}
	s.audit(ctx, u.ID, "approval_replace", r.FormID, map[string]any{"request": id, "step": step, "from": from, "to": to})
	if step == r.Step {
		s.publish(ApprovalEvent{Kind: EventAsked, PageID: r.FormID, Status: r.Status, Request: id, Actor: r.SubmitterID, Users: []int64{to}})
	}
	return s.Request(ctx, u, id)
}

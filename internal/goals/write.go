package goals

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// ResultInput is a new key result whose number, if any yet, is typed.
type ResultInput struct {
	Title, Unit   string
	Start, Target float64
	Value         *float64
}

// ResultPatch changes the fields that are set. Value is for a result whose number is typed.
type ResultPatch struct {
	Title, Unit          *string
	Start, Target, Value *float64
}

// Input is a new goal. Workspace 0 is the whole team, Owner 0 the author.
type Input struct {
	Title, Note string
	Quarter     string
	Workspace   int64
	Owner       int64
	Results     []ResultInput
}

// Patch changes the fields that are set; the quarter never changes. With Version it changes nothing once the goal has
// another version. Confirm answers an AskError.
type Patch struct {
	Title, Note *string
	Workspace   *int64
	Owner       *int64
	Version     *int64
	Confirm     string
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

func cleanGoal(g *Goal) (err error) {
	var ok bool
	if g.Title, ok = cleanText(g.Title, MaxTitle, false); !ok || g.Title == "" {
		return i18n.Wrap(pages.ErrInvalid, "tên mục tiêu phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxTitle)
	}
	g.Note, err = cleanNote(g.Note)
	return err
}

func cleanResult(r *Result) error {
	var ok bool
	if r.Title, ok = cleanText(r.Title, MaxTitle, false); !ok || r.Title == "" {
		return i18n.Wrap(pages.ErrInvalid, "tên kết quả phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxTitle)
	}
	if r.Unit, ok = cleanText(r.Unit, MaxUnit, false); !ok {
		return i18n.Wrap(pages.ErrInvalid, "đơn vị dài tối đa {0} ký tự, không có ký tự ẩn", MaxUnit)
	}
	start, target, value := usable(&r.Start), usable(&r.Target), usable(r.Value)
	if start == nil || target == nil || r.Value != nil && value == nil {
		return badNumber()
	}
	if r.Start, r.Target, r.Value = *start, *target, value; r.Start == r.Target {
		return i18n.Wrap(pages.ErrInvalid, "số cần đạt phải khác số ban đầu")
	}
	return nil
}

func (s *Service) eligible(ctx context.Context, tx *sql.Tx, user, workspace int64) (ok bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users m WHERE m.id = ?1 AND `+isMember+`
		AND (?3 = 0 OR m.id IN (SELECT user_id FROM workspace_users WHERE workspace_id = ?3)))`, user, s.d.AdminEmail, workspace).Scan(&ok)
	return ok, err
}

func (s *Service) placed(ctx context.Context, tx *sql.Tx, u auth.User, workspace, owner int64) error {
	if ok, err := s.eligible(ctx, tx, u.ID, workspace); err != nil || !ok || u.External {
		return cmp.Or(err, error(pages.ErrNotFound))
	}
	if ok, err := s.eligible(ctx, tx, owner, workspace); err != nil || !ok {
		return cmp.Or(err, i18n.Wrap(pages.ErrInvalid, "người phụ trách phải là thành viên thấy được mục tiêu"))
	}
	return nil
}

func closed() error {
	return i18n.Wrap(pages.ErrInvalid, "quý đã đóng, các con số không đổi nữa")
}

func over() error {
	return i18n.Wrap(pages.ErrInvalid, "quý đã qua: không lấy số từ trang và không đổi nơi thấy mục tiêu được nữa")
}

func settled() error {
	return i18n.Wrap(pages.ErrInvalid, "quý đã qua: không thêm hay xoá kết quả, không đổi số ban đầu và số cần đạt được nữa")
}

func (s *Service) editable(ctx context.Context, q Querier, u auth.User, id string) (Goal, error) {
	g, err := s.find(ctx, q, u, id)
	switch {
	case err != nil:
		return Goal{}, err
	case !g.CanDelete:
		return Goal{}, pages.ErrForbidden
	case g.Closed:
		return Goal{}, closed()
	}
	return g, nil
}

func (g Goal) result(id string) (Result, error) {
	i := slices.IndexFunc(g.Results, func(r Result) bool { return r.ID == id })
	if i < 0 {
		return Result{}, pages.ErrNotFound
	}
	return g.Results[i], nil
}

func (s *Service) audit(ctx context.Context, u auth.User, action string, g Goal, more ...any) {
	details := map[string]any{"id": g.ID}
	for i := 1; i < len(more); i += 2 {
		details[more[i-1].(string)] = more[i]
	}
	if g.WorkspaceID != 0 {
		details["workspace"] = g.WorkspaceID
	} else {
		details["name"] = g.Title
	}
	s.d.Audit(ctx, u.ID, action, "", details)
}

// Create adds a goal with its key results.
func (s *Service) Create(ctx context.Context, u auth.User, in Input) (Goal, error) {
	g := Goal{ID: rand.Text(), Title: in.Title, Note: in.Note, Quarter: in.Quarter, WorkspaceID: in.Workspace}
	if err := s.check(&g, in.Results); err != nil {
		return Goal{}, err
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.placed(ctx, tx, u, in.Workspace, cmp.Or(in.Owner, u.ID)); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goals WHERE author_id = ? AND quarter = ?`, u.ID, g.Quarter).Scan(&n); err != nil {
			return err
		}
		if n >= MaxOwn {
			return i18n.Wrap(pages.ErrInvalid, "bạn đã tạo {0} mục tiêu trong quý này", MaxOwn)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO goals(id, workspace_id, title, note, quarter, owner_id, author_id, created_at) VALUES (?, NULLIF(?, 0), ?, ?, ?, ?, ?, ?)`,
			g.ID, g.WorkspaceID, g.Title, g.Note, g.Quarter, cmp.Or(in.Owner, u.ID), u.ID, s.d.Now().Unix()); err != nil {
			return err
		}
		for i, r := range g.Results {
			if err := s.insert(ctx, tx, g, r, i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Goal{}, err
	}
	s.audit(ctx, u, "goal_add", g)
	return s.Get(ctx, u, g.ID)
}

func (s *Service) check(g *Goal, results []ResultInput) error {
	if err := cleanGoal(g); err != nil {
		return err
	}
	now := s.Quarter()
	if _, _, ok := Days(g.Quarter); !ok {
		return badQuarter()
	}
	if g.Quarter < now || g.Quarter > Shift(now, MaxAhead) {
		return i18n.Wrap(pages.ErrInvalid, "chỉ đặt được mục tiêu cho quý này và {0} quý tới", MaxAhead)
	}
	if len(results) == 0 || len(results) > MaxResults {
		return badCount()
	}
	for _, in := range results {
		r, err := newResult(in)
		if err != nil {
			return err
		}
		g.Results = append(g.Results, r)
	}
	return nil
}

func badCount() error {
	return i18n.Wrap(pages.ErrInvalid, "mỗi mục tiêu có từ 1 đến {0} kết quả", MaxResults)
}

func newResult(in ResultInput) (Result, error) {
	r := Result{ID: rand.Text(), Title: in.Title, Unit: in.Unit, Start: in.Start, Target: in.Target, Value: in.Value}
	return r, cleanResult(&r)
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, g Goal, r Result, pos int) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO goal_results(id, goal_id, pos, title, unit, start, target, value) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, g.ID, pos, r.Title, r.Unit, r.Start, r.Target, r.Value); err != nil {
		return err
	}
	return s.point(ctx, tx, g.Quarter, r.ID, r.Value)
}

func (s *Service) point(ctx context.Context, tx *sql.Tx, quarter, result string, value *float64) error {
	now := s.d.Now()
	if value == nil || quarter != quarterOf(now) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO goal_points(result_id, day, value) VALUES (?, ?, ?) ON CONFLICT DO UPDATE SET value = excluded.value`, result, now.Format(time.DateOnly), *value)
	return err
}

func set[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}

// Update changes a goal. Moving it to other readers asks the person whose bound numbers they would see, and is refused
// while a number that somebody else bound is only for the present readers.
func (s *Service) Update(ctx context.Context, u auth.User, id string, in Patch) (Goal, error) {
	var g Goal
	var ask *AskError
	from := int64(0)
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if g, err = s.editable(ctx, tx, u, id); err != nil {
			return err
		}
		if in.Version != nil && *in.Version != g.Version {
			return ErrStale
		}
		if from = g.WorkspaceID; g.Past && in.Workspace != nil && *in.Workspace != from {
			return over()
		}
		set(&g.Title, in.Title)
		set(&g.Note, in.Note)
		set(&g.WorkspaceID, in.Workspace)
		set(&g.Owner.ID, in.Owner)
		if err := cleanGoal(&g); err != nil {
			return err
		}
		if in.Workspace != nil || in.Owner != nil {
			if err := s.placed(ctx, tx, u, g.WorkspaceID, g.Owner.ID); err != nil {
				return err
			}
		}
		if ask, err = widened(u, g, in.Confirm); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal_results SET bound_to = ?1 WHERE goal_id = ?2 AND bound = 1 AND bound_to NOT IN (0, ?1)`, g.WorkspaceID, g.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE goals SET title = ?, note = ?, workspace_id = NULLIF(?, 0), owner_id = NULLIF(?, 0), version = version + 1 WHERE id = ?`, g.Title, g.Note, g.WorkspaceID, g.Owner.ID, g.ID)
		return err
	})
	if ask != nil && err != nil {
		return Goal{}, s.named(ctx, u, ask)
	}
	if err != nil {
		return Goal{}, err
	}
	if g.WorkspaceID != from {
		s.audit(ctx, u, "goal_edit", g, "from", from, "to", g.WorkspaceID)
	} else {
		s.audit(ctx, u, "goal_edit", g)
	}
	return s.Get(ctx, u, id)
}

func widened(u auth.User, g Goal, confirm string) (*AskError, error) {
	ask := &AskError{Workspace: g.WorkspaceID, Moved: true}
	parts := []string{"move", g.ID, fmt.Sprint(g.Version)}
	for _, r := range g.Results {
		if !r.Bound || r.boundTo == 0 || r.boundTo == g.WorkspaceID {
			continue
		}
		if r.binder != u.ID || !r.opens {
			return nil, i18n.Wrap(pages.ErrInvalid, "kết quả “{0}” lấy số từ một trang do {1} gắn, chỉ dành cho những người đang thấy mục tiêu. Hãy ngừng lấy số đó trước khi đổi nơi thấy mục tiêu, rồi gắn lại sau", r.Title, cmp.Or(r.Binder, "một người đã rời đội"))
		}
		ask.Sources = append(ask.Sources, Asked{Result: r.Title, page: r.PageID, Place: r.Place, Value: r.Value})
		parts = append(parts, r.bind)
	}
	if len(ask.Sources) == 0 {
		return nil, nil
	}
	if ask.sign(u, parts...); confirm == ask.Hash {
		return nil, nil
	}
	return ask, ask
}

// Reopen lets a goal whose quarter is over be changed for a while. Only its author and administrators do it, and are asked
// first. What was taken from pages stays as it was at the end of the quarter.
func (s *Service) Reopen(ctx context.Context, u auth.User, id, confirm string) (Goal, error) {
	var g Goal
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if g, err = s.find(ctx, tx, u, id); err != nil {
			return err
		}
		switch {
		case !u.IsAdmin && g.authorID != u.ID:
			return pages.ErrForbidden
		case !g.Closed:
			return i18n.Wrap(pages.ErrInvalid, "mục tiêu này đang mở")
		}
		ask := &AskError{Workspace: g.WorkspaceID, Reopens: g.Title}
		if ask.sign(u, "reopen", id, fmt.Sprint(g.Version)); confirm != ask.Hash {
			return ask
		}
		_, err = tx.ExecContext(ctx, `UPDATE goals SET reopened = ?, version = version + 1 WHERE id = ?`, s.d.Now().Add(Reopening).Unix(), id)
		return err
	})
	if err != nil {
		return Goal{}, err
	}
	s.audit(ctx, u, "goal_reopen", g)
	return s.Get(ctx, u, id)
}

// Delete removes a goal with everything in it, also after its quarter.
func (s *Service) Delete(ctx context.Context, u auth.User, id string) error {
	var g Goal
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if g, err = s.find(ctx, tx, u, id); err != nil {
			return err
		}
		if !g.CanDelete {
			return pages.ErrForbidden
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM goals WHERE id = ?`, id)
		return err
	})
	if err == nil {
		s.audit(ctx, u, "goal_delete", g)
	}
	return err
}

// AddResult adds a key result whose number is typed.
func (s *Service) AddResult(ctx context.Context, u auth.User, goal string, in ResultInput) (Goal, error) {
	return s.change(ctx, u, goal, func(tx *sql.Tx, g Goal) error {
		if g.Past {
			return settled()
		}
		if len(g.Results) >= MaxResults {
			return badCount()
		}
		r, err := newResult(in)
		if err != nil {
			return err
		}
		var pos int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(pos), 0) + 1 FROM goal_results WHERE goal_id = ?`, goal).Scan(&pos); err != nil {
			return err
		}
		return s.insert(ctx, tx, g, r, pos)
	})
}

func (s *Service) change(ctx context.Context, u auth.User, goal string, do func(*sql.Tx, Goal) error) (Goal, error) {
	var g Goal
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if g, err = s.editable(ctx, tx, u, goal); err != nil {
			return err
		}
		return do(tx, g)
	})
	if err != nil {
		return Goal{}, err
	}
	return s.Get(ctx, u, goal)
}

// SetResult changes a key result. Where a bound number comes from, and who bound it, stays as it is.
func (s *Service) SetResult(ctx context.Context, u auth.User, goal, id string, in ResultPatch) (Goal, error) {
	return s.change(ctx, u, goal, func(tx *sql.Tx, g Goal) error {
		r, err := g.result(id)
		if err != nil {
			return err
		}
		if in.Value != nil && r.Bound {
			return i18n.Wrap(pages.ErrInvalid, "số này lấy từ một trang; hãy ngừng lấy số từ trang trước khi gõ tay")
		}
		start, target := r.Start, r.Target
		set(&r.Title, in.Title)
		set(&r.Unit, in.Unit)
		set(&r.Start, in.Start)
		set(&r.Target, in.Target)
		if in.Value != nil {
			r.Value = in.Value
		}
		if err := cleanResult(&r); err != nil {
			return err
		}
		if g.Past && (r.Start != start || r.Target != target) {
			return settled()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal_results SET title = ?, unit = ?, start = ?, target = ? WHERE id = ?`, r.Title, r.Unit, r.Start, r.Target, id); err != nil {
			return err
		}
		if in.Value == nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal_results SET value = ? WHERE id = ?`, r.Value, id); err != nil {
			return err
		}
		return s.point(ctx, tx, g.Quarter, id, r.Value)
	})
}

// DeleteResult removes a key result; the last one stays.
func (s *Service) DeleteResult(ctx context.Context, u auth.User, goal, id string) error {
	_, err := s.change(ctx, u, goal, func(tx *sql.Tx, g Goal) error {
		if _, err := g.result(id); err != nil {
			return err
		}
		if g.Past {
			return settled()
		}
		if len(g.Results) == 1 {
			return badCount()
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM goal_results WHERE id = ?`, id)
		return err
	})
	return err
}

// CheckIn adds how the goal is going to its list.
func (s *Service) CheckIn(ctx context.Context, u auth.User, goal, status, note string) (Goal, error) {
	return s.change(ctx, u, goal, func(tx *sql.Tx, g Goal) error {
		if !slices.Contains(Statuses, status) {
			return i18n.Wrap(pages.ErrInvalid, "tình hình phải là một trong: {0}", strings.Join(Statuses, ", "))
		}
		note, err := cleanNote(note)
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goal_checkins WHERE goal_id = ?`, goal).Scan(&n); err != nil {
			return err
		}
		if n >= MaxCheckIns {
			return i18n.Wrap(pages.ErrInvalid, "mỗi mục tiêu có tối đa {0} lần cập nhật", MaxCheckIns)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO goal_checkins(goal_id, author_id, status, note, at) VALUES (?, ?, ?, ?, ?)`, goal, u.ID, status, note, s.d.Now().Unix())
		return err
	})
}

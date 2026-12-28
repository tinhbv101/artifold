package form

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const (
	defaultPass       = 80
	publicWithTries   = "biểu mẫu có giới hạn số lượt làm bài chỉ nhận câu trả lời của thành viên, hãy bỏ giới hạn đó trước"
	quizWithSteps     = "biểu mẫu có bước duyệt không chấm điểm được, hãy bỏ các bước duyệt trước"
	stepsWithQuiz     = "biểu mẫu đang chấm điểm nên không có bước duyệt được, hãy tắt chấm điểm trước"
	questionsHeld     = "biểu mẫu đang chấm điểm nên khách không sửa được câu hỏi, hãy nhờ một thành viên sửa được biểu mẫu này"
	quizChangedReason = "đáp án vừa được người khác sửa hoặc câu hỏi vừa đổi, hãy tải lại rồi làm lại"
)

// ErrQuizChanged means the key or the result being saved was changed since it was read.
var ErrQuizChanged = errors.New(quizChangedReason)

// QuizState is a form's answer key as those who may edit the form see it.
type QuizState struct {
	Quiz
	Stale       []string `json:"stale" jsonschema:"questions whose key no longer fits the form; new answers wait until the key is saved again or the question is as it was"`
	Waiting     int      `json:"waiting" jsonschema:"answers that wait to be marked"`
	Changed     int      `json:"would_change" jsonschema:"answers whose result marking again would change"`
	Conditional []string `json:"conditional" jsonschema:"number and title of the questions hidden behind a condition right now; a hidden question does not count in the maximum, so check them before turning marking on"`
	Fields      []Field  `json:"-"`
	Steps       int      `json:"-"`
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func loadQuiz(ctx context.Context, q rowQuerier, formID string) (Quiz, error) {
	z := Quiz{Pass: defaultPass, Reveal: RevealPass, Items: []QuizItem{}}
	var items string
	err := q.QueryRowContext(ctx, `SELECT is_on, pass, tries, reveal, answers, rev FROM form_quizzes WHERE form_id = ?`, formID).
		Scan(&z.On, &z.Pass, &z.Tries, &z.Reveal, &items, &z.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return z, nil
	}
	if err != nil {
		return z, err
	}
	z.Items, err = keptItems(items)
	return z, err
}

func fieldsIn(ctx context.Context, tx *sql.Tx, formID string) ([]Field, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, data FROM live_records WHERE page_id = ? AND coll = 'fields' AND deleted = 0`, formID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var recs []live.Record
	for rows.Next() {
		r := live.Record{Coll: "fields"}
		var data string
		if err := rows.Scan(&r.ID, &data); err != nil {
			return nil, err
		}
		r.Data = json.RawMessage(data)
		recs = append(recs, r)
	}
	return Load(recs).Fields, rows.Err()
}

// OnStaleKey registers fn to be told once when the answer key of a form stops fitting its questions; call it before serving.
func (s *Service) OnStaleKey(fn func(formID string, editors []auth.User)) { s.onStaleKey = fn }

func (s *Service) editor(ctx context.Context, u auth.User, formID string) error {
	p, err := s.pages.Access(ctx, u.ID, formID)
	switch {
	case err != nil:
		return err
	case p.LiveKind != Kind.Name || u.External:
		return pages.ErrNotFound
	case p.MyRole < pages.RoleEdit:
		return pages.ErrForbidden
	}
	return nil
}

// Quiz returns how a form marks its answers, the answer key included; only for those who may edit the form.
func (s *Service) Quiz(ctx context.Context, u auth.User, formID string) (QuizState, error) {
	if err := s.editor(ctx, u, formID); err != nil {
		return QuizState{}, err
	}
	return s.quizState(ctx, formID)
}

// Marks reports whether the form marks its answers.
func (s *Service) Marks(ctx context.Context, formID string) (bool, error) {
	q, err := loadQuiz(ctx, s.db, formID)
	return q.On, err
}

func (s *Service) quizState(ctx context.Context, formID string) (QuizState, error) {
	var st QuizState
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return st, err
	}
	f := Load(recs)
	st.Fields, st.Steps, st.Conditional = f.Fields, f.Sys.Steps, conditional(f.Fields)
	if st.Quiz, err = loadQuiz(ctx, s.db, formID); err != nil {
		return st, err
	}
	st.Stale = st.StaleItems(f.Fields)
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM form_quiz_results WHERE form_id = ? AND status = ?`, formID, ResultPending).Scan(&st.Waiting); err != nil {
		return st, err
	}
	if st.On && len(st.Stale) == 0 {
		var changed []quizResult
		if changed, err = remarked(ctx, s.db, formID, st.Quiz, f.Fields); err != nil {
			return st, err
		}
		st.Changed = len(changed)
	}
	return st, nil
}

// SaveQuiz replaces the marking settings and the answer key of a form; q.Rev is the one that was read. Answers already marked keep
// their result until MarkAgain.
func (s *Service) SaveQuiz(ctx context.Context, u auth.User, formID string, q Quiz) (QuizState, error) {
	if err := s.editor(ctx, u, formID); err != nil {
		return QuizState{}, err
	}
	clean, err := s.saveQuiz(ctx, u, formID, q)
	if err != nil {
		return QuizState{}, err
	}
	points := 0
	for _, it := range clean.Items {
		points += it.Points
	}
	s.audit(ctx, u.ID, "quiz_key", formID, map[string]any{"on": clean.On, "questions": len(clean.Items), "points": points, "pass": clean.Pass,
		"tries": clean.Tries, "reveal": clean.Reveal})
	st, err := s.quizState(ctx, formID)
	if err == nil && st.On && st.Changed == 0 && len(st.Stale) == 0 {
		_, err = s.db.ExecContext(ctx, `UPDATE form_quiz_results SET key_rev = ?1 WHERE form_id = ?2 AND key_rev <> ?1
			AND EXISTS (SELECT 1 FROM form_quizzes WHERE form_id = ?2 AND rev = ?1)`, st.Rev, formID)
	}
	return st, err
}

func (s *Service) saveQuiz(ctx context.Context, u auth.User, formID string, q Quiz) (Quiz, error) {
	defer s.lock(formID)()
	was, err := loadQuiz(ctx, s.db, formID)
	if err == nil {
		err = s.keyWritable(ctx, s.db, formID, q)
	}
	if err != nil {
		return q, err
	}
	if _, _, err := s.sync(ctx, formID); err != nil {
		if q.On || was.Rev == 0 {
			return q, noRoomForMarks(err)
		}
		log.Printf("form %s: marking is saved without its answer sheet: %v", formID, err)
	}
	var clean Quiz
	err = s.srv.Together(ctx, func() ([]live.Change, func(context.Context, *sql.Tx) error, error) {
		_, recs, err := s.store.Snapshot(ctx, formID)
		if err != nil {
			return nil, nil, err
		}
		f := Load(recs)
		switch {
		case q.On && f.Sys.Steps > 0:
			return nil, nil, invalid(quizWithSteps)
		case q.On && q.Tries > 0 && f.Settings.Public == 1:
			return nil, nil, invalid("biểu mẫu đang nhận câu trả lời qua liên kết công khai, hãy tắt mục đó trước khi giới hạn số lượt làm bài")
		}
		if clean, err = q.clean(f.Fields); err != nil {
			if q.On || !was.On {
				return nil, nil, err
			}
			clean = was
			clean.On = false
		}
		f.Sys.Quiz, f.Sys.Tries = clean.marks()
		changes, err := s.markColumns(ctx, f)
		if err != nil {
			return nil, nil, err
		}
		sys, err := json.Marshal(f.Sys)
		changes = append(changes, live.Change{PageID: formID, Kind: Kind.Name, MaxOps: 1, Ops: []live.Op{{Op: "set", Coll: "sys", ID: "form", Data: sys}}})
		return changes, func(ctx context.Context, tx *sql.Tx) error { return s.storeKey(ctx, tx, u, formID, clean, q.Rev) }, err
	})
	return clean, noRoomForMarks(err)
}

func (s *Service) markColumns(ctx context.Context, f *Form) ([]live.Change, error) {
	if f.Sys.Quiz == 0 {
		return nil, nil
	}
	_, recs, err := s.store.Snapshot(ctx, f.Sys.Sheet)
	if err != nil {
		return nil, err
	}
	ids, err := newIDs()
	if err != nil {
		return nil, err
	}
	ops, lay, err := Append(recs, f.Sys.Layout, f.Heads(), nil, ids)
	f.Sys.Layout = lay
	if err != nil || len(ops) == 0 {
		return nil, err
	}
	return []live.Change{{PageID: f.Sys.Sheet, Kind: sheet.Kind.Name, MaxOps: sheet.MaxWriteOps, Ops: ops}}, nil
}

func (s *Service) storeKey(ctx context.Context, tx *sql.Tx, u auth.User, formID string, q Quiz, rev int64) error {
	if err := cmp.Or(pages.StillEditor(ctx, tx, formID, u.ID), s.keyWritable(ctx, tx, formID, q)); err != nil {
		return err
	}
	was, err := loadQuiz(ctx, tx, formID)
	if err != nil {
		return err
	}
	if was.Rev != rev {
		return ErrQuizChanged
	}
	items, err := keepItems(q.Items)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO form_quizzes(form_id, is_on, pass, tries, reveal, answers) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(form_id) DO UPDATE SET is_on = excluded.is_on, pass = excluded.pass, tries = excluded.tries, reveal = excluded.reveal,
			answers = excluded.answers, rev = rev + 1, stale_told = 0`, formID, q.On, q.Pass, q.Tries, q.Reveal, items)
	return err
}

func noRoomForMarks(err error) error {
	if errors.Is(err, live.ErrLimit) || errors.Is(err, sheet.ErrTooMany) {
		return invalid("bảng câu trả lời không còn chỗ để thêm cột điểm (tối đa {0} cột), nên cách chấm chưa được lưu. Hãy xoá bớt cột hoặc dòng trong bảng rồi lưu lại", sheet.MaxCols)
	}
	return err
}

func (q Quiz) marks() (on, tries int) {
	if !q.On {
		return 0, 0
	}
	return 1, q.Tries
}

func (s *Service) keyWritable(ctx context.Context, q rowQuerier, formID string, z Quiz) error {
	if z.On {
		return s.writable(ctx, q, formID)
	}
	return pages.CheckUnlocked(ctx, q, formID)
}

func (s *Service) writable(ctx context.Context, q rowQuerier, formID string) error {
	form, sheet, err := pages.FormLocks(ctx, q, formID)
	if err == nil && (form || sheet) {
		return pages.ErrLocked
	}
	return err
}

func followKey(ctx context.Context, tx *sql.Tx, b live.IndexBatch) ([]live.Assigned, error) {
	if !slices.ContainsFunc(b.Changed, func(r live.Record) bool { return r.Coll == "fields" }) {
		return nil, nil
	}
	q, err := loadQuiz(ctx, tx, b.PageID)
	if err != nil || q.Rev == 0 {
		return nil, err
	}
	if q.On && !b.By.System() {
		if err := pages.StillEditor(ctx, tx, b.PageID, b.By.ID); errors.Is(err, pages.ErrForbidden) {
			return nil, &live.RefusedError{IDs: fieldIDs(b.Changed), Reason: questionsHeld}
		} else if err != nil {
			return nil, err
		}
	}
	was, err := fieldsIn(ctx, tx, b.PageID)
	if err != nil {
		return nil, err
	}
	moved, learned := false, false
	for _, r := range b.Changed {
		if r.Coll != "fields" {
			continue
		}
		i := slices.IndexFunc(q.Items, func(it QuizItem) bool { return it.ID == r.ID })
		if err := eachStep(fieldByID(was, r.ID), r.ID, b.Ops, func(old, now Field, names [][2]string) error {
			for _, n := range names {
				if i >= 0 && slices.Contains(q.Items[i].options, n[1]) {
					continue
				}
				if err := renameGiven(ctx, tx, b.PageID, old, n[0], n[1]); err != nil {
					return err
				}
			}
			if i < 0 {
				return nil
			}
			it, before := q.Items[i].follow(old, now, names), q.Items[i]
			moved = moved || !slices.Equal(it.Right, before.Right)
			learned = learned || it.label != before.label || !slices.Equal(it.options, before.options)
			q.Items[i] = it
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if !moved && !learned {
		return nil, nil
	}
	items, err := keepItems(q.Items)
	if err != nil {
		return nil, err
	}
	rev := q.Rev
	if moved {
		rev++
		if _, err := tx.ExecContext(ctx, `UPDATE form_quiz_results SET key_rev = ? WHERE form_id = ? AND key_rev = ?`, rev, b.PageID, q.Rev); err != nil {
			return nil, err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE form_quizzes SET answers = ?, rev = ? WHERE form_id = ?`, items, rev, b.PageID)
	return nil, err
}

func fieldIDs(recs []live.Record) []string {
	var ids []string
	for _, r := range recs {
		if r.Coll == "fields" {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func eachStep(f Field, id string, ops []live.Op, step func(old, now Field, names [][2]string) error) error {
	for _, o := range ops {
		if o.Coll != "fields" || o.ID != id {
			continue
		}
		d := o.Fields
		next := f
		switch o.Op {
		case "delete":
			f = Field{}
			continue
		case "set":
			d, next = nil, Field{ID: id}
			if json.Unmarshal(o.Data, &d) != nil {
				continue
			}
		}
		if raw, ok := d["type"]; ok {
			next.Type = str(raw)
		}
		if raw, ok := d["label"]; ok {
			next.Label = str(raw)
		}
		if raw, ok := d["options"]; ok {
			next.Options = nil
			_ = json.Unmarshal(raw, &next.Options)
		}
		var names [][2]string
		if json.Unmarshal(d[renamedKey], &names) != nil {
			names = nil
		}
		if err := step(f, next, renames(names, f.Options, next.Options)); err != nil {
			return err
		}
		f = next
	}
	return nil
}

func renames(names [][2]string, was, now []string) [][2]string {
	var out [][2]string
	from, to := map[string]int{}, map[string]int{}
	for _, n := range names {
		if i := slices.IndexFunc(out, func(o [2]string) bool { return o[1] == n[0] }); i >= 0 && !slices.Contains(was, n[0]) {
			out[i][1] = n[1]
		} else {
			out = append(out, n)
		}
	}
	for _, n := range out {
		from[n[0]]++
		to[n[1]]++
	}
	return slices.DeleteFunc(out, func(n [2]string) bool {
		return from[n[0]] > 1 || to[n[1]] > 1 || !slices.Contains(was, n[0]) || slices.Contains(now, n[0]) || slices.Contains(was, n[1]) || !slices.Contains(now, n[1])
	})
}

func renameGiven(ctx context.Context, tx *sql.Tx, formID string, f Field, from, to string) error {
	path := `$."` + f.ID + `"`
	var err error
	switch f.Type {
	case "choice":
		_, err = tx.ExecContext(ctx, `UPDATE form_quiz_results SET given = json_set(given, ?1, ?2)
			WHERE form_id = ?3 AND json_type(given, ?1) = 'text' AND json_extract(given, ?1) = ?4`, path, to, formID, from)
	case "multi":
		_, err = tx.ExecContext(ctx, `UPDATE form_quiz_results SET given = json_set(given, ?1, json((SELECT json_group_array(CASE value WHEN ?4 THEN ?2 ELSE value END)
			FROM json_each(form_quiz_results.given, ?1)))) WHERE form_id = ?3 AND json_type(given, ?1) = 'array'
			AND EXISTS (SELECT 1 FROM json_each(form_quiz_results.given, ?1) WHERE value = ?4)`, path, to, formID, from)
	}
	return err
}

// CopyKey gives a copy of a form the answer key of the form it was made from, when by may edit that one now.
func CopyKey(ctx context.Context, tx *sql.Tx, from string, by int64, to string) error {
	err := pages.StillEditor(ctx, tx, from, by)
	if errors.Is(err, pages.ErrForbidden) {
		return nil
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO form_quizzes(form_id, is_on, pass, tries, reveal, answers)
			SELECT ?, is_on, pass, tries, reveal, answers FROM form_quizzes WHERE form_id = ?`, to, from)
	}
	return err
}

func (s *Service) tellStale(ctx context.Context, formID string) error {
	q, err := loadQuiz(ctx, s.db, formID)
	if err != nil || !q.On {
		return err
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return err
	}
	stale := len(q.StaleItems(Load(recs).Fields)) > 0
	res, err := s.db.ExecContext(ctx, `UPDATE form_quizzes SET stale_told = ?1 WHERE form_id = ?2 AND stale_told <> ?1`, stale, formID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 || !stale || s.onStaleKey == nil {
		return err
	}
	editors, err := s.pages.Editors(ctx, formID)
	if err == nil {
		s.onStaleKey(formID, editors)
	}
	return err
}

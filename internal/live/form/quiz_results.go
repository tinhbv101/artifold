package form

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	papersListed = 50
	remarkBatch  = 200
	outOfTries   = "Bạn đã dùng hết số lượt làm bài."
	formMoved    = "Biểu mẫu vừa thay đổi trong lúc bạn gửi. Hãy xem lại rồi gửi lần nữa."
	sentOther    = "Lần gửi này đã được ghi nhận với câu trả lời khác, nên các câu trả lời mới chưa được ghi. Hãy tải lại trang rồi gửi lại."
	quizScript   = "Trang biểu mẫu này có mã riêng nên không nhận bài có chấm điểm. Hãy báo cho chủ biểu mẫu."
)

var (
	errOutOfTries = errors.New(outOfTries)
	errFormMoved  = errors.New(formMoved)
	errSentOther  = errors.New(sentOther)
)

type quizResult struct {
	ID, User    int64
	At          time.Time
	Given       map[string]json.RawMessage
	Marks       []Mark
	Status      string
	Score, Max  int
	KeyRev, Rev int64
	Row         string
}

const resultCols = `id, coalesce(user_id, 0), created_at, given, marks, status, score, max, key_rev, rev, sheet_row`

func scanResult(scan func(...any) error) (quizResult, error) {
	var r quizResult
	var at int64
	var given, marks string
	if err := scan(&r.ID, &r.User, &at, &given, &marks, &r.Status, &r.Score, &r.Max, &r.KeyRev, &r.Rev, &r.Row); err != nil {
		return r, err
	}
	r.At = time.Unix(at, 0).UTC()
	return r, errors.Join(json.Unmarshal([]byte(given), &r.Given), json.Unmarshal([]byte(marks), &r.Marks))
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func eachResult(ctx context.Context, q querier, where string, args []any, fn func(quizResult)) error {
	rows, err := q.QueryContext(ctx, `SELECT `+resultCols+` FROM form_quiz_results WHERE `+where, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanResult(rows.Scan)
		if err != nil {
			return err
		}
		fn(r)
	}
	return rows.Err()
}

func (r quizResult) remark(q Quiz, fields []Field) quizResult {
	r.Marks = q.grade(fields, r.Given, r.Marks)
	r.Status, r.Score, r.Max = outcome(r.Marks, q.Pass)
	return r
}

func sameMark(a, b Mark) bool {
	return a.ID == b.ID && a.Max == b.Max && (a.Got == nil) == (b.Got == nil) && (a.Got == nil || *a.Got == *b.Got)
}

func remarked(ctx context.Context, q querier, formID string, key Quiz, fields []Field) ([]quizResult, error) {
	var out []quizResult
	for last := int64(0); ; {
		read := 0
		err := eachResult(ctx, q, `form_id = ? AND id > ? AND (key_rev <> ? OR status = 'pending') ORDER BY id LIMIT ?`, []any{formID, last, key.Rev, remarkBatch}, func(r quizResult) {
			read, last = read+1, r.ID
			now := r.remark(key, fields)
			if now.Status != r.Status || now.Score != r.Score || now.Max != r.Max || !slices.EqualFunc(now.Marks, r.Marks, sameMark) {
				now.Given = nil
				out = append(out, now)
			}
		})
		if err != nil || read < remarkBatch {
			return out, err
		}
	}
}

func (s *Service) quizRefusal(ctx context.Context, q rowQuerier, formID string, z Quiz, by live.Submitter) (string, error) {
	switch {
	case !z.On || by.Public && z.Tries == 0:
		return "", nil
	case by.Public:
		return membersOnly, nil
	case !by.Shell:
		return quizScript, nil
	case z.Tries == 0:
		return "", nil
	}
	used, err := triesUsed(ctx, q, formID, by.UserID)
	if err == nil && used >= z.Tries {
		return outOfTries, nil
	}
	return "", err
}

func triesUsed(ctx context.Context, q rowQuerier, formID string, userID int64) (n int, err error) {
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM form_quiz_results WHERE user_id = ? AND form_id = ?`, userID, formID).Scan(&n)
	return n, err
}

func answersSum(answers map[string]json.RawMessage) (string, error) {
	data, err := json.Marshal(answers)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), err
}

func (s *Service) startResult(ctx context.Context, formID string, by live.Submitter, asked []Field, answers map[string]json.RawMessage, sent []Answer) (int64, error) {
	data, err := json.Marshal(sent)
	if err != nil {
		return 0, err
	}
	given := givenAnswers(asked, answers)
	givenJSON, err := json.Marshal(given)
	if err != nil {
		return 0, err
	}
	sum, err := answersSum(answers)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.writable(ctx, tx, formID); err != nil {
			return err
		}
		q, err := loadQuiz(ctx, tx, formID)
		if err != nil {
			return err
		}
		refusal, err := s.quizRefusal(ctx, tx, formID, q, by)
		if err != nil {
			return err
		}
		if refusal != "" {
			return errOutOfTries
		}
		fields, err := fieldsIn(ctx, tx, formID)
		if err != nil {
			return err
		}
		for _, f := range asked {
			if now := fieldByID(fields, f.ID); now.Type != f.Type || !slices.Equal(now.Options, f.Options) {
				return errFormMoved
			}
		}
		marks := q.grade(fields, given, nil)
		status, score, most := outcome(marks, q.Pass)
		marksJSON, err := json.Marshal(marks)
		if err != nil {
			return err
		}
		now := s.now().Unix()
		return tx.QueryRowContext(ctx, `INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev, sent, mirror_at, sent_id, sent_sum)
			VALUES (?, NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			formID, by.UserID, now, string(givenJSON), string(marksJSON), status, score, most, q.Rev, string(data), now, by.SentID, sum).Scan(&id)
	})
	return id, err
}

func (s *Service) sentBefore(ctx context.Context, formID string, by live.Submitter, answers map[string]json.RawMessage) (map[string]any, error) {
	if by.SentID == "" || !by.Public && !by.Shell {
		return nil, nil
	}
	var id int64
	var first string
	err := s.db.QueryRowContext(ctx, `SELECT id, sent_sum FROM form_quiz_results WHERE form_id = ? AND coalesce(user_id, 0) = ? AND sent_id = ? AND sent_id <> ''`,
		formID, by.UserID, by.SentID).Scan(&id, &first)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if sum, err := answersSum(answers); err != nil || sum != first {
		return nil, cmp.Or(err, errSentOther)
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return nil, err
	}
	f := Load(recs)
	reply := map[string]any{"ok": true, "confirm": cmp.Or(f.Settings.Confirm, defaultConfirm)}
	if text := leftOut(f.Fields, Shown(f.Fields, answers, f.takesFiles(by)), answers); text != "" {
		reply["note"] = text
	}
	q, err := loadQuiz(ctx, s.db, formID)
	if err == nil && q.On {
		reply["quiz"], err = s.ownResult(ctx, by.UserID, formID, q, id)
	}
	return reply, err
}

// QuizRight is a question of one's own answer with what would have been right.
type QuizRight struct {
	Label     string   `json:"label"`
	Yours     string   `json:"yours"`
	Right     []string `json:"right,omitempty"`
	Number    *float64 `json:"number,omitempty"`
	Tolerance float64  `json:"tolerance,omitempty"`
	Max       int      `json:"max"`
	Got       *int     `json:"got,omitempty"`
}

// QuizOwn is what a person sees of their own latest answer; only what the form's setting lets them see is filled in.
type QuizOwn struct {
	On     bool        `json:"on"`
	Status string      `json:"status,omitempty" jsonschema:"passed, failed or pending; none before the first answer"`
	Passed bool        `json:"passed" jsonschema:"one of the answers passed"`
	Score  *int        `json:"score,omitempty"`
	Max    *int        `json:"max,omitempty"`
	Tries  int         `json:"tries,omitempty" jsonschema:"tries the form gives, none without a limit"`
	Left   *int        `json:"left,omitempty" jsonschema:"tries left"`
	Right  []QuizRight `json:"right,omitempty"`
}

func answerText(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil && list != nil {
		return strings.Join(list, ", ")
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func (q Quiz) shows(r quizResult, fields []Field, over bool) QuizOwn {
	out := QuizOwn{On: q.On, Status: r.Status, Passed: r.Status == ResultPassed}
	if q.Reveal != RevealPass && r.Status != ResultPending {
		out.Score, out.Max = &r.Score, &r.Max
	}
	if q.Reveal != RevealAnswers || q.Tries == 0 || !over || r.User == 0 || len(q.StaleItems(fields)) > 0 {
		return out
	}
	for _, it := range q.Items {
		answer, asked := r.Given[it.ID]
		if !asked || it.Type == "longtext" {
			continue
		}
		one := QuizRight{Label: fieldByID(fields, it.ID).Label, Yours: answerText(answer), Right: it.Right, Number: it.Number, Tolerance: it.Tolerance, Max: it.Points}
		if i := slices.IndexFunc(r.Marks, func(m Mark) bool { return m.ID == it.ID }); i >= 0 {
			one.Max, one.Got = r.Marks[i].Max, r.Marks[i].Got
		}
		out.Right = append(out.Right, one)
	}
	return out
}

// OwnResult returns what userID may see of their own answers to a form that marks, their tries included.
func (s *Service) OwnResult(ctx context.Context, userID int64, formID string) (QuizOwn, error) {
	p, err := s.pages.Access(ctx, userID, formID)
	if err != nil {
		return QuizOwn{}, err
	}
	if p.LiveKind != Kind.Name {
		return QuizOwn{}, pages.ErrNotFound
	}
	q, err := loadQuiz(ctx, s.db, formID)
	if err != nil || !q.On {
		return QuizOwn{}, err
	}
	return s.ownResult(ctx, userID, formID, q, 0)
}

func (s *Service) ownResult(ctx context.Context, userID int64, formID string, q Quiz, id int64) (QuizOwn, error) {
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return QuizOwn{}, err
	}
	f := Load(recs)
	where, args := `user_id = ? AND form_id = ? ORDER BY id DESC LIMIT 1`, []any{userID, formID}
	if id != 0 {
		where, args = `id = ?`, []any{id}
	}
	var last quizResult
	if err := eachResult(ctx, s.db, where, args, func(r quizResult) { last = r }); err != nil {
		return QuizOwn{}, err
	}
	used := 0
	if userID != 0 {
		if used, err = triesUsed(ctx, s.db, formID, userID); err != nil {
			return QuizOwn{}, err
		}
	}
	out := QuizOwn{On: q.On}
	if last.ID != 0 {
		out = q.shows(last, f.Fields, used >= q.Tries || f.Settings.Closed == 1)
	}
	if q.Tries > 0 {
		left := max(0, q.Tries-used)
		out.Tries, out.Left = q.Tries, &left
	}
	if !out.Passed && userID != 0 {
		out.Passed, err = s.PassedQuiz(ctx, userID, formID)
	}
	return out, err
}

// PassedQuiz reports whether one of the answers userID sent to the form passed. An answer that waits to be marked has not passed.
func (s *Service) PassedQuiz(ctx context.Context, userID int64, formID string) (ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM form_quiz_results WHERE user_id = ? AND form_id = ? AND status = ?)`,
		userID, formID, ResultPassed).Scan(&ok)
	return ok, err
}

// PaperItem is a question of an answer that a person marks.
type PaperItem struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Answer string `json:"answer"`
	Max    int    `json:"max"`
	Got    *int   `json:"got,omitempty"`
}

// Paper is an answer with the questions a person marks. Name is empty for someone who may not read the answer sheet.
type Paper struct {
	ID     int64       `json:"id"`
	Rev    int64       `json:"rev" jsonschema:"send back the one you read"`
	At     time.Time   `json:"sent_at"`
	Name   string      `json:"name,omitempty"`
	Status string      `json:"status"`
	Items  []PaperItem `json:"questions" jsonschema:"what a person marks; none when only a repaired answer key is missing"`
}

func paperItems(r quizResult, q Quiz, fields []Field) []PaperItem {
	out := []PaperItem{}
	for _, m := range r.Marks {
		f := fieldByID(fields, m.ID)
		waitsForKey := slices.ContainsFunc(q.Items, func(it QuizItem) bool {
			return it.ID == m.ID && (it.staleOn(f) || !m.Hand && it.mark(f, r.Given[m.ID]) != nil)
		})
		if m.Got != nil && !m.Hand || waitsForKey || r.Given[m.ID] == nil {
			continue
		}
		out = append(out, PaperItem{ID: m.ID, Label: f.Label, Answer: answerText(r.Given[m.ID]), Max: m.Max, Got: m.Got})
	}
	return out
}

// Papers lists the answers that wait to be marked, oldest first, or with done the newest ones marked by hand, and whether there are more.
func (s *Service) Papers(ctx context.Context, u auth.User, formID string, done bool) ([]Paper, bool, error) {
	if err := s.editor(ctx, u, formID); err != nil {
		return nil, false, err
	}
	q, err := loadQuiz(ctx, s.db, formID)
	if err != nil {
		return nil, false, err
	}
	_, recs, err := s.store.Snapshot(ctx, formID)
	if err != nil {
		return nil, false, err
	}
	f := Load(recs)
	where := `form_id = ? AND status = 'pending' ORDER BY id LIMIT ?`
	if done {
		where = `form_id = ? AND status <> 'pending' AND EXISTS (SELECT 1 FROM json_each(marks) WHERE json_extract(value, '$.hand')) ORDER BY id DESC LIMIT ?`
	}
	var list []quizResult
	if err := eachResult(ctx, s.db, where, []any{formID, papersListed + 1}, func(r quizResult) { list = append(list, r) }); err != nil {
		return nil, false, err
	}
	more := len(list) > papersListed
	named := false
	if f.Sys.Sheet != "" {
		_, err := s.pages.Access(ctx, u.ID, f.Sys.Sheet)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			return nil, false, err
		}
		named = err == nil
	}
	out, names := []Paper{}, map[int64]string{0: guestName}
	for _, r := range list[:min(len(list), papersListed)] {
		p := Paper{ID: r.ID, Rev: r.Rev, At: r.At, Status: r.Status, Items: paperItems(r, q, f.Fields)}
		if named {
			if p.Name, err = s.name(ctx, names, r.User); err != nil {
				return nil, false, err
			}
		}
		out = append(out, p)
	}
	return out, more, nil
}

func saveResult(ctx context.Context, tx *sql.Tx, r quizResult, now int64) error {
	marks, err := json.Marshal(r.Marks)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE form_quiz_results SET marks = ?, status = ?, score = ?, max = ?, rev = rev + 1, mirror_at = ? WHERE id = ?`,
		string(marks), r.Status, r.Score, r.Max, now, r.ID)
	return err
}

// MarkPaper gives points by hand to questions of one answer; rev is the one that was read.
func (s *Service) MarkPaper(ctx context.Context, u auth.User, formID string, id, rev int64, points map[string]int) error {
	if err := s.editor(ctx, u, formID); err != nil {
		return err
	}
	if len(points) == 0 {
		return invalid("chưa có điểm nào để lưu")
	}
	err := s.changeResults(ctx, u, formID, func(tx *sql.Tx, q Quiz, fields []Field) error {
		r, err := scanResult(tx.QueryRowContext(ctx, `SELECT `+resultCols+` FROM form_quiz_results WHERE id = ? AND form_id = ?`, id, formID).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return pages.ErrNotFound
		}
		if err != nil {
			return err
		}
		if r.Rev != rev {
			return ErrQuizChanged
		}
		asks := paperItems(r, q, fields)
		for qid, got := range points {
			i := slices.IndexFunc(asks, func(it PaperItem) bool { return it.ID == qid })
			if i < 0 {
				return invalid("câu này không chấm tay được")
			}
			if got < 0 || got > asks[i].Max {
				return invalid("câu “{0}”: cho từ 0 đến {1} điểm", asks[i].Label, asks[i].Max)
			}
			at := slices.IndexFunc(r.Marks, func(m Mark) bool { return m.ID == qid })
			if m := &r.Marks[at]; m.Typed == nil || m.Got == nil || *m.Got != got {
				m.Got, m.Hand, m.Typed = &got, true, &got
			}
		}
		r.Status, r.Score, r.Max = outcome(r.Marks, q.Pass)
		return saveResult(ctx, tx, r, s.now().Unix())
	})
	if err == nil {
		s.audit(ctx, u.ID, "quiz_mark", formID, map[string]any{"answer": id})
	}
	return err
}

// MarkAgain marks the stored answers with the key of now, unless it changed since rev was read, and returns how many results changed.
func (s *Service) MarkAgain(ctx context.Context, u auth.User, formID string, rev int64) (int, error) {
	if err := s.editor(ctx, u, formID); err != nil {
		return 0, err
	}
	changed := 0
	err := s.changeResults(ctx, u, formID, func(tx *sql.Tx, q Quiz, fields []Field) error {
		if q.Rev != rev {
			return ErrQuizChanged
		}
		if len(q.StaleItems(fields)) > 0 {
			return invalid("đáp án không còn khớp với câu hỏi, hãy sửa và lưu đáp án trước khi chấm lại")
		}
		list, err := remarked(ctx, tx, formID, q, fields)
		if err != nil {
			return err
		}
		for _, r := range list {
			if err := saveResult(ctx, tx, r, s.now().Unix()); err != nil {
				return err
			}
		}
		changed = len(list)
		_, err = tx.ExecContext(ctx, `UPDATE form_quiz_results SET key_rev = ?1 WHERE form_id = ?2 AND key_rev <> ?1`, rev, formID)
		return err
	})
	if err != nil {
		return 0, err
	}
	s.audit(ctx, u.ID, "quiz_remark", formID, map[string]any{"changed": changed})
	return changed, nil
}

func (s *Service) changeResults(ctx context.Context, u auth.User, formID string, change func(tx *sql.Tx, q Quiz, fields []Field) error) error {
	err := s.changeLocked(ctx, u, formID, change)
	if err == nil {
		s.mirror(context.WithoutCancel(ctx), formID)
	}
	return err
}

func (s *Service) changeLocked(ctx context.Context, u auth.User, formID string, change func(tx *sql.Tx, q Quiz, fields []Field) error) error {
	defer s.lock(formID)()
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := cmp.Or(pages.StillEditor(ctx, tx, formID, u.ID), s.writable(ctx, tx, formID)); err != nil {
			return err
		}
		q, err := loadQuiz(ctx, tx, formID)
		if err != nil {
			return err
		}
		if !q.On {
			return invalid("biểu mẫu chưa bật chấm điểm")
		}
		fields, err := fieldsIn(ctx, tx, formID)
		if err != nil {
			return err
		}
		return change(tx, q, fields)
	})
}

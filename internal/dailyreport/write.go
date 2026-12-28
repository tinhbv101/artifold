package dailyreport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

const blankBraille = '\u2800'

func badPeople() error {
	return i18n.Wrap(pages.ErrInvalid, "hãy chọn từ 1 đến {0} người để hỏi", MaxPeople)
}

func fixedFields() error {
	return i18n.Wrap(pages.ErrInvalid, "múi giờ và không gian của báo cáo không đổi được, hãy tạo báo cáo mới")
}

func alreadyStopped() error {
	return i18n.Wrap(pages.ErrInvalid, "báo cáo này đã dừng, chỉ còn bớt người được")
}

func unseen(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r != blankBraille && !unicode.IsSpace(r) && unicode.IsGraphic(r) && !unicode.In(r, unicode.M, unicode.Other_Default_Ignorable_Code_Point)
	})
}

func cleanTitle(s string) (string, error) {
	s, ok := teamevents.CleanText(s, MaxTitle, false)
	if !ok || unseen(s) {
		return "", i18n.Wrap(pages.ErrInvalid, "tên báo cáo phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxTitle)
	}
	return s, nil
}

func cleanQuestions(list []string) ([]string, error) {
	out := []string{}
	for _, q := range list {
		q, ok := teamevents.CleanText(q, MaxQuestion, false)
		if !ok {
			return nil, i18n.Wrap(pages.ErrInvalid, "mỗi câu hỏi dài tối đa {0} ký tự, không có ký tự ẩn", MaxQuestion)
		}
		if !unseen(q) {
			out = append(out, q)
		}
	}
	if len(out) == 0 || len(out) > MaxQuestions {
		return nil, i18n.Wrap(pages.ErrInvalid, "hãy viết từ 1 đến {0} câu hỏi", MaxQuestions)
	}
	return out, nil
}

func (in Input) report() (r Report, err error) {
	if _, ok := teamevents.Zone(in.Zone); !ok {
		return r, i18n.Wrap(pages.ErrInvalid, "múi giờ không hợp lệ")
	}
	r.Zone, r.WorkspaceID = in.Zone, in.Workspace
	if r.Title, err = cleanTitle(in.Title); err != nil {
		return r, err
	}
	if r.Minute, err = minuteOf(in.Time); err != nil {
		return r, err
	}
	if r.mask, err = maskOf(in.Weekdays); err != nil {
		return r, err
	}
	r.Questions, err = cleanQuestions(in.Questions)
	return r, err
}

func (in Input) id(u auth.User) string {
	if in.Once == "" {
		return rand.Text()
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "report %d %q %q %q %q %q %q %d %d", u.ID, in.Once, in.Title, in.Zone, in.Time, in.Weekdays, in.Questions, in.Workspace, in.People))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16])
}

func (s *Service) inTx(ctx context.Context, do func(tx *sql.Tx, now time.Time) error) error {
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx, s.d.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

// Create stores a report. The job asks people, today as well when the hour has already passed; creating tells nobody.
func (s *Service) Create(ctx context.Context, u auth.User, in Input) (Report, error) {
	if u.External {
		return Report{}, pages.ErrNotFound
	}
	id := in.id(u)
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		if _, err := s.one(ctx, tx, u, id, now); !errors.Is(err, pages.ErrNotFound) {
			return err
		}
		self, err := s.d.Events.Eligible(ctx, tx, in.Workspace, []int64{u.ID})
		if err != nil {
			return err
		}
		if len(self) == 0 {
			return pages.ErrNotFound
		}
		r, err := in.report()
		if err != nil {
			return err
		}
		people, err := s.allowed(ctx, tx, in.Workspace, in.People)
		if err != nil {
			return err
		}
		if err := s.mayCreate(ctx, tx, u, now); err != nil {
			return err
		}
		questions, err := json.Marshal(r.Questions)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO daily_reports(id, workspace_id, title, author_id, zone, minute, weekdays, questions, next_at, created_at) VALUES (?, NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			id, r.WorkspaceID, r.Title, u.ID, r.Zone, r.Minute, r.mask, string(questions), r.nextAsk(now, false).Unix(), now.Unix())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return pages.ErrNotFound
		}
		return addPeople(ctx, tx, id, people, r.today(now))
	})
	if err != nil {
		return Report{}, err
	}
	return s.Get(ctx, u, id, "")
}

func (s *Service) mayCreate(ctx context.Context, tx *sql.Tx, u auth.User, now time.Time) error {
	var today, running int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE created_at > ?1),
			count(*) FILTER (WHERE stopped_at IS NULL OR EXISTS (SELECT 1 FROM daily_report_days d WHERE d.report_id = daily_reports.id AND d.ends_at > ?2)) FROM daily_reports WHERE author_id = ?3`,
		now.Add(-24*time.Hour).Unix(), now.Unix(), u.ID).Scan(&today, &running); err != nil {
		return err
	}
	if today >= MaxADay {
		return i18n.Wrap(pages.ErrInvalid, "bạn đã tạo {0} báo cáo trong 24 giờ qua, hãy đợi rồi tạo tiếp", MaxADay)
	}
	if running >= MaxRunning {
		return i18n.Wrap(pages.ErrInvalid, "bạn đang có {0} báo cáo chưa dừng hoặc đã hỏi hôm nay, hãy dừng bớt hoặc đợi tới ngày mai", MaxRunning)
	}
	return nil
}

func (s *Service) allowed(ctx context.Context, tx *sql.Tx, workspace int64, ids []int64) ([]int64, error) {
	people := slices.Clone(ids)
	slices.Sort(people)
	if people = slices.Compact(people); len(people) == 0 || len(people) > MaxPeople {
		return nil, badPeople()
	}
	found, err := s.d.Events.Eligible(ctx, tx, workspace, people)
	if err == nil && len(found) != len(people) {
		err = i18n.Wrap(pages.ErrInvalid, "chỉ hỏi được thành viên: người trong đội, hoặc người trong không gian đã chọn")
	}
	return people, err
}

func addPeople(ctx context.Context, tx *sql.Tx, id string, people []int64, from time.Time) error {
	for _, p := range people {
		if _, err := tx.ExecContext(ctx, `INSERT INTO daily_report_people(report_id, user_id, from_day) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, id, p, from.Format(time.DateOnly)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) editable(ctx context.Context, q teamevents.Querier, u auth.User, id string) (Report, error) {
	r, err := s.one(ctx, q, u, id, s.d.Now())
	if err == nil && !r.Mine {
		err = pages.ErrForbidden
	}
	return r, err
}

func (s *Service) own(ctx context.Context, u auth.User, id string) error {
	_, err := s.editable(ctx, s.d.DB, u, id)
	return err
}

// Update changes a report of u's own. A new hour or other days hold at once: when people were not asked yet today and the
// hour has passed, they are asked now, and never twice a day. Someone added after that is asked from the next time on.
func (s *Service) Update(ctx context.Context, u auth.User, id string, p Patch) (Report, error) {
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		r, err := s.editable(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if p.Version != nil && *p.Version != r.Version {
			return ErrStale
		}
		if r.Stopped && (p.Title != nil || p.Time != nil || p.Weekdays != nil || p.Questions != nil) {
			return alreadyStopped()
		}
		var asked bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM daily_report_days WHERE report_id = ? AND day = ?)`, id, r.today(now).Format(time.DateOnly)).Scan(&asked); err != nil {
			return err
		}
		if p.People != nil {
			if err := s.setPeople(ctx, tx, r, *p.People, asked, now); err != nil {
				return err
			}
		}
		return s.store(ctx, tx, r, p, asked, now)
	})
	if err != nil {
		return Report{}, err
	}
	return s.Get(ctx, u, id, "")
}

func (s *Service) store(ctx context.Context, tx *sql.Tx, r Report, p Patch, asked bool, now time.Time) (err error) {
	was := r
	if p.Title != nil {
		if r.Title, err = cleanTitle(*p.Title); err != nil {
			return err
		}
	}
	if p.Time != nil {
		if r.Minute, err = minuteOf(*p.Time); err != nil {
			return err
		}
	}
	if p.Weekdays != nil {
		if r.mask, err = maskOf(*p.Weekdays); err != nil {
			return err
		}
	}
	if p.Questions != nil {
		list, err := cleanQuestions(*p.Questions)
		if err != nil {
			return err
		}
		if latest := r.Latest(); !slices.Equal(list, latest) {
			r.Later, r.LaterFrom = list, r.today(now).AddDate(0, 0, 1).Format(time.DateOnly)
		}
	}
	next := sql.NullInt64{Int64: r.Next.Unix(), Valid: !r.Next.IsZero()}
	if r.Minute != was.Minute || r.mask != was.mask {
		next.Int64 = r.nextAsk(now, asked).Unix()
	}
	questions, err := json.Marshal(r.Questions)
	if err != nil {
		return err
	}
	later := []byte{}
	if r.Later != nil {
		if later, err = json.Marshal(r.Later); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE daily_reports SET title = ?, minute = ?, weekdays = ?, questions = ?, later = ?, later_from = ?, next_at = ?, version = version + 1 WHERE id = ?`,
		r.Title, r.Minute, r.mask, string(questions), string(later), r.LaterFrom, next, r.ID)
	return err
}

// Latest are the questions as they were last changed, also when they hold from tomorrow on.
func (r Report) Latest() []string {
	if r.Later != nil {
		return r.Later
	}
	return r.Questions
}

func (s *Service) setPeople(ctx context.Context, tx *sql.Tx, r Report, ids []int64, asked bool, now time.Time) error {
	people := append([]int64{}, ids...)
	if !r.Stopped {
		var err error
		if people, err = s.allowed(ctx, tx, r.WorkspaceID, ids); err != nil {
			return err
		}
	}
	text, err := json.Marshal(people)
	if err != nil {
		return err
	}
	if r.Stopped {
		var added bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM json_each(?2) WHERE value NOT IN (SELECT user_id FROM daily_report_people WHERE report_id = ?1))`, r.ID, string(text)).Scan(&added); err != nil {
			return err
		}
		if added {
			return alreadyStopped()
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM daily_report_people WHERE report_id = ?1 AND user_id NOT IN (SELECT value FROM json_each(?2))`, r.ID, string(text)); err != nil {
		return err
	}
	from := r.today(now)
	if asked {
		from = from.AddDate(0, 0, 1)
	}
	return addPeople(ctx, tx, r.ID, people, from)
}

// Stop ends the asking for good; the answers stay for the same people until they are a year old.
func (s *Service) Stop(ctx context.Context, u auth.User, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		if _, err := s.editable(ctx, tx, u, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE daily_reports SET stopped_at = ?, next_at = NULL, version = version + 1 WHERE id = ? AND stopped_at IS NULL`, now.Unix(), id)
		return err
	})
}

// Answer stores what u says on a day until it ends or the report is stopped. Version is the one of the answer that was read, 0 for the first one;
// with another one it changes nothing, unless the stored answer already says the same.
func (s *Service) Answer(ctx context.Context, u auth.User, id, day string, version int64, answers []string) error {
	return s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		r, err := s.one(ctx, tx, u, id, now)
		if err != nil {
			return err
		}
		if day == "" {
			return i18n.Wrap(pages.ErrInvalid, "hãy cho biết ngày của câu trả lời, dạng YYYY-MM-DD")
		}
		d, err := s.day(ctx, tx, r, day, now)
		if err != nil {
			return err
		}
		var stored string
		var has int64
		err = tx.QueryRowContext(ctx, `SELECT answers, version FROM daily_report_answers WHERE report_id = ? AND day = ? AND user_id = ?`, id, d.Day, u.ID).Scan(&stored, &has)
		if errors.Is(err, sql.ErrNoRows) {
			return i18n.Wrap(pages.ErrInvalid, "bạn không được hỏi trong ngày này")
		}
		if err != nil {
			return err
		}
		if r.Stopped {
			return i18n.Wrap(pages.ErrInvalid, "báo cáo này đã dừng, nên câu trả lời không được lưu")
		}
		if !d.Open {
			return i18n.Wrap(pages.ErrInvalid, "ngày này đã kết thúc theo múi giờ của báo cáo, nên câu trả lời không được lưu")
		}
		text, refused := cleanAnswers(answers, len(d.Questions))
		if refused == nil && has > 0 && text == stored {
			return nil
		}
		if version != has {
			return ErrStale
		}
		if refused != nil {
			return refused
		}
		_, err = tx.ExecContext(ctx, `UPDATE daily_report_answers SET answers = ?, version = version + 1 WHERE report_id = ? AND day = ? AND user_id = ?`, text, id, d.Day, u.ID)
		return err
	})
}

func cleanAnswers(answers []string, want int) (string, error) {
	if len(answers) != want {
		return "", i18n.Wrap(pages.ErrInvalid, "ngày này có {0} câu hỏi, hãy gửi đúng bấy nhiêu câu trả lời", want)
	}
	out, some := make([]string, want), false
	for i, a := range answers {
		text, ok := teamevents.CleanText(a, MaxAnswer, true)
		if !ok {
			return "", i18n.Wrap(pages.ErrInvalid, "mỗi câu trả lời dài tối đa {0} ký tự, không có ký tự ẩn", MaxAnswer)
		}
		if !unseen(text) {
			out[i], some = text, true
		}
	}
	if !some {
		return "", i18n.Wrap(pages.ErrInvalid, "hãy trả lời ít nhất một câu")
	}
	b, err := json.Marshal(out)
	return string(b), err
}

func (s *Service) push(notes []notify.Note) {
	if len(notes) > 0 {
		s.d.Push(notes)
	}
}

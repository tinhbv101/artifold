package timechoice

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

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

// Input is a new question. Starts are written as teamevents.Input takes them; every slot lasts Minutes. Workspace, Private,
// Place and Note are those of the event to come. The author is not among People: they take part at any of the times.
// Once, when set, is a random word: the same question sent again with it by the same author gives back the one already asked.
type Input struct {
	Title, Place, Note string
	Zone               string
	Minutes            int
	Starts             []string
	Workspace          int64
	Private            bool
	People             []int64
	Once               string
}

// Answer is what a person says about the slot N.
type Answer struct {
	Slot   int    `json:"slot" jsonschema:"the number of the slot, from 1"`
	Answer string `json:"answer" jsonschema:"yes, maybe (if needed) or no"`
}

func (in Input) check(now time.Time) (Input, []time.Time, error) {
	switch {
	case in.Minutes < MinMinutes || in.Minutes > MaxMinutes:
		return in, nil, i18n.Wrap(pages.ErrInvalid, "cuộc họp phải dài từ {0} đến {1} phút", MinMinutes, MaxMinutes)
	case len(in.Starts) < MinSlots || len(in.Starts) > MaxSlots:
		return in, nil, i18n.Wrap(pages.ErrInvalid, "hãy đưa ra từ {0} đến {1} khung giờ", MinSlots, MaxSlots)
	}
	starts := make([]time.Time, 0, len(in.Starts))
	var event teamevents.Event
	for _, text := range in.Starts {
		start, err := teamevents.At(text, in.Zone)
		if err != nil {
			return in, nil, err
		}
		end := start.Add(time.Duration(in.Minutes) * time.Minute)
		if !start.After(now) || end.After(now.AddDate(0, 0, AheadDays)) {
			return in, nil, i18n.Wrap(pages.ErrInvalid, "mỗi khung giờ phải ở sau lúc này và trong vòng {0} ngày tới", AheadDays)
		}
		if event, err = teamevents.Draft(in.event(start, end)); err != nil {
			return in, nil, err
		}
		starts = append(starts, start)
	}
	in.Title, in.Place, in.Note = event.Title, event.Place, event.Note
	slices.SortFunc(starts, time.Time.Compare)
	if len(slices.CompactFunc(slices.Clone(starts), time.Time.Equal)) != len(starts) {
		return in, nil, i18n.Wrap(pages.ErrInvalid, "có hai khung giờ giống nhau")
	}
	return in, starts, nil
}

func (in Input) id(u auth.User) string {
	if in.Once == "" {
		return rand.Text()
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %q %q %q %q %q %d %q %d %t %d", u.ID, in.Once, in.Title, in.Place, in.Note, in.Zone, in.Minutes, in.Starts, in.Workspace, in.Private, in.People))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:16])
}

func badPeople() error {
	return i18n.Wrap(pages.ErrInvalid, "hãy chọn từ 1 đến {0} người để hỏi", MaxPeople)
}

func (in Input) event(start, end time.Time) teamevents.Input {
	return teamevents.Input{Title: in.Title, Place: in.Place, Note: in.Note, Zone: in.Zone, Workspace: in.Workspace, Private: in.Private, People: in.People,
		Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)}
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

func (s *Service) push(notes []notify.Note) {
	if len(notes) > 0 {
		s.d.Push(notes)
	}
}

// Ask stores a question and tells the people it asks.
func (s *Service) Ask(ctx context.Context, u auth.User, in Input) (Choice, error) {
	if u.External {
		return Choice{}, pages.ErrNotFound
	}
	people := slices.DeleteFunc(slices.Clone(in.People), func(id int64) bool { return id == u.ID })
	slices.Sort(people)
	if people = slices.Compact(people); len(people) == 0 || len(people) > MaxPeople {
		return Choice{}, badPeople()
	}
	id := in.id(u)
	var notes []notify.Note
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		if _, err := s.one(ctx, tx, u, id, now); !errors.Is(err, pages.ErrNotFound) {
			return err
		}
		in, starts, err := in.check(now)
		if err != nil {
			return err
		}
		if err := s.mayAsk(ctx, tx, u, in.Workspace, people, now); err != nil {
			return err
		}
		if err := s.insert(ctx, tx, u, id, in, starts, people, now); err != nil {
			return err
		}
		c, err := s.one(ctx, tx, u, id, now)
		if err != nil {
			return err
		}
		if notes, err = notify.EventNotes(c.ref(notify.TimesAsked), u.ID, people); err == nil {
			notes, err = s.d.Notify.InsertTx(ctx, tx, notes)
		}
		return err
	})
	if err != nil {
		return Choice{}, err
	}
	s.push(notes)
	return s.Get(ctx, u, id)
}

func (s *Service) mayAsk(ctx context.Context, tx *sql.Tx, u auth.User, workspace int64, people []int64, now time.Time) error {
	self, err := s.d.Events.Eligible(ctx, tx, workspace, []int64{u.ID})
	if err != nil {
		return err
	}
	if len(self) == 0 {
		return pages.ErrNotFound
	}
	found, err := s.d.Events.Eligible(ctx, tx, workspace, people)
	if err != nil {
		return err
	}
	if len(found) != len(people) {
		return i18n.Wrap(pages.ErrInvalid, "chỉ hỏi được thành viên: người trong đội, hoặc người trong không gian đã chọn")
	}
	dayAgo := now.Add(-24 * time.Hour).Unix()
	var today int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM time_choices WHERE author_id = ? AND created_at > ?`, u.ID, dayAgo).Scan(&today); err != nil {
		return err
	}
	if today >= MaxADay {
		return i18n.Wrap(pages.ErrInvalid, "bạn đã gửi {0} câu hỏi giờ rảnh trong 24 giờ qua, hãy đợi rồi hỏi tiếp", MaxADay)
	}
	ids, err := json.Marshal(people)
	if err != nil {
		return err
	}
	var tired string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(m.name, ''), m.email) FROM time_choices c JOIN time_choice_people p ON p.choice_id = c.id JOIN users m ON m.id = p.user_id
		WHERE c.author_id = ? AND c.closed_at IS NULL AND (c.closes_at > ? OR c.created_at > ?) AND p.user_id IN (SELECT value FROM json_each(?)) GROUP BY m.id HAVING count(*) >= ? ORDER BY 1 LIMIT 1`,
		u.ID, now.Unix(), dayAgo, string(ids), MaxSamePerson).Scan(&tired)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return i18n.Wrap(pages.ErrInvalid, "bạn đang có {0} câu hỏi chưa đóng gửi cho {1}, hãy chọn giờ hoặc đóng bớt; câu có giờ đã qua vẫn tính trong 24 giờ từ lúc gửi", MaxSamePerson, tired)
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, u auth.User, id string, in Input, starts []time.Time, people []int64, now time.Time) error {
	at := make([]int64, len(starts))
	for i, t := range starts {
		at[i] = t.Unix()
	}
	text, errText := json.Marshal(at)
	asked, errAsked := json.Marshal(people)
	if err := errors.Join(errText, errAsked); err != nil {
		return err
	}
	closes := starts[len(starts)-1]
	remind := closes.Add(-remindLead)
	if _, err := tx.ExecContext(ctx, `INSERT INTO time_choices(id, workspace_id, private, title, place, note, author_id, zone, minutes, starts, closes_at, remind_at, created_at, decider_id)
		VALUES (?1, NULLIF(?2, 0), ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, (SELECT id FROM users WHERE email = ?14 AND id IN (SELECT value FROM json_each(?15))))`, id, in.Workspace, in.Private, in.Title, in.Place, in.Note, u.ID, in.Zone, in.Minutes, string(text), closes.Unix(),
		sql.NullInt64{Int64: remind.Unix(), Valid: remind.After(now)}, now.Unix(), s.d.AdminEmail, string(asked)); err != nil {
		return err
	}
	for _, p := range people {
		if _, err := tx.ExecContext(ctx, `INSERT INTO time_choice_people(choice_id, user_id) VALUES (?, ?)`, id, p); err != nil {
			return err
		}
	}
	return nil
}

func (c Choice) ref(what string) notify.EventRef {
	return notify.EventRef{What: what, ID: c.ID, Title: c.Title, Start: c.Closes.Unix(), Zone: c.Zone}
}

// Answer stores what u says about the slots; a slot left out keeps its answer. Every slot that has not begun needs one, and
// no answer changes once its slot has.
func (s *Service) Answer(ctx context.Context, u auth.User, id string, answers []Answer) error {
	return s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		c, err := s.one(ctx, tx, u, id, now)
		switch {
		case err != nil:
			return err
		case !c.Asked:
			return pages.ErrForbidden
		case c.State != Open:
			return i18n.Wrap(pages.ErrInvalid, "câu hỏi này đã đóng, nên câu trả lời không được lưu")
		}
		for _, a := range answers {
			if _, ok := c.slot(a.Slot); !ok || !slices.Contains([]string{Yes, Maybe, No}, a.Answer) {
				return i18n.Wrap(pages.ErrInvalid, "mỗi câu trả lời cần số của một khung giờ và một trong: yes, maybe, no")
			}
			slot := &c.Slots[a.Slot-1]
			if slot.Over && slot.Mine != a.Answer {
				return i18n.Wrap(pages.ErrInvalid, "khung giờ số {0} đã bắt đầu, nên câu trả lời cho khung đó không đổi được nữa", a.Slot)
			}
			slot.Mine = a.Answer
		}
		words := make([]string, len(c.Slots))
		for i, slot := range c.Slots {
			if slot.Mine == "" && !slot.Over {
				return i18n.Wrap(pages.ErrInvalid, "hãy trả lời cho mọi khung giờ")
			}
			words[i] = slot.Mine
		}
		_, err = tx.ExecContext(ctx, `UPDATE time_choice_people SET answers = ? WHERE choice_id = ? AND user_id = ?`, strings.Join(words, ","), id, u.ID)
		return err
	})
}

func (s *Service) own(ctx context.Context, tx *sql.Tx, u auth.User, id string, now time.Time) (Choice, error) {
	c, err := s.one(ctx, tx, u, id, now)
	if err == nil && !c.CanDecide {
		err = pages.ErrForbidden
	}
	return c, err
}

func alreadyClosed() error {
	return i18n.Wrap(pages.ErrInvalid, "câu hỏi này đã đóng, không chọn giờ được nữa")
}

// Decide closes the question with the slot n and makes the event for everyone who may still take part. Choosing the same
// slot again changes nothing and gives the same answer; another one is refused.
func (s *Service) Decide(ctx context.Context, u auth.User, id string, n int) (Choice, error) {
	committed := func() {}
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		c, err := s.own(ctx, tx, u, id, now)
		if err != nil {
			return err
		}
		slot, ok := c.slot(n)
		switch {
		case !ok:
			return i18n.Wrap(pages.ErrInvalid, "không có khung giờ này")
		case c.State == Decided && c.Chosen == n:
			return nil
		case c.State == Decided:
			return i18n.Wrap(pages.ErrInvalid, "đã chọn một giờ khác cho câu hỏi này")
		case c.State != Open:
			return alreadyClosed()
		case slot.Over:
			return i18n.Wrap(pages.ErrInvalid, "khung giờ này đã bắt đầu, hãy chọn giờ khác")
		}
		if err := closeOpen(ctx, tx, id, n, now); err != nil {
			return err
		}
		event, done, err := s.makeEvent(ctx, tx, u, c, slot)
		if err != nil {
			return err
		}
		committed = done
		_, err = tx.ExecContext(ctx, `UPDATE time_choices SET event_id = ? WHERE id = ?`, event, id)
		return err
	})
	if err != nil {
		return Choice{}, err
	}
	committed()
	return s.Get(ctx, u, id)
}

func closeOpen(ctx context.Context, tx *sql.Tx, id string, chosen int, now time.Time) error {
	res, err := tx.ExecContext(ctx, `UPDATE time_choices SET closed_at = ?, chosen = ?, remind_at = NULL WHERE id = ? AND closed_at IS NULL`, now.Unix(), chosen, id)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err == nil && changed == 0 {
		err = alreadyClosed()
	}
	return err
}

func (s *Service) makeEvent(ctx context.Context, tx *sql.Tx, u auth.User, c Choice, slot Slot) (id string, committed func(), err error) {
	people, _, err := answersOf(ctx, tx, c.ID)
	if err != nil {
		return "", nil, err
	}
	if people, err = s.d.Events.Eligible(ctx, tx, c.WorkspaceID, append(people, c.authorID)); err != nil {
		return "", nil, err
	}
	in := Input{Title: c.Title, Place: c.Place, Note: c.Note, Zone: c.Zone, Workspace: c.WorkspaceID, Private: c.Private, People: people}
	return s.d.Events.CreateTx(ctx, tx, u, in.event(slot.Start, slot.End))
}

func answersOf(ctx context.Context, tx *sql.Tx, id string) (people, silent []int64, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT user_id, answers = '' FROM time_choice_people WHERE choice_id = ? ORDER BY user_id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p int64
		var none bool
		if err := rows.Scan(&p, &none); err != nil {
			return nil, nil, err
		}
		if people = append(people, p); none {
			silent = append(silent, p)
		}
	}
	return people, silent, rows.Err()
}

// Close ends a question without choosing a time. Nobody is told.
func (s *Service) Close(ctx context.Context, u auth.User, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		c, err := s.own(ctx, tx, u, id, now)
		switch {
		case err != nil:
			return err
		case c.State == Decided:
			return i18n.Wrap(pages.ErrInvalid, "câu hỏi này đã có giờ; hãy huỷ sự kiện nếu không họp nữa")
		case c.State == Closed:
			return nil
		}
		return closeOpen(ctx, tx, id, 0, now)
	})
}

const remindAtOnce = 200

// SendReminders tells people who have not answered that a question closes within a day. Running it twice, or after a pause,
// tells each of them once and never about a question that is closed.
func (s *Service) SendReminders(ctx context.Context) error {
	for {
		due, err := s.due(ctx)
		if err != nil {
			return err
		}
		var failed []error
		for _, id := range due {
			if err := s.remind(ctx, id); err != nil {
				failed = append(failed, fmt.Errorf("question %s: %w", id, err))
			}
		}
		if len(failed) > 0 || len(due) < remindAtOnce {
			return errors.Join(failed...)
		}
	}
}

func (s *Service) due(ctx context.Context) ([]string, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT id FROM time_choices WHERE remind_at <= ? ORDER BY remind_at LIMIT ?`, s.d.Now().Unix(), remindAtOnce)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) remind(ctx context.Context, id string) error {
	var notes []notify.Note
	err := s.inTx(ctx, func(tx *sql.Tx, now time.Time) error {
		var closes, workspace int64
		c := Choice{ID: id}
		err := tx.QueryRowContext(ctx, `UPDATE time_choices SET remind_at = NULL WHERE id = ? AND remind_at IS NOT NULL
			RETURNING title, zone, closes_at, COALESCE(workspace_id, 0)`, id).Scan(&c.Title, &c.Zone, &closes, &workspace)
		if errors.Is(err, sql.ErrNoRows) || err == nil && closes <= now.Unix() {
			return nil
		}
		if err != nil {
			return err
		}
		c.Closes = time.Unix(closes, 0)
		_, silent, err := answersOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if silent, err = s.d.Events.Eligible(ctx, tx, workspace, silent); err != nil {
			return err
		}
		for _, p := range silent {
			one, err := notify.EventNotes(c.ref(notify.TimesSoon), p, []int64{p})
			if err != nil {
				return err
			}
			notes = append(notes, one...)
		}
		notes, err = s.d.Notify.InsertTx(ctx, tx, notes)
		return err
	})
	if err == nil {
		s.push(notes)
	}
	return err
}

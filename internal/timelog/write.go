package timelog

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/workload"
)

// Input is time to write down for a card; Day is today when empty.
type Input struct {
	Page, Card string
	Hours      float64
	Day, Note  string
}

// Patch changes an entry; what is nil stays as it is.
type Patch struct {
	Hours *float64
	Day   *string
	Note  *string
}

func hoursOf(h float64) (workload.Hours, error) {
	n := math.Round(h * 100)
	if !(math.Abs(h*100-n) < 1e-6) || n < float64(MinHours) || n > float64(MaxHours) {
		return 0, i18n.Wrap(pages.ErrInvalid, "số giờ từ 0,25 đến 24, tối đa hai chữ số thập phân")
	}
	return workload.Hours(n), nil
}

const emojiJoiner = '\u200d'

func noteOf(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	hidden := func(r rune) bool { return r != emojiJoiner && !unicode.IsGraphic(r) }
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxNote || strings.ContainsFunc(s, hidden) {
		return "", i18n.Wrap(pages.ErrInvalid, "ghi chú dài tối đa {0} ký tự, không có ký tự ẩn", MaxNote)
	}
	if strings.Trim(s, " "+string(emojiJoiner)) == "" {
		return "", nil
	}
	return s, nil
}

func (s *Service) checkDay(day string) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || day < firstDay {
		return badDay()
	}
	if day > s.Today() {
		return i18n.Wrap(pages.ErrInvalid, "chưa ghi được giờ cho ngày sau hôm nay")
	}
	return nil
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

func roomOn(ctx context.Context, tx *sql.Tx, u auth.User, id, day string, hours workload.Hours) error {
	var n int
	var sum workload.Hours
	err := tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(hours), 0) FROM time_log WHERE user_id = ? AND day = ? AND id <> ?`, u.ID, day, id).Scan(&n, &sum)
	switch {
	case err != nil:
		return err
	case n >= MaxPerDay:
		return i18n.Wrap(pages.ErrInvalid, "mỗi ngày ghi được tối đa {0} lần và ngày {1} đã đủ, hãy sửa hoặc xoá bớt một lần", MaxPerDay, day)
	case sum+hours > MaxHours:
		return i18n.Wrap(pages.ErrInvalid, "một ngày có tối đa 24 giờ và các lần ghi khác của ngày {0} đã có {1} giờ, hãy nhập đúng số giờ hoặc sửa, xoá bớt lần khác", day, sum)
	}
	return nil
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, u auth.User, id string, page any, card, day string, hours workload.Hours, note string, sealed bool) error {
	if err := roomOn(ctx, tx, u, id, day, hours); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, note, created_at, sealed) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, u.ID, page, card, day, int64(hours), note, s.d.Now().Unix(), sealed)
	return err
}

// Add writes time down for a card. Whoever may edit the board or has the card may do it, also while the page is locked.
func (s *Service) Add(ctx context.Context, u auth.User, in Input) (out Entry, err error) {
	if err := s.seen(ctx, u, in.Page); err != nil {
		return Entry{}, err
	}
	if _, err := s.mayLog(ctx, s.d.DB, u, in.Page, in.Card); err != nil {
		return Entry{}, err
	}
	if in.Day == "" {
		in.Day = s.Today()
	}
	hours, err := hoursOf(in.Hours)
	if err == nil {
		in.Note, err = noteOf(in.Note)
	}
	if err == nil {
		err = s.checkDay(in.Day)
	}
	if err != nil {
		return Entry{}, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.mayLog(ctx, tx, u, in.Page, in.Card); err != nil {
			return err
		}
		id := rand.Text()
		if err := s.insert(ctx, tx, u, id, in.Page, in.Card, in.Day, hours, in.Note, false); err != nil {
			return err
		}
		out, err = s.entry(ctx, tx, u, id)
		return err
	})
	return out, err
}

// Change changes one of the person's own entries, also when its card, its page or the access to it is gone.
func (s *Service) Change(ctx context.Context, u auth.User, id string, p Patch) (out Entry, err error) {
	if u.External {
		return Entry{}, pages.ErrNotFound
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		x, err := s.entry(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if p.Hours != nil {
			if x.Hours, err = hoursOf(*p.Hours); err != nil {
				return err
			}
		}
		if p.Note != nil {
			if x.Note, err = noteOf(*p.Note); err != nil {
				return err
			}
		}
		if p.Day != nil && *p.Day != x.Day {
			if err := s.checkDay(*p.Day); err != nil {
				return err
			}
			x.Day = *p.Day
		}
		if err := roomOn(ctx, tx, u, id, x.Day, x.Hours); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE time_log SET day = ?, hours = ?, note = ? WHERE id = ? AND user_id = ?`, x.Day, int64(x.Hours), x.Note, id, u.ID); err != nil {
			return err
		}
		out = x
		return nil
	})
	return out, err
}

// Delete removes one of the person's own entries.
func (s *Service) Delete(ctx context.Context, u auth.User, id string) error {
	if u.External {
		return pages.ErrNotFound
	}
	res, err := s.d.DB.ExecContext(ctx, `DELETE FROM time_log WHERE id = ? AND user_id = ?`, id, u.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	return nil
}

// Start starts the person's clock on a card, under the rules of Add. When it runs on that card already, that clock is
// returned; one that runs elsewhere has to be stopped first.
func (s *Service) Start(ctx context.Context, u auth.User, page, card string) (out Clock, err error) {
	if err := s.seen(ctx, u, page); err != nil {
		return Clock{}, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.mayLog(ctx, tx, u, page, card); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO time_clocks(user_id, id, page_id, card_id, started_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(user_id) DO NOTHING`,
			u.ID, rand.Text(), page, card, s.d.Now().Unix()); err != nil {
			return err
		}
		c, err := s.clock(ctx, tx, u)
		if err != nil {
			return err
		}
		if c.Page != page || c.Card != card {
			return i18n.Wrap(pages.ErrInvalid, "đồng hồ của bạn đang chạy ở thẻ khác, hãy dừng nó trước")
		}
		out = *c
		return nil
	})
	return out, err
}

func stopped() error {
	return i18n.Wrap(pages.ErrInvalid, "đồng hồ này không còn chạy")
}

// StoppedError means that the clock was stopped before with other values than these; Saved is what was written down then.
type StoppedError struct {
	error
	Saved Entry
}

func (e *StoppedError) Unwrap() error { return e.error }

func stoppedBefore(x Entry) error {
	if x.Note == "" {
		return &StoppedError{i18n.Wrap(pages.ErrInvalid, "đồng hồ này đã dừng trước đó và đã ghi {0} giờ cho ngày {1}, số vừa nhập chưa được lưu", x.Hours, x.Day), x}
	}
	return &StoppedError{i18n.Wrap(pages.ErrInvalid, "đồng hồ này đã dừng trước đó và đã ghi {0} giờ cho ngày {1} với ghi chú “{2}”, số vừa nhập chưa được lưu", x.Hours, x.Day, x.Note), x}
}

// Stop writes down what the clock id ran for, on the day it was started, and hours instead when they are not 0. An empty id
// means the clock that runs now. The entry takes the id of the clock, so stopping it again returns the same entry, or a
// *StoppedError when other values are given. When the hours do not fit in the day the clock goes on. It asks for nothing but
// the clock itself: its card or page may be gone.
func (s *Service) Stop(ctx context.Context, u auth.User, id string, hours float64, note string) (out Entry, err error) {
	if u.External {
		return Entry{}, pages.ErrNotFound
	}
	if note, err = noteOf(note); err != nil {
		return Entry{}, err
	}
	var typed workload.Hours
	if hours != 0 {
		if typed, err = hoursOf(hours); err != nil {
			return Entry{}, err
		}
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		c, err := s.clock(ctx, tx, u)
		if err != nil {
			return err
		}
		if c == nil || id != "" && c.ID != id {
			if out, err = s.entry(ctx, tx, u, id); errors.Is(err, pages.ErrNotFound) {
				return stopped()
			}
			if err == nil && (typed != 0 && typed != out.Hours || note != "" && note != out.Note) {
				err = stoppedBefore(out)
			}
			return err
		}
		ran := c.Ran
		switch {
		case typed != 0:
			ran = typed
		case c.Asks && c.Ran < MinHours:
			return i18n.Wrap(pages.ErrInvalid, "đồng hồ chạy chưa đến 15 phút, hãy nhập số giờ hoặc bỏ đồng hồ")
		case c.Asks:
			return i18n.Wrap(pages.ErrInvalid, "đồng hồ đã chạy quá 12 giờ, hãy nhập số giờ thật")
		}
		var page sql.NullString
		var card string
		var sealed bool
		if err := tx.QueryRowContext(ctx, `DELETE FROM time_clocks WHERE user_id = ? RETURNING page_id, card_id, sealed`, u.ID).Scan(&page, &card, &sealed); err != nil {
			return err
		}
		if err := s.insert(ctx, tx, u, c.ID, page, card, min(c.Started.Format(time.DateOnly), s.Today()), ran, note, sealed); err != nil {
			return err
		}
		out, err = s.entry(ctx, tx, u, c.ID)
		return err
	})
	return out, err
}

// Discard throws the clock id away without writing anything down.
func (s *Service) Discard(ctx context.Context, u auth.User, id string) error {
	if u.External {
		return pages.ErrNotFound
	}
	res, err := s.d.DB.ExecContext(ctx, `DELETE FROM time_clocks WHERE user_id = ? AND id = ?`, u.ID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return stopped()
	}
	return nil
}

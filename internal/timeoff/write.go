package timeoff

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func checkDays(from, to string) error {
	first, errFrom := time.Parse(time.DateOnly, from)
	last, errTo := time.Parse(time.DateOnly, to)
	switch {
	case errFrom != nil || errTo != nil || last.Before(first):
		return badDays()
	case first.Year() < firstYear || last.Year() > lastYear:
		return i18n.Wrap(pages.ErrInvalid, "ngày vắng phải nằm trong các năm {0} đến {1}", firstYear, lastYear)
	case last.Sub(first) >= MaxDays*24*time.Hour:
		return i18n.Wrap(pages.ErrInvalid, "mỗi lần nhập được tối đa {0} ngày", MaxDays)
	}
	return nil
}

func check(in Input) error {
	if partNames[in.Part] == "" {
		return badPart()
	}
	return checkDays(in.From, in.To)
}

func (s *Service) inTx(ctx context.Context, do func(*sql.Tx) (after func(), err error)) error {
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	after, err := do(tx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if after != nil {
		after()
	}
	return nil
}

func (s *Service) find(ctx context.Context, tx Querier, u auth.User, where string, args ...any) (e Entry, ok bool, err error) {
	list, err := s.entries(ctx, tx, u, where, args...)
	if err != nil || len(list) == 0 {
		return Entry{}, false, err
	}
	return list[0], true, nil
}

func (s *Service) editable(ctx context.Context, tx Querier, u auth.User, id int64) (Entry, error) {
	if err := s.member(ctx, tx, u); err != nil {
		return Entry{}, err
	}
	e, ok, err := s.find(ctx, tx, u, ` AND o.id = ?4`, id)
	switch {
	case err != nil:
		return Entry{}, err
	case !ok:
		return Entry{}, pages.ErrNotFound
	case !e.CanEdit:
		return Entry{}, pages.ErrForbidden
	}
	return e, nil
}

// Get returns an entry u may change.
func (s *Service) Get(ctx context.Context, u auth.User, id int64) (Entry, error) {
	return s.editable(ctx, s.d.DB, u, id)
}

func (s *Service) told(ctx context.Context, tx *sql.Tx, u auth.User, e Entry, what string) (func(), error) {
	if e.UserID == u.ID {
		return nil, nil
	}
	var notes []notify.Note
	var err error
	if !e.Left {
		notes, err = s.d.Notify.InsertTx(ctx, tx, []notify.Note{notify.TimeOffNote(what, u.ID, e.UserID)})
	}
	return func() {
		s.d.Audit(ctx, u.ID, "time_off_edit", "", map[string]any{"person": e.Email})
		s.d.Push(notes)
	}, err
}

// Save adds or changes days. Only the person does, or an administrator: then it is audited and the person is told, unless they left the team. Adding
// days that are there already changes nothing.
func (s *Service) Save(ctx context.Context, u auth.User, in Input) (out Entry, err error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return Entry{}, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) (func(), error) {
		if in.ID != 0 {
			out, err = s.editable(ctx, tx, u, in.ID)
		} else {
			out, err = s.blank(ctx, tx, u, in.Person)
		}
		if err != nil {
			return nil, err
		}
		in.From, in.To, in.Part = cmp.Or(in.From, out.From), cmp.Or(in.To, out.To), cmp.Or(in.Part, out.Part)
		if err := check(in); err != nil {
			return nil, err
		}
		if out.ID != 0 && out.From == in.From && out.To == in.To && out.Part == in.Part {
			return nil, nil
		}
		same, found, err := s.find(ctx, tx, u, ` AND o.user_id = ?4 AND o.from_day = ?5 AND o.to_day = ?6 AND o.part = ?7`, out.UserID, in.From, in.To, in.Part)
		if err != nil {
			return nil, err
		}
		if found && in.ID == 0 {
			out = same
			return nil, nil
		}
		if found {
			return nil, i18n.Wrap(pages.ErrInvalid, "đã có khoảng ngày vắng này rồi")
		}
		out.From, out.To, out.Part = in.From, in.To, in.Part
		return s.store(ctx, tx, u, &out)
	})
	return out, err
}

func (s *Service) blank(ctx context.Context, tx *sql.Tx, u auth.User, person int64) (Entry, error) {
	if person == 0 {
		person = u.ID
	}
	if person != u.ID && !u.IsAdmin {
		return Entry{}, pages.ErrForbidden
	}
	p, err := s.person(ctx, tx, person)
	return Entry{UserID: p.ID, Name: p.Name, Email: p.Email, CanEdit: true}, err
}

func (s *Service) store(ctx context.Context, tx *sql.Tx, u auth.User, e *Entry) (func(), error) {
	if e.ID != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE time_off SET from_day = ?, to_day = ?, part = ? WHERE id = ?`, e.From, e.To, e.Part, e.ID); err != nil {
			return nil, err
		}
		return s.told(ctx, tx, u, *e, notify.TimeOffChanged)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM time_off WHERE user_id = ?`, e.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxOwn {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi người có tối đa {0} khoảng ngày vắng, hãy xoá các khoảng đã qua", MaxOwn)
	}
	err := tx.QueryRowContext(ctx, `INSERT INTO time_off(user_id, from_day, to_day, part) VALUES (?, ?, ?, ?) RETURNING id`, e.UserID, e.From, e.To, e.Part).Scan(&e.ID)
	if err != nil {
		return nil, err
	}
	return s.told(ctx, tx, u, *e, notify.TimeOffAdded)
}

// Delete removes days, under the rules of Save.
func (s *Service) Delete(ctx context.Context, u auth.User, id int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) (func(), error) {
		e, err := s.editable(ctx, tx, u, id)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM time_off WHERE id = ?`, id); err != nil {
			return nil, err
		}
		return s.told(ctx, tx, u, e, notify.TimeOffDeleted)
	})
}

func (s *Service) administrator(ctx context.Context, u auth.User) error {
	err := s.member(ctx, s.d.DB, u)
	if err == nil && !u.IsAdmin {
		err = pages.ErrForbidden
	}
	return err
}

// AddHoliday adds days off for the whole team; administrators only. Adding one that is there already changes nothing.
func (s *Service) AddHoliday(ctx context.Context, u auth.User, h Holiday) error {
	if err := s.administrator(ctx, u); err != nil {
		return err
	}
	if err := checkDays(h.From, h.To); err != nil {
		return err
	}
	name := strings.Join(strings.Fields(h.Name), " ")
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsGraphic(r) }) {
		return i18n.Wrap(pages.ErrInvalid, "tên ngày nghỉ phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxName)
	}
	return s.inTx(ctx, func(tx *sql.Tx) (func(), error) {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM team_holidays`).Scan(&n); err != nil {
			return nil, err
		}
		if n >= MaxHolidays {
			return nil, i18n.Wrap(pages.ErrInvalid, "đội có tối đa {0} ngày nghỉ, hãy xoá các ngày đã qua", MaxHolidays)
		}
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO team_holidays(from_day, to_day, name) VALUES (?, ?, ?) ON CONFLICT DO NOTHING RETURNING id`, h.From, h.To, name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return func() { s.d.Audit(ctx, u.ID, "holiday_add", "", nil) }, err
	})
}

// DeleteHoliday removes days off of the team; administrators only.
func (s *Service) DeleteHoliday(ctx context.Context, u auth.User, id int64) error {
	if err := s.administrator(ctx, u); err != nil {
		return err
	}
	res, err := s.d.DB.ExecContext(ctx, `DELETE FROM team_holidays WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	s.d.Audit(ctx, u.ID, "holiday_delete", "", nil)
	return nil
}

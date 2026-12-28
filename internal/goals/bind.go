package goals

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

// How a database gives one number.
const (
	Sum   = "sum"
	Count = "count"
)

// Source says which number of which page to take: a Cell of a sheet; for a database a Sum over a number Column or a Count
// of rows, in a View or in all; nothing more for a board, whose number is the percentage of done cards. Columns and views
// go by name or id.
type Source struct {
	Page   string `json:"page_id" jsonschema:"a sheet, database or task board your user can open"`
	Cell   string `json:"cell,omitempty" jsonschema:"for a sheet: one cell such as B2, or Tab!B2"`
	Agg    string `json:"agg,omitempty" jsonschema:"for a database: sum or count"`
	Column string `json:"column,omitempty" jsonschema:"for sum: the number column, by name or id"`
	View   string `json:"view,omitempty" jsonschema:"for a database: only the rows of this view, by name or id"`
}

// Place is where on its page a number is found: Tab, Row and Col, Column and View are ids, and only they decide. Filters
// holds the type of each column that the view filters by; another type stops the number. The names and Cell are where that
// was when it was last read.
type Place struct {
	Kind       string `json:"kind"`
	Tab        string `json:"tab,omitempty"`
	TabName    string `json:"tab_name,omitempty"`
	Row        string `json:"row,omitempty"`
	Col        string `json:"col,omitempty"`
	Cell       string `json:"cell,omitempty"`
	Agg        string `json:"agg,omitempty"`
	Column     string `json:"column,omitempty"`
	ColumnName string `json:"column_name,omitempty"`
	View       string `json:"view,omitempty"`
	ViewName   string `json:"view_name,omitempty"`

	Filters map[string]string `json:"filters,omitempty"`
}

// Address is the cell with its tab, as Source takes it.
func (p Place) Address() string {
	if p.Cell == "" {
		return ""
	}
	return p.TabName + "!" + p.Cell
}

func (p Place) same(q Place) bool {
	return p.Kind == q.Kind && p.Tab == q.Tab && p.Row == q.Row && p.Col == q.Col && p.Agg == q.Agg && p.Column == q.Column && p.View == q.View && !p.retyped(q.Filters)
}

func (p Place) retyped(types map[string]string) bool {
	for column, kind := range types {
		if was, ok := p.Filters[column]; ok && was != kind {
			return true
		}
	}
	return false
}

// Text names the place for a reader who may open its page.
func (p Place) Text(lang string) string {
	var text string
	switch {
	case p.Kind == sheet.Kind.Name:
		return i18n.Phrase(lang, "ô {0} của trang tính “{1}”", p.Cell, p.TabName)
	case p.Kind == tasks.Kind.Name:
		return i18n.Phrase(lang, "phần trăm thẻ đã xong")
	case p.Agg == Sum:
		text = i18n.Phrase(lang, "tổng cột {0}", p.ColumnName)
	case p.Agg == Count:
		text = i18n.Phrase(lang, "số dòng")
	}
	if p.ViewName != "" {
		text = i18n.Phrase(lang, "{0}, dạng xem {1}", text, p.ViewName)
	}
	return text
}

// Asked is one number whose readers would be new.
type Asked struct {
	Result, Title string
	Place         Place
	Value         *float64
	page          string
}

// AskError asks before the numbers of pages are shown to people who may not be able to open those pages, or before the goal
// named Reopens is opened again. Hash answers yes to exactly this question, once.
type AskError struct {
	Sources   []Asked
	Workspace int64
	Place     string
	Moved     bool
	Replaces  string
	Reopens   string
	Hash      string
}

func (e *AskError) sign(u auth.User, parts ...string) {
	b, _ := json.Marshal(append(parts, fmt.Sprint(u.ID), fmt.Sprint(e.Workspace)))
	sum := sha256.Sum256(b)
	e.Hash = hex.EncodeToString(sum[:12])
}

func (e *AskError) Error() string { return e.Text(i18n.VI) }

// Text is the question. Its titles are only those of pages the person asked can open.
func (e *AskError) Text(lang string) string {
	if e.Reopens != "" {
		return i18n.Phrase(lang, "Mở lại “{0}” trong {1} giờ? Trong lúc đó, người tạo, người phụ trách và quản trị viên sửa được số gõ tay, và ai thấy mục tiêu sẽ thấy số mới. Số lấy từ trang giữ như lúc quý kết thúc và không được đọc lại.", e.Reopens, int(Reopening.Hours()))
	}
	var list []string
	for _, a := range e.Sources {
		value := i18n.Phrase(lang, "chưa có số")
		if a.Value != nil {
			value = Number(lang, *a.Value)
		}
		list = append(list, i18n.Phrase(lang, "“{0}” lấy số từ “{1}”, {2} (hiện là {3})", a.Result, a.Title, a.Place.Text(lang), value))
	}
	readers := i18n.Phrase(lang, "Cả đội")
	if e.Workspace != 0 {
		readers = i18n.Phrase(lang, "Mọi thành viên của không gian “{0}”", e.Place)
	}
	text := strings.Join(list, "; ") + ". " +
		i18n.Phrase(lang, "{0} sẽ thấy con số này và số của từng ngày, kể cả người vào sau và người không mở được trang nguồn. Trang nguồn đổi thì con số đổi theo mà không hỏi lại: nội dung mới của ô, hay những dòng mà dạng xem lọc ra. Số được đọc bằng quyền của bạn, và ngừng hiện khi bạn không còn mở được trang.", readers) + " " +
		i18n.Phrase(lang, "Khi quý kết thúc, con số và số từng ngày được giữ lại cho họ, kể cả khi sau đó bạn không còn mở được trang, và bạn không gỡ được nữa.")
	switch {
	case e.Replaces != "":
		text += " " + i18n.Phrase(lang, "Số do {0} gắn và đường biểu diễn của nó bị thay.", e.Replaces)
	case !e.Moved:
		text += " " + i18n.Phrase(lang, "Con số và đường biểu diễn trước đây của kết quả này bị thay.")
	}
	return text
}

func (s *Service) named(ctx context.Context, u auth.User, ask *AskError) error {
	ids := make([]string, len(ask.Sources))
	for i, a := range ask.Sources {
		ids[i] = a.page
	}
	titles, err := s.d.Pages.VisibleTitles(ctx, u, ids)
	if err != nil {
		return err
	}
	for i, a := range ask.Sources {
		title, open := titles[a.page]
		if !open {
			return noPage()
		}
		ask.Sources[i].Title = title
	}
	if ask.Workspace != 0 {
		if err := s.d.DB.QueryRowContext(ctx, `SELECT name FROM workspaces WHERE id = ?`, ask.Workspace).Scan(&ask.Place); err != nil {
			return err
		}
	}
	return ask
}

func noPage() error {
	return i18n.Wrap(pages.ErrInvalid, "không có trang này, hoặc bạn không mở được nó")
}

type placeError string

func (e placeError) Error() string { return "the place gives no number: " + string(e) }

func gone(err error) bool {
	return errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden)
}

// Bind takes the number of a key result from a page from now on, read with u's own access. It asks first; whatever number
// and daily points the result had are replaced, also when the same place was bound by somebody else. The place u already
// bound is left as it is.
func (s *Service) Bind(ctx context.Context, u auth.User, goal, id string, src Source, confirm string) (Goal, error) {
	g, err := s.editable(ctx, s.d.DB, u, goal)
	if err != nil {
		return Goal{}, err
	}
	r, err := g.result(id)
	if err == nil && g.Past {
		err = over()
	}
	if err != nil {
		return Goal{}, err
	}
	p, err := s.d.Pages.Access(ctx, u.ID, src.Page)
	if gone(err) {
		err = noPage()
	}
	if err != nil {
		return Goal{}, err
	}
	from, place, err := s.lookUp(ctx, u, p, src)
	if err != nil {
		return Goal{}, err
	}
	at := s.d.Now()
	value, place, err := from.number(ctx, place)
	var none placeError
	switch {
	case errors.Is(err, sheet.ErrHeavy):
		err = i18n.Wrap(pages.ErrInvalid, "trang này quá nặng để đọc số, hãy lấy số từ một trang nhẹ hơn")
	case errors.As(err, &none) && none == TooLarge:
		err = badNumber()
	case errors.As(err, &none):
		err = badPlace()
	}
	if err != nil {
		return Goal{}, err
	}
	spot, err := json.Marshal(place)
	if err != nil {
		return Goal{}, err
	}
	same := false
	ask := &AskError{Sources: []Asked{{Result: r.Title, page: src.Page, Place: place, Value: value}}}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if g, err = s.editable(ctx, tx, u, goal); err != nil {
			return err
		}
		now, err := g.result(id)
		if err == nil && g.Past {
			err = over()
		}
		if err != nil {
			return err
		}
		if same = now.opens && now.binder == u.ID && now.PageID == src.Page && now.Place.same(place); same {
			return nil
		}
		if ask.Workspace = g.WorkspaceID; now.Bound && now.binder != u.ID {
			ask.Replaces = cmp.Or(now.Binder, i18n.Phrase(u.Lang, "một người đã rời đội"))
		}
		if ask.sign(u, "bind", goal, id, now.bind, src.Page, string(spot)); confirm != ask.Hash {
			return ask
		}
		res, err := tx.ExecContext(ctx, `UPDATE goal_results SET bound = 1, page_id = ?1, place = ?2, bound_by = ?3, bound_to = ?4, bind = ?5, value = ?6, state = ?7, read_at = ?8, tried_at = ?8
			WHERE id = ?9 AND EXISTS (SELECT 1 FROM pages p JOIN page_access a ON a.page_id = p.id WHERE p.id = ?1 AND p.deleted_at IS NULL AND a.user_id = ?3)`,
			src.Page, string(spot), u.ID, g.WorkspaceID, rand.Text(), value, stateOf(value), at.Unix(), id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, noPage())
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM goal_points WHERE result_id = ?`, id); err != nil {
			return err
		}
		return s.point(ctx, tx, g.Quarter, id, value)
	})
	if errors.Is(err, error(ask)) {
		return Goal{}, s.named(ctx, u, ask)
	}
	if err != nil {
		return Goal{}, err
	}
	if !same {
		s.audit(ctx, u, "goal_bind", g, "result", id)
	}
	return s.Get(ctx, u, goal)
}

func stateOf(value *float64) string {
	if value == nil {
		return Empty
	}
	return ""
}

// Unbind stops taking a number from a page and forgets it with its daily points. Whoever may change the goal does it, and
// until the quarter ends the person who bound it, as long as they see the goal.
func (s *Service) Unbind(ctx context.Context, u auth.User, goal, id string) (Goal, error) {
	var g Goal
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if g, err = s.find(ctx, tx, u, goal); err != nil {
			return err
		}
		r, err := g.result(id)
		switch {
		case err != nil:
			return err
		case !r.CanUnbind && r.Bound && g.Closed && (g.CanDelete || r.binder == u.ID):
			return closed()
		case !r.CanUnbind:
			return pages.ErrForbidden
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal_results SET bound = 0, page_id = NULL, place = '', bound_by = NULL, bound_to = 0, bind = ?, value = NULL, state = '', read_at = 0, tried_at = 0, kept = 0 WHERE id = ?`, rand.Text(), id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM goal_points WHERE result_id = ?`, id)
		return err
	})
	if err != nil {
		return Goal{}, err
	}
	s.audit(ctx, u, "goal_unbind", g, "result", id)
	return s.Get(ctx, u, goal)
}

func badPlace() error {
	return i18n.Wrap(pages.ErrInvalid, "không lấy được số ở chỗ này của trang. Bảng tính cần một ô như B2 hoặc Trang!B2; cơ sở dữ liệu cần sum với một cột số, hoặc count, và dạng xem không lọc theo cột nối sang cơ sở dữ liệu khác; bảng việc không cần gì thêm")
}

func same(name, id, want string) bool {
	return id == want || strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(want))
}

func (s *Service) lookUp(ctx context.Context, u auth.User, p pages.Page, src Source) (from *source, place Place, err error) {
	place = Place{Kind: p.LiveKind}
	database := src.Agg != "" || src.Column != "" || src.View != ""
	cell := strings.TrimSpace(src.Cell)
	switch p.LiveKind {
	case sheet.Kind.Name:
		if database || strings.Contains(cell, ":") || !dashboard.ValidRange(cell) {
			return nil, place, badPlace()
		}
	case livedb.Kind.Name:
		if cell != "" || src.Agg != Sum && src.Agg != Count || (src.Agg == Sum) != (src.Column != "") {
			return nil, place, badPlace()
		}
		place.Agg = src.Agg
	case tasks.Kind.Name:
		if database || cell != "" {
			return nil, place, badPlace()
		}
	default:
		return nil, place, i18n.Wrap(pages.ErrInvalid, "chỉ lấy được số từ bảng tính, cơ sở dữ liệu và bảng việc")
	}
	v, err := s.d.Live.View(ctx, u.ID, p.ID, p.LiveKind)
	if gone(err) {
		err = noPage()
	}
	if err != nil {
		return nil, place, err
	}
	from = newSource(p.ID, p.LiveKind, v.Records, s.d.Now())
	switch {
	case cell != "":
		ok := false
		if place, ok = from.cell(place, cell); !ok {
			return nil, place, badPlace()
		}
	case src.Column != "":
		i := slices.IndexFunc(from.db.Props(), func(p livedb.Prop) bool { return same(p.Name, p.ID, src.Column) })
		if i < 0 {
			return nil, place, badPlace()
		}
		place.Column = from.db.Props()[i].ID
	}
	if src.View != "" {
		i := slices.IndexFunc(from.db.Views(), func(v livedb.View) bool { return same(v.Name, v.ID, src.View) })
		if i < 0 {
			return nil, place, badPlace()
		}
		place.View = from.db.Views()[i].ID
	}
	return from, place, nil
}

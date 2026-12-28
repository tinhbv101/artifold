package web

import (
	"bytes"
	"cmp"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/timelog"
)

const (
	actStart   = "start"
	actStop    = "stop"
	actDiscard = "discard"
)

type hourHandlers struct{ pageHandlers }

func (h hourHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	const board = "/a/{id}" + timelog.Path
	mux.Handle("GET "+timelog.Path, read(h.week))
	mux.Handle("GET "+timelog.Path+"/export.csv", read(h.export))
	mux.Handle("POST "+timelog.Path+"/{hid}", write(h.change))
	mux.Handle("POST "+timelog.Path+"/{hid}/delete", write(h.userAction(h.remove)))
	mux.Handle("POST "+timelog.Path+"/clock/stop", write(h.stopOwn))
	mux.Handle("POST "+timelog.Path+"/clock/discard", write(h.discardOwn))
	mux.Handle("GET "+board, read(h.board))
	mux.Handle("GET "+board+"/card", read(h.card))
	mux.Handle("POST "+board, write(h.add))
	mux.Handle("POST "+board+"/clock", write(h.cardClock))
}

type hourForm struct {
	ID, Hours, Day, Note, Error string
	status                      int
}

func (f *hourForm) refuse(r *http.Request, err error) bool {
	if !errors.Is(err, pages.ErrInvalid) {
		return false
	}
	if before := (*timelog.StoppedError)(nil); errors.As(err, &before) {
		*f = hourForm{Error: invalidText(r, err), status: http.StatusConflict}
	} else {
		f.Error, f.status = invalidText(r, err), http.StatusBadRequest
	}
	return true
}

type hourView struct {
	Path, Prev, Next, Today string
	Form, Stop              hourForm
	Week                    timelog.Week
	Board                   timelog.Report
	Card                    timelog.CardLog
}

func (h pageHandlers) logsHours(p pages.Page, u auth.User) bool {
	return h.d.Hours != nil && !u.External && p.LiveKind == tasks.Kind.Name
}

func hourFormOf(r *http.Request) hourForm {
	return hourForm{Hours: r.PostFormValue("hours"), Day: r.PostFormValue("day"), Note: r.PostFormValue("note")}
}

func (f hourForm) hours() float64 {
	h, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(f.Hours), ",", ".", 1), 64)
	if err != nil || h == 0 {
		return math.NaN()
	}
	return h
}

func (f hourForm) hoursOrClock() float64 {
	if strings.TrimSpace(f.Hours) == "" {
		return 0
	}
	return f.hours()
}

func (h hourHandlers) show(w http.ResponseWriter, r *http.Request, name, block string, status int, o *hourView) {
	v := h.data(r, "timelog.title")
	o.Today = h.d.Hours.Today()
	v.Hours = o
	w.Header().Set("Cache-Control", "no-store")
	render(w, name, block, status, v)
}

func (o *hourView) around(path, from string) {
	o.Path, o.Prev, o.Next = path, path+"?week="+shiftWeeks(from, -1), path+"?week="+shiftWeeks(from, 1)
}

func (h hourHandlers) week(w http.ResponseWriter, r *http.Request) {
	in := r.URL.Query()
	u, _ := auth.UserFrom(r.Context())
	day, form := in.Get("week"), hourForm{}
	if id := in.Get("edit"); id != "" {
		e, err := h.d.Hours.Get(r.Context(), u, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		day, form = e.Day, hourForm{ID: e.ID, Hours: e.Hours.String(), Day: e.Day, Note: e.Note}
	}
	h.showWeek(w, r, http.StatusOK, day, form, hourForm{})
}

func (h hourHandlers) showWeek(w http.ResponseWriter, r *http.Request, status int, day string, form, stop hourForm) {
	u, _ := auth.UserFrom(r.Context())
	week, err := h.d.Hours.Week(r.Context(), u, day)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	o := &hourView{Week: week, Form: form, Stop: stop}
	o.around(timelog.Path, week.From)
	h.show(w, r, "hours", "layout", status, o)
}

func weekPath(day string) string { return timelog.Path + "?" + url.Values{"week": {day}}.Encode() }

func (h hourHandlers) change(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, hours := hourFormOf(r), 0.0
	f.ID, hours = r.PathValue("hid"), f.hours()
	was, err := h.d.Hours.Get(r.Context(), u, f.ID)
	if err == nil {
		_, err = h.d.Hours.Change(r.Context(), u, f.ID, timelog.Patch{Hours: &hours, Day: &f.Day, Note: &f.Note})
	}
	if f.refuse(r, err) {
		h.showWeek(w, r, f.status, was.Day, f, hourForm{})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, weekPath(f.Day), http.StatusSeeOther)
}

func (h hourHandlers) remove(r *http.Request, u auth.User) (string, error) {
	return weekPath(r.PostFormValue("week")), h.d.Hours.Delete(r.Context(), u, r.PathValue("hid"))
}

func (h hourHandlers) stopOwn(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f := hourFormOf(r)
	e, err := h.d.Hours.Stop(r.Context(), u, r.PostFormValue("clock"), f.hoursOrClock(), f.Note)
	h.afterClock(w, r, weekPath(e.Day), f, err)
}

func (h hourHandlers) discardOwn(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	h.afterClock(w, r, timelog.Path, hourFormOf(r), h.d.Hours.Discard(r.Context(), u, r.PostFormValue("clock")))
}

func (h hourHandlers) afterClock(w http.ResponseWriter, r *http.Request, to string, f hourForm, err error) {
	if f.refuse(r, err) {
		h.showWeek(w, r, f.status, "", hourForm{}, f)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (h hourHandlers) board(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	b, err := h.d.Hours.Board(r.Context(), u, r.PathValue("id"), r.URL.Query().Get("week"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	o := &hourView{Board: b}
	o.around("/a/"+b.Page+timelog.Path, b.From)
	h.show(w, r, "board-hours", "layout", http.StatusOK, o)
}

func (h hourHandlers) card(w http.ResponseWriter, r *http.Request) {
	h.showCard(w, r, r.URL.Query().Get("card"), hourForm{}, hourForm{}, false)
}

func (h hourHandlers) showCard(w http.ResponseWriter, r *http.Request, card string, form, stop hourForm, acted bool) {
	u, _ := auth.UserFrom(r.Context())
	status := cmp.Or(form.status, stop.status, http.StatusOK)
	c, err := h.d.Hours.Card(r.Context(), u, r.PathValue("id"), card)
	if acted && (errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden)) {
		h.show(w, r, "hours-card", "hours-closed", status, &hourView{Stop: stop})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.show(w, r, "hours-card", "hours-card", status, &hourView{Card: c, Form: form, Stop: stop})
}

func (h hourHandlers) add(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, card := hourFormOf(r), r.PostFormValue("card")
	_, err := h.d.Hours.Add(r.Context(), u, timelog.Input{Page: r.PathValue("id"), Card: card, Hours: f.hours(), Day: f.Day, Note: f.Note})
	if f.refuse(r, err) {
		h.showCard(w, r, card, f, hourForm{}, false)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.showCard(w, r, card, hourForm{}, hourForm{}, false)
}

func (h hourHandlers) cardClock(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, card, clock := hourFormOf(r), r.PostFormValue("card"), r.PostFormValue("clock")
	act := r.PostFormValue("act")
	var err error
	switch act {
	case actStart:
		_, err = h.d.Hours.Start(r.Context(), u, r.PathValue("id"), card)
	case actStop:
		_, err = h.d.Hours.Stop(r.Context(), u, clock, f.hoursOrClock(), f.Note)
	case actDiscard:
		err = h.d.Hours.Discard(r.Context(), u, clock)
	default:
		err = pages.ErrNotFound
	}
	switch {
	case f.refuse(r, err):
	case err != nil:
		h.fail(w, r, err)
		return
	default:
		f = hourForm{}
	}
	h.showCard(w, r, card, hourForm{}, f, act != actStart)
}

func (h hourHandlers) export(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	week, err := h.d.Hours.Week(r.Context(), u, r.URL.Query().Get("week"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	lang := reqLang(r)
	rows := make([][]livedb.Cell, 0, len(week.Entries))
	for _, e := range week.Entries {
		n := e.Hours.Float()
		rows = append(rows, []livedb.Cell{{Text: e.Day}, {Text: e.Board}, {Text: e.Title}, {Text: e.Hours.String(), Num: &n}, {Text: e.Note}})
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	head := []string{i18n.T(lang, "timelog.day"), i18n.T(lang, "timelog.board"), i18n.T(lang, "timelog.card"), i18n.T(lang, "timelog.hours"), i18n.T(lang, "timelog.note")}
	if err := livedb.WriteCSV(&buf, head, rows); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", sheet.ContentDisposition(i18n.T(lang, "timelog.title")+" "+week.From, "csv"))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

func clockText(lang string) func(time.Time) string {
	return func(t time.Time) string {
		return t.Format("15:04") + ", " + dateText(lang, shortDayLayouts)(t.Format(dateLayout))
	}
}

package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/doc"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/timeoff"
)

const (
	awayAhead     = 400
	eventTimeForm = "2006-01-02T15:04"
)

type timeOffHandlers struct{ pageHandlers }

func (h timeOffHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+timeoff.Path, read(h.show))
	mux.Handle("GET "+timeoff.Path+"/away", read(h.forEvent))
	mux.Handle("GET /a/{id}/away", read(h.forPage))
	mux.Handle("POST "+timeoff.Path, write(h.save))
	mux.Handle("POST "+timeoff.Path+"/{oid}", write(h.save))
	mux.Handle("POST "+timeoff.Path+"/{oid}/delete", write(h.remove))
	mux.Handle("POST "+timeoff.Path+"/holidays", write(h.addHoliday))
	mux.Handle("POST "+timeoff.Path+"/holidays/{oid}/delete", write(h.userAction(h.removeHoliday)))
}

type timeOffForm struct {
	ID             int64
	From, To, Name string
	Part           string
	Error          string
}

type timeOffRow struct {
	timeoff.Entry
	When, CSRF string
}

type timeOffView struct {
	Person                 timeoff.Person
	Own                    bool
	Members                []timeoff.Person
	Coming, Past, Holidays []timeOffRow
	Form, Holiday          timeOffForm
	Parts                  []string
}

func offPath(u auth.User, person int64) string {
	if person == u.ID || person == 0 {
		return timeoff.Path
	}
	return timeoff.PathOf(person)
}

func (h timeOffHandlers) show(w http.ResponseWriter, r *http.Request) {
	in := r.URL.Query()
	u, _ := auth.UserFrom(r.Context())
	person, form := u.ID, timeOffForm{}
	var err error
	if s := in.Get("person"); s != "" {
		if person, err = strconv.ParseInt(s, 10, 64); err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
	}
	if s := in.Get("edit"); s != "" {
		id, _ := strconv.ParseInt(s, 10, 64)
		e, err := h.d.TimeOff.Get(r.Context(), u, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		person, form = e.UserID, timeOffForm{ID: e.ID, From: e.From, To: e.To, Part: e.Part.String()}
	}
	h.render(w, r, http.StatusOK, person, form, timeOffForm{})
}

func (h timeOffHandlers) render(w http.ResponseWriter, r *http.Request, status int, person int64, form, holiday timeOffForm) {
	v, ctx := h.data(r, "timeoff.title"), r.Context()
	if person != v.User.ID && !v.User.IsAdmin {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	o := &timeOffView{Own: person == v.User.ID, Form: form, Holiday: holiday, Parts: []string{timeoff.Whole.String(), timeoff.Morning.String(), timeoff.Afternoon.String()}}
	people, err := h.d.TimeOff.People(ctx, v.User)
	i := slices.IndexFunc(people, func(p timeoff.Person) bool { return p.ID == person })
	if err == nil && i < 0 {
		err = pages.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if o.Person = people[i]; v.User.IsAdmin {
		o.Members = people
	}
	list, _, err := h.d.TimeOff.List(ctx, v.User, timeoff.Query{Person: person})
	var holidays []timeoff.Holiday
	today := h.d.TimeOff.Today()
	if err == nil {
		holidays, err = h.d.TimeOff.Holidays(ctx, v.User, today, "")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	row := func(e timeoff.Entry) timeOffRow { return timeOffRow{e, offDays(v.Lang, e.From, e.To), v.CSRF} }
	for _, e := range list {
		if e.To < today {
			o.Past = append(o.Past, row(e))
		} else {
			o.Coming = append(o.Coming, row(e))
		}
	}
	for _, d := range holidays {
		o.Holidays = append(o.Holidays, row(timeoff.Entry{ID: d.ID, Name: d.Name, From: d.From, To: d.To}))
	}
	slices.Reverse(o.Past)
	v.TimeOff = o
	w.Header().Set("Cache-Control", "no-store")
	render(w, "timeoff", "layout", status, v)
}

func invalidText(r *http.Request, err error) string {
	lang := reqLang(r)
	return strings.TrimPrefix(i18n.LocalizePage(err, lang), i18n.LocalizePage(pages.ErrInvalid, lang)+": ")
}

func (h timeOffHandlers) save(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f := timeOffForm{From: r.PostFormValue("from"), To: r.PostFormValue("to"), Part: r.PostFormValue("part")}
	person, err := optionalID(r, "person")
	if err == nil && r.PathValue("oid") != "" {
		f.ID, err = pathID(r, "oid")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var saved timeoff.Entry
	part, err := timeoff.ParsePart(f.Part)
	if err == nil {
		saved, err = h.d.TimeOff.Save(r.Context(), u, timeoff.Input{ID: f.ID, Person: person, From: f.From, To: cmp.Or(f.To, f.From), Part: part})
	}
	if errors.Is(err, pages.ErrInvalid) {
		f.Error = invalidText(r, err)
		h.render(w, r, http.StatusBadRequest, cmp.Or(saved.UserID, person, u.ID), f, timeOffForm{})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, offPath(u, saved.UserID), http.StatusSeeOther)
}

func (h timeOffHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := pathID(r, "oid")
	var e timeoff.Entry
	if err == nil {
		e, err = h.d.TimeOff.Get(r.Context(), u, id)
	}
	if err == nil {
		err = h.d.TimeOff.Delete(r.Context(), u, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	next := offPath(u, e.UserID)
	if e.Left {
		if rest, _, err := h.d.TimeOff.List(r.Context(), u, timeoff.Query{Person: e.UserID}); err == nil && len(rest) == 0 {
			next = timeoff.Path
		}
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (h timeOffHandlers) addHoliday(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f := timeOffForm{From: r.PostFormValue("from"), To: r.PostFormValue("to"), Name: r.PostFormValue("name")}
	err := h.d.TimeOff.AddHoliday(r.Context(), u, timeoff.Holiday{From: f.From, To: cmp.Or(f.To, f.From), Name: f.Name})
	if errors.Is(err, pages.ErrInvalid) {
		f.Error = invalidText(r, err)
		h.render(w, r, http.StatusBadRequest, u.ID, timeOffForm{}, f)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, timeoff.Path+"#holidays", http.StatusSeeOther)
}

func (h timeOffHandlers) removeHoliday(r *http.Request, u auth.User) (string, error) {
	id, err := pathID(r, "oid")
	if err != nil {
		return "", err
	}
	return timeoff.Path + "#holidays", h.d.TimeOff.DeleteHoliday(r.Context(), u, id)
}

func (h pageHandlers) showsAway(p pages.Page, u auth.User) bool {
	return h.d.TimeOff != nil && !u.External && (p.LiveKind == tasks.Kind.Name || p.LiveKind == doc.Kind.Name)
}

func (h timeOffHandlers) forPage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	p, err := h.d.Pages.Access(r.Context(), u.ID, r.PathValue("id"))
	if err == nil && (p.MyRole < pages.RoleEdit || p.DeletedAt != nil || !h.showsAway(p, u) || !h.d.Pages.TrustedRuntime(p)) {
		err = pages.ErrNotFound
	}
	var viewers []auth.User
	if err == nil {
		viewers, err = h.d.Pages.Viewers(r.Context(), p.ID)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ids := make([]int64, len(viewers))
	for i, x := range viewers {
		ids[i] = x.ID
	}
	from := h.d.TimeOff.Today()
	day, _ := time.Parse(dateLayout, from)
	days, err := h.d.TimeOff.Away(r.Context(), nil, ids, from, day.AddDate(0, 0, awayAhead).Format(dateLayout))
	h.answerAway(w, r, map[string]any{"today": from, "days": days}, err)
}

func (h timeOffHandlers) answerAway(w http.ResponseWriter, r *http.Request, v any, err error) {
	var body []byte
	if err == nil {
		body, err = json.Marshal(v)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(body)
}

func (h timeOffHandlers) forEvent(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	members, err := h.d.TimeOff.Members(r.Context(), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ids := make([]int64, len(members))
	for i, p := range members {
		ids[i] = p.ID
	}
	in := r.URL.Query()
	found, err := h.duringEvent(r.Context(), ids, in.Get)
	if errors.Is(err, pages.ErrInvalid) {
		found, err = nil, nil
	}
	out := map[int64]string{}
	for id, days := range found {
		out[id] = awayText(reqLang(r), days)
	}
	h.answerAway(w, r, out, err)
}

func (h timeOffHandlers) duringEvent(ctx context.Context, ids []int64, in func(string) string) (map[int64]timeoff.Days, error) {
	if in("when") == "days" {
		return h.d.TimeOff.Away(ctx, nil, ids, in("start_day"), in("end_day"))
	}
	zone, ok := agenda.Zone(in("zone"))
	if !ok {
		return nil, pages.ErrInvalid
	}
	start, errStart := time.ParseInLocation(eventTimeForm, in("start"), zone)
	end, errEnd := time.ParseInLocation(eventTimeForm, in("end"), zone)
	if errStart != nil || errEnd != nil || end.Before(start) {
		return nil, pages.ErrInvalid
	}
	return h.d.TimeOff.AwayAt(ctx, nil, ids, start, end)
}

func awayText(lang string, days timeoff.Days) string {
	if len(days) > 1 {
		return i18n.T(lang, "timeoff.away_0_days", len(days))
	}
	for day, part := range days {
		return i18n.T(lang, "timeoff.away_"+part.String()+"_0", dateText(lang, dayLayouts)(day))
	}
	return ""
}

func offDays(lang, from, to string) string {
	day := dateText(lang, dayLayouts)
	if from == to {
		return day(from)
	}
	return i18n.T(lang, "cal.0_to_1", day(from), day(to))
}

func awayRow(lang string, e agenda.Entry) agendaRow {
	row := agendaRow{Entry: e, Fixed: true, When: offDays(lang, e.Away.From, e.Away.To)}
	if e.Away.UserID == 0 {
		row.Title = i18n.T(lang, "timeoff.holiday_0", e.Title)
	} else {
		row.Title = i18n.T(lang, "timeoff.title_"+e.Away.Part.String()+"_0", e.Title)
	}
	return row
}

func awayRank(e agenda.Entry) int {
	switch {
	case e.Away == nil:
		return 1
	case e.Away.UserID == 0:
		return 0
	}
	return 2
}

package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/dailyreport"
	"teampages/internal/glossary"
	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

const (
	reportsPath       = dailyreport.Path
	defaultReportTime = "09:00"
	workdays          = 5
	answerBodyLimit   = 128 << 10
)

type reportHandlers struct{ pageHandlers }

func (h reportHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler, writeN func(int64, http.HandlerFunc) http.Handler) {
	write := func(f http.HandlerFunc) http.Handler { return writeN(formBodyLimit, f) }
	const one = reportsPath + "/{rid}"
	mux.Handle("GET "+reportsPath, read(h.list))
	mux.Handle("GET "+reportsPath+"/new", read(h.blank))
	mux.Handle("GET "+one, read(h.show))
	mux.Handle("GET "+one+"/edit", read(h.edit))
	mux.Handle("POST "+reportsPath, write(h.create))
	mux.Handle("POST "+one, write(h.update))
	mux.Handle("POST "+one+"/answer", writeN(answerBodyLimit, h.answer))
	mux.Handle("POST "+one+"/stop", write(h.stop))
	mux.Handle("POST "+one+"/document", write(h.document))
}

type reportView struct {
	List     []reportRow
	Partial  bool
	One      *reportOne
	Form     *reportForm
	Reload   bool
	ZoneSent string
}

type reportRow struct {
	dailyreport.Report
	Days string
}

type reportOne struct {
	reportRow
	Date, NextAsk, LaterDay string
	Fields                  []reportField
	Version                 int64
	Answered                []reportAnswer
	Silent, Away            []string
	Error                   string
}

type reportField struct {
	N              int
	Question, Text string
}

type reportAnswer struct {
	Name, Email string
	Lines       []reportField
}

type reportForm struct {
	ID, Title, Zone, Time string
	WorkspaceName         string
	Days, Questions       []string
	Workspace             int64
	People                []int64
	Stopped               bool
	Version               int64
	Once, Error           string
	Members               []teamevents.Person
	Places                []glossary.Place
	Weekdays              []eventWeekday
	Limits                struct{ Title, Question int }
}

// Path is where the form is sent.
func (f *reportForm) Path() string {
	if f.ID == "" {
		return reportsPath
	}
	return dailyreport.PathOf(f.ID)
}

// Fields are the questions with their numbers.
func (f *reportForm) Fields() []reportField {
	out := make([]reportField, len(f.Questions))
	for i, q := range f.Questions {
		out[i] = reportField{N: i + 1, Question: q}
	}
	return out
}

// Chosen reports whether a member is asked in the form.
func (f *reportForm) Chosen(id int64) bool { return slices.Contains(f.People, id) }

// Falls reports whether a weekday is ticked in the form.
func (f *reportForm) Falls(day string) bool { return slices.Contains(f.Days, day) }

func reportWeekdays() []eventWeekday {
	out := make([]eventWeekday, len(weekdayKeys))
	for i, name := range dailyreport.Weekdays() {
		out[i] = eventWeekday{name, weekdayKeys[i]}
	}
	return out
}

func reportRowOf(lang string, r dailyreport.Report) reportRow {
	var days []string
	for _, d := range reportWeekdays() {
		if slices.Contains(r.Weekdays, d.Value) {
			days = append(days, i18n.T(lang, d.Label))
		}
	}
	if len(days) == len(weekdayKeys) {
		return reportRow{r, i18n.T(lang, "daily.every_day")}
	}
	return reportRow{r, strings.Join(days, ", ")}
}

func (h reportHandlers) page(w http.ResponseWriter, r *http.Request, status int, title string, rv *reportView) {
	v := h.data(r, "daily.title")
	if title != "" {
		v.Title = title
	}
	_, rv.ZoneSent, _ = h.zoneOf(r)
	rv.Reload = r.Method == http.MethodGet && rv.Form != nil && rv.Form.ID == ""
	v.Reports = rv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "dailyreport", "layout", status, v)
}

func (h reportHandlers) list(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, more, err := h.d.Reports.List(r.Context(), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rv := &reportView{Partial: more, List: make([]reportRow, len(list))}
	for i, x := range list {
		rv.List[i] = reportRowOf(i18n.Normalize(reqLang(r)), x)
	}
	h.page(w, r, http.StatusOK, "", rv)
}

func (h reportHandlers) show(w http.ResponseWriter, r *http.Request) {
	h.showWith(w, r, r.FormValue("day"), nil, nil)
}

func (h reportHandlers) showWith(w http.ResponseWriter, r *http.Request, day string, refused error, typed []string) {
	u, _ := auth.UserFrom(r.Context())
	x, err := h.d.Reports.Get(r.Context(), u, r.PathValue("rid"), day)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	one, status := reportOf(i18n.Normalize(reqLang(r)), x, typed), http.StatusOK
	if refused != nil {
		status, one.Error = refusedReport(r, refused, "daily.answer_changed")
		if posted, err := postedVersion(r); err == nil && status == http.StatusBadRequest {
			one.Version = posted
		}
	}
	h.page(w, r, status, x.Title, &reportView{One: one})
}

func refusedReport(r *http.Request, err error, stale string) (int, string) {
	if errors.Is(err, dailyreport.ErrStale) {
		return http.StatusConflict, i18n.T(reqLang(r), stale)
	}
	return http.StatusBadRequest, plainRefusal(r, err)
}

func reportOf(lang string, r dailyreport.Report, typed []string) *reportOne {
	one := &reportOne{reportRow: reportRowOf(lang, r), LaterDay: dateText(lang, dayLayouts)(r.LaterFrom)}
	if zone, ok := teamevents.Zone(r.Zone); ok && !r.Next.IsZero() {
		one.NextAsk = r.Next.In(zone).Format(whenLayouts[lang])
	}
	d := r.Day
	if d == nil {
		return one
	}
	one.Date = dateText(lang, dayLayouts)(d.Day)
	if d.Mine != nil && (d.Open || typed != nil) {
		one.Version = d.Mine.Version
		if typed == nil {
			typed = d.Mine.Answers
		}
		for i, q := range d.Questions {
			one.Fields = append(one.Fields, reportField{i + 1, q, textAt(typed, i)})
		}
	}
	for _, x := range d.Entries {
		switch {
		case x.Answers != nil:
			a := reportAnswer{Name: x.Name, Email: x.Email}
			for i, q := range d.Questions {
				if text := textAt(x.Answers, i); text != "" {
					a.Lines = append(a.Lines, reportField{i + 1, q, text})
				}
			}
			one.Answered = append(one.Answered, a)
		case x.Away:
			one.Away = append(one.Away, x.Name)
		default:
			one.Silent = append(one.Silent, x.Name)
		}
	}
	return one
}

func textAt(list []string, i int) string {
	if i < len(list) {
		return list[i]
	}
	return ""
}

func (h reportHandlers) blank(w http.ResponseWriter, r *http.Request) {
	zone, _, known := h.zoneOf(r)
	if _, named := teamevents.Zone(zone.String()); !known && !named {
		zone = time.UTC
	}
	h.renderForm(w, r, http.StatusOK, &reportForm{Zone: zone.String(), Time: defaultReportTime, Days: dailyreport.Weekdays()[:workdays], Once: rand.Text()})
}

func (h reportHandlers) edit(w http.ResponseWriter, r *http.Request) {
	x, ok := h.mine(w, r)
	if !ok {
		return
	}
	f := &reportForm{Title: x.Title, Time: x.Time(), Days: x.Weekdays, Questions: x.Latest()}
	for _, p := range x.People {
		f.People = append(f.People, p.ID)
	}
	h.renderEdit(w, r, http.StatusOK, x, f)
}

func (h reportHandlers) mine(w http.ResponseWriter, r *http.Request) (dailyreport.Report, bool) {
	u, _ := auth.UserFrom(r.Context())
	x, err := h.d.Reports.Get(r.Context(), u, r.PathValue("rid"), "")
	if err == nil && !x.Mine {
		err = pages.ErrForbidden
	}
	if err != nil {
		h.fail(w, r, err)
	}
	return x, err == nil
}

func (h reportHandlers) renderEdit(w http.ResponseWriter, r *http.Request, status int, x dailyreport.Report, f *reportForm) {
	f.ID, f.Zone, f.WorkspaceName, f.Stopped, f.Version = x.ID, x.Zone, x.WorkspaceName, x.Stopped, x.Version
	if x.Stopped {
		for _, p := range x.People {
			f.Members = append(f.Members, teamevents.Person{ID: p.ID, Name: p.Name, Email: p.Email})
		}
	}
	h.renderForm(w, r, status, f)
}

func (h reportHandlers) renderForm(w http.ResponseWriter, r *http.Request, status int, f *reportForm) {
	u, _ := auth.UserFrom(r.Context())
	var err error
	if !f.Stopped {
		f.Members, err = h.d.Events.People(r.Context(), u)
		f.Members = append([]teamevents.Person{{ID: u.ID, Name: i18n.T(reqLang(r), "daily.yourself"), Email: u.Email}}, f.Members...)
	}
	if err == nil && f.ID == "" {
		f.Places, err = h.d.Glossary.Places(r.Context(), u)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Questions = append(slices.Clone(f.Questions), make([]string, dailyreport.MaxQuestions)...)[:dailyreport.MaxQuestions]
	f.Weekdays = reportWeekdays()
	f.Limits.Title, f.Limits.Question = dailyreport.MaxTitle, dailyreport.MaxQuestion
	h.page(w, r, status, "", &reportView{Form: f})
}

func reportFormOf(r *http.Request) (*reportForm, error) {
	get := r.PostFormValue
	f := &reportForm{Title: get("title"), Zone: strings.TrimSpace(get("zone")), Time: get("time"), Days: r.PostForm["weekdays"], Questions: r.PostForm["questions"], Once: get("once")}
	var err error
	if f.Workspace, err = optionalID(r, "workspace"); err == nil {
		f.People, err = postedIDs(r.PostForm["people"])
	}
	return f, err
}

func (h reportHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := reportFormOf(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	x, err := h.d.Reports.Create(r.Context(), u, dailyreport.Input{Title: f.Title, Zone: f.Zone, Time: f.Time, Weekdays: f.Days, Questions: f.Questions, Workspace: f.Workspace, People: f.People, Once: f.Once})
	switch {
	case errors.Is(err, pages.ErrInvalid):
		f.Error = plainRefusal(r, err)
		h.renderForm(w, r, http.StatusBadRequest, f)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, x.Path(), http.StatusSeeOther)
	}
}

func (h reportHandlers) update(w http.ResponseWriter, r *http.Request) {
	x, ok := h.mine(w, r)
	if !ok {
		return
	}
	f, err := reportFormOf(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	version, err := postedVersion(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p := dailyreport.Patch{People: &f.People, Version: &version}
	if !x.Stopped {
		p.Title, p.Time, p.Weekdays, p.Questions = &f.Title, &f.Time, &f.Days, &f.Questions
	}
	u, _ := auth.UserFrom(r.Context())
	_, err = h.d.Reports.Update(r.Context(), u, x.ID, p)
	switch {
	case errors.Is(err, dailyreport.ErrStale), errors.Is(err, pages.ErrInvalid):
		if x, ok = h.mine(w, r); !ok {
			return
		}
		var status int
		if status, f.Error = refusedReport(r, err, "daily.report_changed"); status == http.StatusBadRequest {
			x.Version = version
		}
		h.renderEdit(w, r, status, x, f)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, x.Path(), http.StatusSeeOther)
	}
}

func postedVersion(r *http.Request) (int64, error) {
	v, err := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	if err != nil {
		return 0, pages.ErrInvalid
	}
	return v, nil
}

func (h reportHandlers) answer(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	version, err := postedVersion(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	id, day := r.PathValue("rid"), r.PostFormValue("day")
	answers := append([]string{}, r.PostForm["answers"]...)
	err = h.d.Reports.Answer(r.Context(), u, id, day, version, answers)
	switch {
	case errors.Is(err, dailyreport.ErrStale), errors.Is(err, pages.ErrInvalid):
		h.showWith(w, r, day, err, answers)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, dayPath(id, day), http.StatusSeeOther)
	}
}

func dayPath(id, day string) string { return dailyreport.PathOf(id) + "?day=" + day }

func (h reportHandlers) stop(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("rid")
	if err := h.d.Reports.Stop(r.Context(), u, id); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, dailyreport.PathOf(id), http.StatusSeeOther)
}

func (h reportHandlers) document(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	day := r.PostFormValue("day")
	id, err := h.d.Reports.Document(r.Context(), u, r.PathValue("rid"), day, r.PostFormValue("week") == "1", reqLang(r))
	switch {
	case errors.Is(err, pages.ErrInvalid):
		h.showWith(w, r, day, err, nil)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
	}
}

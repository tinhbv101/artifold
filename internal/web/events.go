package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

const (
	eventsPath  = calendarPath + "/events"
	localMinute = "2006-01-02T15:04"
	endsUntil   = "until"
	endsTimes   = "times"
	firstHour   = 9
)

type eventHandlers struct{ pageHandlers }

func (h eventHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+eventsPath+"/new", read(h.blank))
	mux.Handle("GET "+eventsPath+"/{eid}", read(h.show))
	mux.Handle("GET "+eventsPath+"/{eid}/edit", read(h.edit))
	mux.Handle("POST "+eventsPath, write(h.create))
	mux.Handle("POST "+eventsPath+"/{eid}", write(h.update))
	mux.Handle("POST "+eventsPath+"/{eid}/cancel", write(h.userAction(h.cancel)))
	mux.Handle("POST "+eventsPath+"/{eid}/answer", write(h.userAction(h.answer)))
}

type eventView struct {
	teamevents.Event
	When, OwnWhen, Zone string
	Repeats             string
	Over                bool
	Answers             []eventAnswer
	Form                *eventForm
}

type eventAnswer struct {
	Answer string
	People []teamevents.Person
}

type eventForm struct {
	ID, Day, Scope      string
	Version             int64
	Title, Place, Note  string
	AllDay              bool
	Start, End          string
	StartDay, EndDay    string
	Zone                string
	Workspace           int64
	Private             bool
	Page, PageWas       string
	Repeat, Ends, Until string
	Times               int
	On                  []string
	Remind              int
	People              []int64
	Members             []teamevents.Person
	Places              []glossary.Place
	Weekdays            []eventWeekday
	Reminds             []int
	Limits              eventLimits
	Error, Now          string
	Back                string
}

type eventLimits struct{ Title, Place, Note, Times int }

type eventWeekday struct{ Value, Label string }

// OneOnly reports whether the form is for a single occurrence of a repeating event.
func (f *eventForm) OneOnly() bool { return f.Scope == teamevents.One }

// Chosen reports whether a member is invited in the form.
func (f *eventForm) Chosen(id int64) bool { return slices.Contains(f.People, id) }

// Falls reports whether a weekday is ticked in the form.
func (f *eventForm) Falls(day string) bool { return slices.Contains(f.On, day) }

func eventWeekdays() []eventWeekday {
	out := make([]eventWeekday, 0, len(weekdayKeys))
	for i, name := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
		out = append(out, eventWeekday{name, weekdayKeys[i]})
	}
	return out
}

func eventWhen(lang string, e teamevents.Event, zone *time.Location) string {
	if e.AllDay {
		zone = time.UTC
	}
	from, to := e.Start.In(zone), e.End.In(zone)
	first, last := from.Format(dayLayouts[lang]), to.Add(-time.Nanosecond).Format(dayLayouts[lang])
	switch {
	case e.AllDay && first == last:
		return i18n.T(lang, "event.all_day_0", first)
	case e.AllDay:
		return i18n.T(lang, "event.all_days_0_1", first, last)
	}
	offset := ""
	if offsetMatters(from, to) {
		offset = " (UTC-07:00)"
	}
	if first == last {
		return i18n.T(lang, "event.when_0_1_2", first, from.Format("15:04"+offset), to.Format("15:04"+offset))
	}
	return i18n.T(lang, "cal.0_to_1", from.Format(whenLayouts[lang]+offset), to.Format(whenLayouts[lang]+offset))
}

func offsetMatters(from, to time.Time) bool {
	_, first := from.Zone()
	_, last := to.Zone()
	return first != last || clockRepeats(from) || clockRepeats(to)
}

func clockRepeats(t time.Time) bool {
	_, own := t.Zone()
	for _, away := range []time.Duration{-12 * time.Hour, 12 * time.Hour} {
		_, near := t.Add(away).Zone()
		_, twin := t.Add(time.Duration(own-near) * time.Second).Zone()
		if near != own && twin == near {
			return true
		}
	}
	return false
}

func repeatText(lang string, e teamevents.Event) string {
	r := e.Repeat
	if r.Every == "" {
		return ""
	}
	text := i18n.T(lang, "event.repeat_"+r.Every)
	if r.Every == teamevents.Weekly {
		var on []string
		for _, d := range eventWeekdays() {
			if slices.Contains(r.On, d.Value) {
				on = append(on, i18n.T(lang, d.Label))
			}
		}
		text += ": " + strings.Join(on, ", ")
	}
	if r.Times > 0 {
		return text + " · " + i18n.T(lang, "event.0_times", r.Times)
	}
	until, err := time.Parse(dateLayout, r.Until)
	if err != nil {
		return text
	}
	return text + " · " + i18n.T(lang, "event.until_0", until.Format(dayLayouts[lang]))
}

func (h eventHandlers) show(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "event.title")
	e, err := h.d.Events.Get(r.Context(), v.User, r.PathValue("eid"), r.URL.Query().Get("day"))
	if errors.Is(err, pages.ErrNotFound) {
		e, err = h.d.Events.Get(r.Context(), v.User, r.PathValue("eid"), "")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	zone, _, known := h.zoneOf(r)
	if !known {
		zone = e.Location()
	}
	ev := &eventView{Event: e, When: eventWhen(v.Lang, e, zone), Zone: zone.String(), Repeats: repeatText(v.Lang, e), Over: e.Over(h.d.Events.Now())}
	if own := eventWhen(v.Lang, e, e.Location()); own != ev.When {
		ev.OwnWhen = own
	}
	for _, answer := range []string{teamevents.Yes, teamevents.Maybe, "", teamevents.No} {
		group := eventAnswer{Answer: answer}
		for _, p := range e.People {
			if p.Answer == answer {
				group.People = append(group.People, p)
			}
		}
		if len(group.People) > 0 {
			ev.Answers = append(ev.Answers, group)
		}
	}
	v.Title, v.Event = e.Title, ev
	w.Header().Set("Cache-Control", "no-store")
	render(w, "event", "layout", http.StatusOK, v)
}

func (h eventHandlers) blank(w http.ResponseWriter, r *http.Request) {
	zone, _, known := h.zoneOf(r)
	if _, named := teamevents.Zone(zone.String()); !known && !named {
		zone = time.UTC
	}
	start := h.d.Events.Now().In(zone).Truncate(time.Hour).Add(time.Hour)
	if day, err := time.ParseInLocation(dateLayout, r.URL.Query().Get("date"), zone); err == nil && day.After(start) {
		start = day.Add(firstHour * time.Hour)
	}
	f := &eventForm{Zone: zone.String(), Start: start.Format(localMinute), End: start.Add(time.Hour).Format(localMinute), StartDay: start.Format(dateLayout), EndDay: start.Format(dateLayout), Ends: endsTimes, Times: 10}
	h.renderForm(w, r, http.StatusOK, f)
}

func (h eventHandlers) edit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	in := r.URL.Query()
	e, err := h.d.Events.Get(r.Context(), u, r.PathValue("eid"), in.Get("day"))
	if err == nil && !e.CanEdit {
		err = pages.ErrForbidden
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderForm(w, r, http.StatusOK, h.formOf(e, in.Get("scope")))
}

func (h eventHandlers) formOf(e teamevents.Event, scope string) *eventForm {
	if e.Repeat.Every == "" {
		scope = ""
	} else if scope != teamevents.One {
		scope, e = teamevents.Following, e.Planned()
	}
	f := &eventForm{ID: e.ID, Day: e.Day, Scope: scope, Version: e.Version, Title: e.Title, Place: e.Place, Note: e.Note, AllDay: e.AllDay, Zone: e.Zone, Workspace: e.WorkspaceID,
		Private: e.Private, Repeat: e.Repeat.Every, On: e.Repeat.On, Until: e.Repeat.Until, Remind: e.Remind, Ends: endsUntil}
	if e.Repeat.Times > 0 || e.Repeat.Every == "" {
		f.Ends, f.Times = endsTimes, e.Remaining()
	}
	zone := e.Location()
	if e.AllDay {
		zone = time.UTC
	}
	start, last := e.Start.In(zone), e.End.In(zone)
	f.StartDay, f.EndDay = start.Format(dateLayout), last.Add(-time.Nanosecond).Format(dateLayout)
	if e.AllDay {
		start = start.Add(firstHour * time.Hour)
		last = start.Add(time.Hour)
	}
	f.Start, f.End = start.Format(localMinute), last.Format(localMinute)
	for _, p := range e.People {
		f.People = append(f.People, p.ID)
	}
	if e.PageID != "" {
		f.Page = h.d.Cfg.AppOrigin + "/a/" + e.PageID
		f.PageWas = f.Page
	}
	return f
}

func (h eventHandlers) renderForm(w http.ResponseWriter, r *http.Request, status int, f *eventForm) {
	title := "event.new"
	f.Back = calendarPath
	if f.ID != "" {
		title, f.Back = "event.edit", eventsPath+"/"+url.PathEscape(f.ID)+"?"+url.Values{"day": {f.Day}}.Encode()
	}
	v := h.data(r, title)
	var err error
	if f.Members, err = h.d.Events.People(r.Context(), v.User); err == nil {
		f.Places, err = h.d.Glossary.Places(r.Context(), v.User)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Weekdays, f.Reminds = eventWeekdays(), teamevents.Reminds
	f.Limits = eventLimits{teamevents.MaxTitle, teamevents.MaxPlace, teamevents.MaxNote, teamevents.MaxTimes}
	v.Event = &eventView{Form: f}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "event", "layout", status, v)
}

func (h eventHandlers) typed(r *http.Request) (*eventForm, error) {
	get := r.PostFormValue
	f := &eventForm{ID: r.PathValue("eid"), Day: get("day"), Scope: get("scope"), Title: get("title"), Place: get("place"), Note: get("note"), AllDay: get("when") == "days",
		Start: get("start"), End: get("end"), StartDay: get("start_day"), EndDay: get("end_day"), Zone: strings.TrimSpace(get("zone")), Private: get("private") == "1",
		Page: strings.TrimSpace(get("page")), PageWas: get("page_was"), Repeat: get("repeat"), Ends: get("ends"), Until: get("until"), On: r.PostForm["on"]}
	f.Version, _ = strconv.ParseInt(get("version"), 10, 64)
	f.Times, _ = strconv.Atoi(get("times"))
	f.Remind, _ = strconv.Atoi(get("remind"))
	var err error
	if f.Workspace, err = optionalID(r, "workspace"); err != nil {
		return nil, err
	}
	for _, s := range r.PostForm["people"] {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, pages.ErrInvalid
		}
		f.People = append(f.People, id)
	}
	return f, nil
}

func (f *eventForm) times() (start, end string) {
	if f.AllDay {
		return f.StartDay, f.EndDay
	}
	return f.Start, f.End
}

func (f *eventForm) repeat() teamevents.Repeat {
	r := teamevents.Repeat{Every: f.Repeat}
	if f.Repeat == "" {
		return r
	}
	if f.Repeat == teamevents.Weekly {
		r.On = f.On
	}
	if f.Ends == endsUntil {
		r.Until = f.Until
	} else {
		r.Times = f.Times
	}
	return r
}

func (h eventHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := h.typed(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	start, end := f.times()
	e, err := h.d.Events.Create(r.Context(), u, teamevents.Input{Title: f.Title, Start: start, End: end, AllDay: f.AllDay, Zone: f.Zone, Place: f.Place, Note: f.Note,
		Workspace: f.Workspace, Private: f.Private, Page: pageRef(f.Page), People: f.People, Repeat: f.repeat(), Remind: f.Remind})
	h.saved(w, r, f, e, err)
}

func (h eventHandlers) update(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := h.typed(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	now, err := h.d.Events.Get(r.Context(), u, f.ID, f.Day)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if now.Invited && !slices.Contains(f.People, u.ID) {
		f.People = append(f.People, u.ID)
	}
	e, err := h.d.Events.Update(r.Context(), u, f.ID, f.change(h.formOf(now, f.Scope)))
	if errors.Is(err, teamevents.ErrStale) {
		zone, _, _ := h.zoneOf(r)
		f.Version, f.Now = now.Version, now.Title+" · "+eventWhen(i18n.Normalize(reqLang(r)), now, zone)
		h.renderForm(w, r, http.StatusConflict, f)
		return
	}
	h.saved(w, r, f, e, err)
}

func (f *eventForm) change(was *eventForm) teamevents.Change {
	start, end := f.times()
	c := teamevents.Change{Day: f.Day, Scope: f.Scope, Version: &f.Version}
	if from, to := was.times(); start != from || end != to || f.AllDay != was.AllDay || f.Zone != was.Zone {
		c.Start, c.End = &start, &end
	}
	if f.OneOnly() {
		return c
	}
	c.Title, c.AllDay, c.Zone, c.Place, c.Note, c.Workspace, c.Private, c.People, c.Remind = &f.Title, &f.AllDay, &f.Zone, &f.Place, &f.Note, &f.Workspace, &f.Private, &f.People, &f.Remind
	if page := pageRef(f.Page); page != pageRef(f.PageWas) {
		c.Page = &page
	}
	if now, before := f.repeat(), was.repeat(); now.Every != before.Every || now.Until != before.Until || now.Times != before.Times || !sameDays(now.On, before.On) {
		c.Repeat = &now
	}
	return c
}

func sameDays(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (h eventHandlers) saved(w http.ResponseWriter, r *http.Request, f *eventForm, e teamevents.Event, err error) {
	if errors.Is(err, pages.ErrInvalid) {
		f.Error = strings.TrimPrefix(strings.TrimPrefix(i18n.LocalizePage(err, reqLang(r)), pages.ErrInvalid.Error()), ": ")
		h.renderForm(w, r, http.StatusBadRequest, f)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, e.Path(), http.StatusSeeOther)
}

func (h eventHandlers) cancel(r *http.Request, u auth.User) (string, error) {
	version, err := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	if err != nil {
		return "", pages.ErrInvalid
	}
	day := r.PostFormValue("day")
	err = h.d.Events.Cancel(r.Context(), u, r.PathValue("eid"), day, r.PostFormValue("scope"), &version)
	if errors.Is(err, teamevents.ErrStale) {
		err = i18n.Wrap(pages.ErrInvalid, "sự kiện vừa được thay đổi, hãy mở lại rồi thử lần nữa")
	}
	return calendarPath + "?" + url.Values{"date": {day}}.Encode(), err
}

func (h eventHandlers) answer(r *http.Request, u auth.User) (string, error) {
	id := r.PathValue("eid")
	return eventsPath + "/" + url.PathEscape(id) + "?" + url.Values{"day": {r.PostFormValue("day")}}.Encode(), h.d.Events.Answer(r.Context(), u, id, r.PostFormValue("answer"))
}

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
	"teampages/internal/glossary"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timechoice"
)

const (
	timesPath      = notify.TimesPath
	slotField      = "slot-"
	firstSlots     = 5
	defaultMinutes = 60
)

type timesHandlers struct{ pageHandlers }

func (h timesHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+timesPath, read(h.list))
	mux.Handle("GET "+timesPath+"/new", read(h.blank))
	mux.Handle("GET "+timesPath+"/{qid}", read(h.show))
	mux.Handle("POST "+timesPath, write(h.ask))
	mux.Handle("POST "+timesPath+"/{qid}/answer", write(h.answer))
	mux.Handle("POST "+timesPath+"/{qid}/decide", write(h.decide))
	mux.Handle("POST "+timesPath+"/{qid}/close", write(h.close))
}

type timesView struct {
	List     []timesRow
	Partial  bool
	One      *timesOne
	Form     *timesForm
	Reload   bool
	ZoneSent string
}

// Words are the answers to choose from.
func (v *timesView) Words() []string {
	return []string{timechoice.Yes, timechoice.Maybe, timechoice.No}
}

type timesRow struct {
	timechoice.Choice
	Closes  string
	Replied bool
}

type timesOne struct {
	timechoice.Choice
	Slots             []timesSlot
	Rows              []timesPerson
	Zone, OwnZone     string
	Closes, EventPath string
	Replied           bool
	Error             string
}

type timesSlot struct {
	timechoice.Slot
	When, OwnWhen string
	Chosen        bool
	Silent, Away  int
}

type timesPerson struct {
	timechoice.Person
	Cells []timesCell
}

type timesCell struct {
	Answer       string
	Away, Chosen bool
}

type timesForm struct {
	Title, Place, Note string
	Zone               string
	Minutes            int
	Starts             []string
	Workspace          int64
	Private            bool
	People             []int64
	Members            []teamevents.Person
	Places             []glossary.Place
	Limits             timesLimits
	Error              string
	Once               string
}

type timesLimits struct{ Title, Place, Note, MinMinutes, MaxMinutes, Days int }

// Chosen reports whether a member is asked in the form.
func (f *timesForm) Chosen(id int64) bool { return slices.Contains(f.People, id) }

// First are the fields for a start that are always shown.
func (f *timesForm) First() []string { return f.Starts[:firstSlots] }

// Rest are the fields for a start that open on demand.
func (f *timesForm) Rest() []string { return f.Starts[firstSlots:] }

// More reports whether one of the folded fields holds something.
func (f *timesForm) More() bool {
	return slices.ContainsFunc(f.Rest(), func(s string) bool { return s != "" })
}

func (h timesHandlers) page(w http.ResponseWriter, r *http.Request, status int, title string, tv *timesView) {
	v := h.data(r, "times.title")
	if title != "" {
		v.Title = title
	}
	_, tv.ZoneSent, _ = h.zoneOf(r)
	tv.Reload = r.Method == http.MethodGet
	v.Times = tv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "timechoice", "layout", status, v)
}

func (h timesHandlers) list(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, more, err := h.d.Times.List(r.Context(), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	lang := i18n.Normalize(reqLang(r))
	tv := &timesView{Partial: more, List: make([]timesRow, len(list))}
	for i, c := range list {
		tv.List[i] = timesRow{c, c.Closes.In(h.zoneFor(r, c)).Format(whenLayouts[lang]), replied(c)}
	}
	h.page(w, r, http.StatusOK, "", tv)
}

func (h timesHandlers) zoneFor(r *http.Request, c timechoice.Choice) *time.Location {
	if zone, _, known := h.zoneOf(r); known {
		return zone
	}
	return c.Location()
}

func (h timesHandlers) show(w http.ResponseWriter, r *http.Request) {
	h.showWith(w, r, nil, nil)
}

func (h timesHandlers) showWith(w http.ResponseWriter, r *http.Request, refused error, typed []timechoice.Answer) {
	u, _ := auth.UserFrom(r.Context())
	c, err := h.d.Times.Get(r.Context(), u, r.PathValue("qid"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	one, status := timesOf(i18n.Normalize(reqLang(r)), c, h.zoneFor(r, c)), http.StatusOK
	if refused != nil {
		one.Error, status = plainRefusal(r, refused), http.StatusBadRequest
	}
	for _, a := range typed {
		if a.Slot <= len(one.Slots) && !one.Slots[a.Slot-1].Over {
			one.Slots[a.Slot-1].Mine = a.Answer
		}
	}
	h.page(w, r, status, c.Title, &timesView{One: one})
}

func plainRefusal(r *http.Request, err error) string {
	return strings.TrimPrefix(strings.TrimPrefix(i18n.LocalizePage(err, reqLang(r)), pages.ErrInvalid.Error()), ": ")
}

func replied(c timechoice.Choice) bool {
	return slices.ContainsFunc(c.Slots, func(s timechoice.Slot) bool { return s.Mine != "" })
}

func timesOf(lang string, c timechoice.Choice, zone *time.Location) *timesOne {
	one := &timesOne{Choice: c, Zone: zone.String(), Closes: c.Closes.In(zone).Format(whenLayouts[lang]), Slots: make([]timesSlot, len(c.Slots)), Replied: replied(c)}
	if c.EventID != "" {
		one.EventPath = eventsPath + "/" + c.EventID
	}
	for i, s := range c.Slots {
		e := teamevents.Event{Start: s.Start, End: s.End}
		slot := timesSlot{Slot: s, When: eventWhen(lang, e, zone), Chosen: s.N == c.Chosen, Silent: c.Total - s.Yes - s.Maybe - s.No}
		if own := eventWhen(lang, e, c.Location()); own != slot.When {
			slot.OwnWhen, one.OwnZone = own, c.Zone
		}
		one.Slots[i] = slot
	}
	for _, p := range c.People {
		row := timesPerson{Person: p}
		for i, a := range p.Answers {
			away := slices.Contains(p.Away, i+1)
			if away {
				one.Slots[i].Away++
			}
			row.Cells = append(row.Cells, timesCell{Answer: a, Away: away, Chosen: i+1 == c.Chosen})
		}
		one.Rows = append(one.Rows, row)
	}
	return one
}

func (h timesHandlers) blank(w http.ResponseWriter, r *http.Request) {
	zone, _, known := h.zoneOf(r)
	if _, named := teamevents.Zone(zone.String()); !known && !named {
		zone = time.UTC
	}
	h.renderForm(w, r, http.StatusOK, &timesForm{Zone: zone.String(), Minutes: defaultMinutes, Once: rand.Text()})
}

func (h timesHandlers) renderForm(w http.ResponseWriter, r *http.Request, status int, f *timesForm) {
	u, _ := auth.UserFrom(r.Context())
	var err error
	if f.Members, err = h.d.Events.People(r.Context(), u); err == nil {
		f.Places, err = h.d.Glossary.Places(r.Context(), u)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Starts = append(slices.Clone(f.Starts), make([]string, timechoice.MaxSlots)...)[:timechoice.MaxSlots]
	f.Limits = timesLimits{teamevents.MaxTitle, teamevents.MaxPlace, teamevents.MaxNote, timechoice.MinMinutes, timechoice.MaxMinutes, timechoice.AheadDays}
	h.page(w, r, status, "", &timesView{Form: f})
}

func (h timesHandlers) ask(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	get := r.PostFormValue
	f := &timesForm{Title: get("title"), Place: get("place"), Note: get("note"), Zone: strings.TrimSpace(get("zone")), Private: get("private") == "1", Once: get("once")}
	f.Minutes, _ = strconv.Atoi(get("minutes"))
	f.Starts = slices.DeleteFunc(slices.Clone(r.PostForm["starts"]), func(s string) bool { return s == "" })
	var err error
	if f.Workspace, err = optionalID(r, "workspace"); err == nil {
		f.People, err = postedIDs(r.PostForm["people"])
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	c, err := h.d.Times.Ask(r.Context(), u, timechoice.Input{Title: f.Title, Place: f.Place, Note: f.Note, Zone: f.Zone, Minutes: f.Minutes, Starts: f.Starts,
		Workspace: f.Workspace, Private: f.Private, People: f.People, Once: f.Once})
	switch {
	case errors.Is(err, pages.ErrInvalid):
		f.Error = plainRefusal(r, err)
		h.renderForm(w, r, http.StatusBadRequest, f)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, c.Path(), http.StatusSeeOther)
	}
}

func postedIDs(values []string) ([]int64, error) {
	var out []int64
	for _, s := range values {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, pages.ErrInvalid
		}
		out = append(out, id)
	}
	return out, nil
}

func (h timesHandlers) done(w http.ResponseWriter, r *http.Request, to string, err error, typed []timechoice.Answer) {
	switch {
	case errors.Is(err, pages.ErrInvalid):
		h.showWith(w, r, err, typed)
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

func (h timesHandlers) answer(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("qid")
	var answers []timechoice.Answer
	for n := 1; n <= timechoice.MaxSlots; n++ {
		if a := r.PostFormValue(slotField + strconv.Itoa(n)); a != "" {
			answers = append(answers, timechoice.Answer{Slot: n, Answer: a})
		}
	}
	h.done(w, r, timechoice.PathOf(id), h.d.Times.Answer(r.Context(), u, id, answers), answers)
}

func (h timesHandlers) decide(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	n, _ := strconv.Atoi(r.PostFormValue("slot"))
	c, err := h.d.Times.Decide(r.Context(), u, r.PathValue("qid"), n)
	to := timechoice.PathOf(r.PathValue("qid"))
	if c.EventID != "" {
		to = eventsPath + "/" + c.EventID
	}
	h.done(w, r, to, err, nil)
}

func (h timesHandlers) close(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("qid")
	h.done(w, r, timechoice.PathOf(id), h.d.Times.Close(r.Context(), u, id), nil)
}

package web

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/i18n"
)

const (
	calendarPath = "/calendar"
	viewWeek     = "week"
	viewMonth    = "month"
	firstYear    = 1970
	lastYear     = 2200
)

var (
	shownPerDay = map[string]int{viewMonth: 3, viewWeek: 15}
	weekdayKeys = []string{"cal.monday", "cal.tuesday", "cal.wednesday", "cal.thursday", "cal.friday", "cal.saturday", "cal.sunday"}
)

type calendarHandlers struct{ pageHandlers }

func (h calendarHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+calendarPath, read(h.show))
}

type calendarDay struct {
	Date, Weekday  string
	Number         int
	Out, Today     bool
	Picked         bool
	Entries, Shown []agendaRow
	More           int
	URL            string
}

type calendarView struct {
	agenda.List
	View, Date, Kind, Page string
	Mine                   bool
	Kinds, Weekdays        []string
	Weeks                  [][]calendarDay
	Day                    *calendarDay
	Heading                string
	Prev, Next, Now        string
	KnownZone              bool
	OuterOnly              bool
	CanAdd                 bool
	ZoneSent               string
}

func (v *calendarView) link(view, date, day string) string {
	q := url.Values{}
	mine := ""
	if v.Mine {
		mine = "1"
	}
	for k, s := range map[string]string{"view": view, "date": date, "day": day, "kind": v.Kind, "page": v.Page, "mine": mine} {
		if s != "" && s != viewMonth {
			q.Set(k, s)
		}
	}
	if len(q) == 0 {
		return calendarPath
	}
	return calendarPath + "?" + q.Encode()
}

// ViewURL keeps the day and filters and changes between month and week.
func (v *calendarView) ViewURL(view string) string { return v.link(view, v.Date, "") }

// CloseURL goes back to the grid, on the day that was open unless that would change the month.
func (v *calendarView) CloseURL() string {
	date := v.Date
	if v.Day != nil && !v.Day.Out {
		date = v.Day.Date
	}
	return v.link(v.View, date, "") + "#d-" + date
}

func (v *calendarView) Filtered() bool { return v.Mine || v.Kind != "" || v.Page != "" }

func monday(t time.Time) time.Time { return t.AddDate(0, 0, -(int(t.Weekday())+6)%7) }

func span(view string, at time.Time) (from, to, prev, next time.Time) {
	if view == viewWeek {
		from = monday(at)
		return from, from.AddDate(0, 0, 6), from.AddDate(0, 0, -7), from.AddDate(0, 0, 7)
	}
	first := at.AddDate(0, 0, 1-at.Day())
	last := first.AddDate(0, 1, -1)
	return monday(first), monday(last).AddDate(0, 0, 6), first.AddDate(0, -1, 0), first.AddDate(0, 1, 0)
}

func (h calendarHandlers) show(w http.ResponseWriter, r *http.Request) {
	v, in := h.data(r, "cal.title"), r.URL.Query()
	zone, sent, known := h.zoneOf(r)
	at, err := time.Parse(dateLayout, in.Get("date"))
	if err != nil || at.Year() < firstYear || at.Year() > lastYear {
		at, _ = time.Parse(dateLayout, h.d.Agenda.Today(zone))
	}
	cv := &calendarView{View: viewMonth, Date: at.Format(dateLayout), Kind: in.Get("kind"), Page: in.Get("page"), Mine: in.Get("mine") == "1",
		Kinds: kindsFor(v.User, agenda.RangeKinds), Weekdays: weekdayKeys, ZoneSent: sent, KnownZone: known, CanAdd: h.d.Events != nil && !v.User.External}
	if in.Get("view") == viewWeek {
		cv.View = viewWeek
	}
	from, to, prev, next := span(cv.View, at)
	cv.List, err = h.d.Agenda.Range(r.Context(), v.User, agenda.Range{From: from.Format(dateLayout), To: to.Format(dateLayout), Page: cv.Page, Kind: cv.Kind, Mine: cv.Mine, Zone: zone})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	cv.Heading = at.Format(i18n.T(v.Lang, "cal.month_layout"))
	if cv.View == viewWeek {
		cv.Heading = i18n.T(v.Lang, "cal.0_to_1", from.Format(dayLayouts[v.Lang]), to.Format(dayLayouts[v.Lang]))
	}
	cv.Prev, cv.Next, cv.Now = cv.link(cv.View, prev.Format(dateLayout), ""), cv.link(cv.View, next.Format(dateLayout), ""), cv.link(cv.View, "", "")
	cv.fill(v.Lang, zone, from, to, at.Month(), in.Get("day"))
	v.Calendar = cv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "calendar", "layout", http.StatusOK, v)
}

func (v *calendarView) fill(lang string, zone *time.Location, from, to time.Time, month time.Month, picked string) {
	byDay := map[string][]agendaRow{}
	v.OuterOnly = len(v.Entries) > 0
	slices.SortStableFunc(v.Entries, func(a, b agenda.Entry) int { return cmp.Compare(awayRank(a), awayRank(b)) })
	for _, e := range v.Entries {
		if e.Away != nil {
			row := awayRow(lang, e)
			for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
				if date := d.Format(dateLayout); date >= e.Away.From && date <= e.Away.To {
					byDay[date] = append(byDay[date], row)
				}
			}
			continue
		}
		row := agendaRow{Entry: e, Fixed: true}
		if e.Event == nil {
			byDay[e.Day] = append(byDay[e.Day], row)
			continue
		}
		row.When = eventWhen(lang, *e.Event, zone)
		first, _ := time.Parse(dateLayout, e.Event.FromDay)
		for d := first; !d.After(to) && d.Format(dateLayout) <= e.Event.ToDay; d = d.AddDate(0, 0, 1) {
			row.Clock = ""
			if d.Equal(first) && !e.Event.AllDay {
				row.Clock = e.Event.Start.In(zone).Format("15:04")
			}
			byDay[d.Format(dateLayout)] = append(byDay[d.Format(dateLayout)], row)
		}
	}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		date := d.Format(dateLayout)
		all := byDay[date]
		day := calendarDay{Date: date, Weekday: weekdayKeys[(int(d.Weekday())+6)%7], Number: d.Day(), Out: v.View == viewMonth && d.Month() != month,
			Today: date == v.Today, Picked: date == v.Date, Entries: all, Shown: all[:min(len(all), shownPerDay[v.View])], URL: v.link(v.View, v.Date, date) + "#day"}
		day.More = len(all) - len(day.Shown)
		v.OuterOnly = v.OuterOnly && (day.Out || len(all) == 0)
		if d.Weekday() == time.Monday {
			v.Weeks = append(v.Weeks, nil)
		}
		last := len(v.Weeks) - 1
		v.Weeks[last] = append(v.Weeks[last], day)
		if date == picked {
			v.Day = &day
		}
	}
}

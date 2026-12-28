package teamevents

import (
	"math/bits"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// Input is a new event. Start and End are days for a whole-day event, both included; otherwise "2006-01-02T15:04" in Zone,
// or RFC 3339. Workspace 0 is the whole team. The author always takes part and need not be among People.
type Input struct {
	Title      string
	Start, End string
	AllDay     bool
	Zone       string
	Place      string
	Note       string
	Workspace  int64
	Private    bool
	Page       string
	People     []int64
	Repeat     Repeat
	Remind     int
}

// Change changes the fields that are set, for the occurrence Day alone or from it on. Start alone keeps the length. With
// Version it changes nothing once the event has another version.
type Change struct {
	Day     string
	Scope   string
	Version *int64

	Title      *string
	Start, End *string
	AllDay     *bool
	Zone       *string
	Place      *string
	Note       *string
	Workspace  *int64
	Private    *bool
	Page       *string
	People     *[]int64
	Repeat     *Repeat
	Remind     *int
}

func (c Change) beyondTimes() bool {
	return c.Title != nil || c.AllDay != nil || c.Zone != nil || c.Place != nil || c.Note != nil || c.Workspace != nil || c.Private != nil ||
		c.Page != nil || c.People != nil || c.Repeat != nil || c.Remind != nil
}

const (
	minute    = "2006-01-02T15:04"
	joiner    = '\u200d'
	firstYear = 2000
	lastYear  = 2100
)

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func weekdayNames(mask int) []string {
	var out []string
	for i, name := range weekdays {
		if mask&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func cleanText(s string, most int, lines bool) (string, bool) {
	if s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")); !lines {
		s = strings.Join(strings.Fields(s), " ")
	}
	hidden := func(r rune) bool { return !unicode.IsGraphic(r) && r != joiner && (!lines || r != '\n' && r != '\t') }
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, hidden)
}

func parseAt(s string, allDay bool, loc *time.Location) (time.Time, error) {
	if allDay {
		if d, err := time.Parse(time.DateOnly, s); err == nil {
			return d, nil
		}
		return time.Time{}, i18n.Wrap(pages.ErrInvalid, "ngày “{0}” không hợp lệ, hãy viết dạng YYYY-MM-DD", s)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Truncate(time.Minute).In(loc), nil
	}
	naive, err := time.Parse(minute, s)
	if err != nil {
		return time.Time{}, i18n.Wrap(pages.ErrInvalid, "giờ “{0}” không hợp lệ, hãy viết dạng YYYY-MM-DDTHH:MM", s)
	}
	t := wall(naive, clockOf(naive), loc)
	if t.Format(minute) != s {
		return time.Time{}, i18n.Wrap(pages.ErrInvalid, "không có giờ “{0}” ở múi giờ {1}, vì đồng hồ được chỉnh lúc đó", s, loc.String())
	}
	return t, nil
}

func badZone() error { return i18n.Wrap(pages.ErrInvalid, "múi giờ không hợp lệ") }

func tooManyPeople() error {
	return i18n.Wrap(pages.ErrInvalid, "mỗi sự kiện có tối đa {0} người", MaxPeople)
}

func formatAt(t time.Time, allDay bool) string {
	if allDay {
		return t.UTC().Format(time.DateOnly)
	}
	return t.Format(time.RFC3339)
}

func parseSpan(from, to string, allDay bool, loc *time.Location) (start, end time.Time, err error) {
	if start, err = parseAt(from, allDay, loc); err != nil {
		return start, end, err
	}
	if end, err = parseAt(to, allDay, loc); err != nil {
		return start, end, err
	}
	if allDay {
		end = end.AddDate(0, 0, 1)
	}
	switch {
	case start.Year() < firstYear || end.Year() > lastYear:
		return start, end, i18n.Wrap(pages.ErrInvalid, "sự kiện phải nằm trong các năm {0} đến {1}", firstYear, lastYear)
	case !end.After(start):
		return start, end, i18n.Wrap(pages.ErrInvalid, "giờ kết thúc phải sau giờ bắt đầu")
	case end.Sub(start) > MaxDays*day:
		return start, end, i18n.Wrap(pages.ErrInvalid, "một sự kiện dài tối đa {0} ngày", MaxDays)
	}
	return start, end, nil
}

func (r *rule) set(start, end time.Time, allDay bool, loc *time.Location) {
	r.loc, r.allDay, r.length = loc, allDay, end.Sub(start)
	if allDay {
		start = start.UTC()
	} else {
		start, end = start.In(loc), end.In(loc)
		r.clock = clockOf(start)
		r.close = civilDay(end).Sub(civilDay(start)) + clockOf(end)
	}
	r.origin, r.first = start, civilDay(start)
}

func build(in Input, monthDay int) (Event, error) {
	e := Event{AllDay: in.AllDay, Zone: in.Zone, WorkspaceID: in.Workspace, Private: in.Private, PageID: in.Page, Remind: in.Remind, Repeat: in.Repeat}
	var ok bool
	if e.Title, ok = cleanText(in.Title, MaxTitle, false); !ok || e.Title == "" {
		return e, i18n.Wrap(pages.ErrInvalid, "tên sự kiện phải dài từ 1 đến {0} ký tự, không có ký tự ẩn", MaxTitle)
	}
	if e.Place, ok = cleanText(in.Place, MaxPlace, false); !ok {
		return e, i18n.Wrap(pages.ErrInvalid, "địa điểm dài tối đa {0} ký tự, không có ký tự ẩn", MaxPlace)
	}
	if e.Note, ok = cleanText(in.Note, MaxNote, true); !ok {
		return e, i18n.Wrap(pages.ErrInvalid, "ghi chú của sự kiện dài tối đa {0} ký tự, không có ký tự ẩn", MaxNote)
	}
	if !slices.Contains(Reminds, in.Remind) {
		return e, i18n.Wrap(pages.ErrInvalid, "chỉ nhắc được trước 10 phút, 1 giờ hoặc 1 ngày")
	}
	loc, ok := Zone(in.Zone)
	if !ok {
		return e, badZone()
	}
	start, end, err := parseSpan(in.Start, in.End, in.AllDay, loc)
	if err != nil {
		return e, err
	}
	e.rule = &rule{every: in.Repeat.Every, monthDay: monthDay, changes: map[string]change{}}
	e.rule.set(start, end, in.AllDay, loc)
	if err := e.rule.repeat(in.Repeat); err != nil {
		return e, err
	}
	e.Repeat.On = weekdayNames(e.rule.weekdays)
	return e, nil
}

// At reads a time the way Input takes it, in the time zone named zone.
func At(s, zone string) (time.Time, error) {
	loc, ok := Zone(zone)
	if !ok {
		return time.Time{}, badZone()
	}
	return parseAt(s, false, loc)
}

// Draft checks a new event without storing it and returns it with its texts cleaned. It does not ask who may see it.
func Draft(in Input) (Event, error) {
	e, err := build(in, 0)
	if err != nil {
		return Event{}, err
	}
	return e.at(e.rule.planned(e.rule.first), e.rule.loc), nil
}

func (r *rule) repeat(in Repeat) error {
	r.last = r.first
	gap := day
	switch in.Every {
	case "":
		r.monthDay = 0
		if in.Until != "" || in.Times != 0 || len(in.On) > 0 {
			return i18n.Wrap(pages.ErrInvalid, "hãy chọn cách lặp lại: daily, weekly hoặc monthly")
		}
		return nil
	case Daily:
		r.monthDay = 0
	case Weekly:
		r.monthDay = 0
		for _, name := range in.On {
			i := slices.Index(weekdays, name)
			if i < 0 {
				return i18n.Wrap(pages.ErrInvalid, "ngày trong tuần phải là một trong: {0}", strings.Join(weekdays, ", "))
			}
			r.weekdays |= 1 << i
		}
		if len(in.On) == 0 {
			r.weekdays = 1 << r.first.Weekday()
		}
		if r.weekdays&(1<<r.first.Weekday()) == 0 {
			return i18n.Wrap(pages.ErrInvalid, "ngày bắt đầu phải rơi vào một trong các ngày lặp lại đã chọn")
		}
		gap = time.Duration(shortestGap(r.weekdays)) * day
	case Monthly:
		if r.monthDay == 0 {
			r.monthDay = r.first.Day()
		}
		gap = 28 * day
	default:
		return i18n.Wrap(pages.ErrInvalid, "hãy chọn cách lặp lại: daily, weekly hoặc monthly")
	}
	if r.length > gap {
		return i18n.Wrap(pages.ErrInvalid, "sự kiện dài hơn khoảng cách giữa hai lần lặp lại")
	}
	return r.end(in)
}

func shortestGap(mask int) int {
	if bits.OnesCount(uint(mask)) < 2 {
		return 7
	}
	best, twoWeeks := 7, mask|mask<<7
	for i, last := 0, -7; i < 14; i++ {
		if twoWeeks&(1<<i) != 0 {
			best, last = min(best, i-last), i
		}
	}
	return best
}

func (r *rule) end(in Repeat) error {
	limit := r.first.AddDate(MaxYears, 0, 0)
	if (in.Until == "") == (in.Times == 0) {
		return i18n.Wrap(pages.ErrInvalid, "sự kiện lặp lại cần ngày kết thúc hoặc số lần, chỉ một trong hai")
	}
	if in.Until != "" {
		until, err := time.Parse(time.DateOnly, in.Until)
		if err != nil || until.Before(r.first) || until.After(limit) {
			return i18n.Wrap(pages.ErrInvalid, "ngày kết thúc lặp lại phải từ ngày bắt đầu đến {0} năm sau", MaxYears)
		}
		for r.last = until; !r.occursOn(r.last); {
			r.last = r.last.AddDate(0, 0, -1)
		}
		return nil
	}
	if in.Times < 1 || in.Times > MaxTimes {
		return i18n.Wrap(pages.ErrInvalid, "số lần lặp lại phải từ 1 đến {0}", MaxTimes)
	}
	r.last = limit
	left := in.Times
	for d := r.first; !d.After(limit); d = d.AddDate(0, 0, 1) {
		if r.occursOn(d) {
			if left--; left == 0 {
				r.last = d
				return nil
			}
		}
	}
	return i18n.Wrap(pages.ErrInvalid, "sự kiện lặp lại kéo dài tối đa {0} năm", MaxYears)
}

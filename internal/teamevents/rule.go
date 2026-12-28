package teamevents

import (
	"cmp"
	"slices"
	"time"
)

// Ways to repeat.
const (
	Daily   = "daily"
	Weekly  = "weekly"
	Monthly = "monthly"
)

const (
	day         = 24 * time.Hour
	maxZoneName = 64
)

// Zone finds a time zone by its IANA name; ok is false for an empty or unknown one.
func Zone(name string) (loc *time.Location, ok bool) {
	if name == "" || name == "Local" || len(name) > maxZoneName || name[0] < 'A' || name[0] > 'Z' {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

type change struct {
	cancelled  bool
	start, end time.Time
}

type rule struct {
	loc         *time.Location
	allDay      bool
	first, last time.Time
	origin      time.Time
	clock       time.Duration
	close       time.Duration
	length      time.Duration
	every       string
	weekdays    int
	monthDay    int
	changes     map[string]change
}

type slot struct {
	day        string
	allDay     bool
	moved      bool
	start, end time.Time
}

func civilDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func clockOf(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
}

func daysIn(d time.Time) int { return time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day() }

func wall(d time.Time, clock time.Duration, loc *time.Location) time.Time {
	naive := civilDay(d).Add(clock)
	_, before := naive.Add(-day).In(loc).Zone()
	early := naive.Add(-time.Duration(before) * time.Second).In(loc)
	late := time.Date(naive.Year(), naive.Month(), naive.Day(), naive.Hour(), naive.Minute(), 0, 0, loc)
	reads := func(t time.Time) bool { return civilDay(t).Add(clockOf(t)).Equal(naive) }
	if !reads(early) && reads(late) {
		return late
	}
	return early
}

func (s slot) civil(viewer *time.Location) (from, to string) {
	if s.allDay {
		viewer = time.UTC
	}
	return s.start.In(viewer).Format(time.DateOnly), s.end.Add(-time.Nanosecond).In(viewer).Format(time.DateOnly)
}

func (s slot) inDays(from, to time.Time, viewer *time.Location) bool {
	first, last := s.civil(viewer)
	return first <= to.Format(time.DateOnly) && last >= from.Format(time.DateOnly)
}

func (s slot) instants(loc *time.Location) (start, end time.Time) {
	if s.allDay {
		return wall(s.start, 0, loc), wall(s.end, 0, loc)
	}
	return s.start, s.end
}

func (r *rule) occursOn(d time.Time) bool {
	switch {
	case d.Before(r.first) || d.After(r.last):
		return false
	case r.every == Daily:
		return true
	case r.every == Weekly:
		return r.weekdays&(1<<d.Weekday()) != 0
	case r.every == Monthly:
		return d.Day() == min(r.monthDay, daysIn(d))
	}
	return d.Equal(r.first)
}

func (r *rule) planned(d time.Time) slot {
	s := slot{day: d.Format(time.DateOnly), allDay: r.allDay, start: d}
	switch {
	case r.allDay:
	case d.Equal(r.first) && !r.origin.IsZero():
		s.start = r.origin
	default:
		s.start = wall(d, r.clock, r.loc)
		if s.end = wall(d, r.close, r.loc); s.end.After(s.start) {
			return s
		}
	}
	s.end = s.start.Add(r.length)
	return s
}

func (r *rule) slot(d time.Time) (slot, bool) {
	if !r.occursOn(d) {
		return slot{}, false
	}
	s := r.planned(d)
	c, changed := r.changes[s.day]
	if changed && !c.cancelled {
		s.moved, s.start, s.end = true, c.start, c.end
	}
	return s, !c.cancelled
}

func (r *rule) between(from, to time.Time, hit func(slot) bool) []slot {
	from, to = from.Add(-r.length-2*day), to.Add(2*day)
	if from.Before(r.first) {
		from = r.first
	}
	if to.After(r.last) {
		to = r.last
	}
	var out []slot
	for d := civilDay(from); !d.After(to); d = d.AddDate(0, 0, 1) {
		if s, ok := r.slot(d); ok && !s.moved && hit(s) {
			out = append(out, s)
		}
	}
	for name := range r.changes {
		d, err := time.Parse(time.DateOnly, name)
		if err != nil {
			continue
		}
		if s, ok := r.slot(d); ok && s.moved && hit(s) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b slot) int { return cmp.Or(a.start.Compare(b.start), cmp.Compare(a.day, b.day)) })
	return out
}

func (r *rule) earliest(from time.Time, value func(start, end time.Time) (time.Time, bool)) (best slot, at time.Time, found bool) {
	see := func(s slot) bool {
		v, ok := value(s.instants(r.loc))
		if ok && (!found || v.Before(at)) {
			best, at, found = s, v, true
		}
		return ok
	}
	if from = civilDay(from); from.Before(r.first) {
		from = r.first
	}
	for d := from; !d.After(r.last); d = d.AddDate(0, 0, 1) {
		if s, ok := r.slot(d); ok && !s.moved && see(s) {
			break
		}
	}
	for name := range r.changes {
		if d, err := time.Parse(time.DateOnly, name); err == nil {
			if s, ok := r.slot(d); ok && s.moved {
				see(s)
			}
		}
	}
	return best, at, found
}

func (r *rule) upcoming(now time.Time) (slot, bool) {
	s, _, ok := r.earliest(now.Add(-r.length-2*day), func(start, end time.Time) (time.Time, bool) { return start, end.After(now) })
	return s, ok
}

func (r *rule) nextDue(after, now time.Time, lead time.Duration) (time.Time, bool) {
	_, due, ok := r.earliest(after.Add(-2*day), func(start, end time.Time) (time.Time, bool) {
		return start.Add(-lead), start.Add(-lead).After(after) && end.After(now)
	})
	return due, ok
}

func (r *rule) bounds() (from, to time.Time) {
	from, to = r.planned(r.first).start, r.planned(r.last).end
	for _, c := range r.changes {
		if c.cancelled {
			continue
		}
		if c.start.Before(from) {
			from = c.start
		}
		if c.end.After(to) {
			to = c.end
		}
	}
	return from, to
}

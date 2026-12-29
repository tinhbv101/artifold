package tasks

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

const (
	MaxDeps     = 50
	MaxInterval = 365
)

var RecurEvery = []string{"daily", "weekly", "monthly"}

// Recur repeats a card when it is completed; Weekday (1 = Monday … 7 = Sunday) is for weekly, Day (1–31) for monthly.
// Anchor is the day a short month moved a monthly card from; it holds while the card stays on the last day of that month.
type Recur struct {
	Every    string `json:"every"`
	Interval int    `json:"interval,omitempty"`
	Weekday  int    `json:"weekday,omitempty"`
	Day      int    `json:"day,omitempty"`
	Anchor   int    `json:"anchor,omitempty"`
}

func validDate(raw json.RawMessage) bool {
	s := str(raw)
	_, err := time.Parse(DateLayout, s)
	return err == nil && len(s) == len(DateLayout)
}

func validSchedule(id string, d map[string]json.RawMessage) error {
	if raw, ok := d["start"]; ok {
		if !validDate(raw) {
			return errors.New("ngày bắt đầu phải có dạng YYYY-MM-DD")
		}
		if due, ok := d["due"]; ok && str(raw) > str(due) {
			return errors.New("ngày bắt đầu phải trước hoặc trùng hạn chót")
		}
	}
	if raw, ok := d["deps"]; ok {
		var ids []string
		if json.Unmarshal(raw, &ids) != nil || len(ids) == 0 || len(ids) > MaxDeps || hasDup(ids) ||
			slices.ContainsFunc(ids, func(x string) bool { return !live.ValidID(x) || x == id }) {
			return fmt.Errorf("phụ thuộc là 1–%d mã thẻ khác nhau, không gồm chính thẻ", MaxDeps)
		}
	}
	if raw, ok := d["milestone"]; ok && string(raw) != "1" {
		return errors.New("mốc chỉ nhận 1")
	}
	if raw, ok := d["from"]; ok && !live.ValidID(str(raw)) {
		return errors.New("thẻ gốc không hợp lệ")
	}
	if raw, ok := d["recur"]; ok {
		return validRecur(raw)
	}
	return nil
}

func validRecur(raw json.RawMessage) error {
	var m map[string]json.RawMessage
	var r Recur
	if json.Unmarshal(raw, &m) != nil || json.Unmarshal(raw, &r) != nil {
		return errors.New("lặp lại cần every và interval")
	}
	for k := range m {
		if !slices.Contains([]string{"every", "interval", "weekday", "day", "anchor"}, k) {
			return fmt.Errorf("lặp lại không có trường %s", k)
		}
	}
	_, hasWeekday := m["weekday"]
	_, hasDay := m["day"]
	_, hasAnchor := m["anchor"]
	switch {
	case !slices.Contains(RecurEvery, r.Every):
		return errors.New("lặp lại chỉ nhận daily, weekly, monthly")
	case r.Interval < 1 || r.Interval > MaxInterval:
		return fmt.Errorf("khoảng lặp từ 1 đến %d", MaxInterval)
	case hasWeekday && (r.Every != "weekly" || r.Weekday < 1 || r.Weekday > 7):
		return errors.New("thứ trong tuần (1–7) chỉ dùng khi lặp hằng tuần")
	case hasDay && (r.Every != "monthly" || r.Day < 1 || r.Day > 31):
		return errors.New("ngày trong tháng (1–31) chỉ dùng khi lặp hằng tháng")
	case hasAnchor && (r.Every != "monthly" || r.Anchor < 1 || r.Anchor > 31):
		return errors.New("ngày trong tháng (1–31) chỉ dùng khi lặp hằng tháng")
	}
	return nil
}

func writesDeps(o live.Op) bool {
	if o.Coll != "cards" {
		return false
	}
	_, ok := o.Fields["deps"]
	return o.Op == "set" || o.Op == "patch" && ok
}

// CheckDeps refuses a batch that closes a dependency cycle, or patches a card's dependencies to a card that does not
// exist; it reads only when the batch writes dependencies. Whole-record sets (restores, undo) may keep dangling ids.
func CheckDeps(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	if !slices.ContainsFunc(ops, writesDeps) {
		return nil
	}
	recs, err := read("cards")
	if err != nil {
		return err
	}
	graph := map[string][]string{}
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		var c struct {
			Deps []string `json:"deps"`
		}
		_ = json.Unmarshal(r.Data, &c)
		graph[r.ID] = c.Deps
	}
	for _, o := range ops {
		deps, alive := graph[o.ID]
		if o.Op != "patch" || !writesDeps(o) || !alive {
			continue
		}
		for _, d := range deps {
			if _, ok := graph[d]; !ok {
				return &live.RefusedError{IDs: []string{o.ID}, Reason: fmt.Sprintf("thẻ phụ thuộc %q không tồn tại", d)}
			}
		}
	}
	if id := live.CycleAt(graph); id != "" {
		return &live.RefusedError{IDs: []string{id}, Reason: "phụ thuộc tạo thành vòng lặp"}
	}
	return nil
}

func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// monthDay is the day of the month a monthly card due on t is meant for.
func (r Recur) monthDay(t time.Time) int {
	if r.Day == 0 && t.Day() == min(r.Anchor, daysIn(t.Year(), t.Month())) {
		return r.Anchor
	}
	return cmp.Or(r.Day, t.Day())
}

// NextDate is the occurrence after base (YYYY-MM-DD): daily and weekly add whole days; weekly with a weekday takes the
// first such weekday after base plus interval−1 weeks; monthly keeps Day (or Anchor, or base's day), clamped to the month's end.
func NextDate(base string, r Recur) (string, error) {
	t, err := time.Parse(DateLayout, base)
	if err != nil {
		return "", err
	}
	switch r.Every {
	case "daily":
		t = t.AddDate(0, 0, r.Interval)
	case "weekly":
		if r.Weekday == 0 {
			t = t.AddDate(0, 0, 7*r.Interval)
			break
		}
		t = t.AddDate(0, 0, 7*(r.Interval-1)+1)
		for int(t.Weekday()+6)%7+1 != r.Weekday {
			t = t.AddDate(0, 0, 1)
		}
	case "monthly":
		day := r.monthDay(t)
		first := time.Date(t.Year(), t.Month()+time.Month(r.Interval), 1, 0, 0, 0, 0, time.UTC)
		t = first.AddDate(0, 0, min(day, daysIn(first.Year(), first.Month()))-1)
	default:
		return "", fmt.Errorf("lặp lại %q không hợp lệ", r.Every)
	}
	return t.Format(DateLayout), nil
}

func shift(date string, days int) string {
	t, _ := time.Parse(DateLayout, date)
	return t.AddDate(0, 0, days).Format(DateLayout)
}

func dayDiff(a, b string) int {
	ta, _ := time.Parse(DateLayout, a)
	tb, _ := time.Parse(DateLayout, b)
	return int(tb.Sub(ta).Hours() / 24)
}

// RecurOps creates the next occurrence of every repeating card sitting in a done column, at the end of the first open
// column, and moves the repeat rule onto it, so running again on the result returns nothing. today (YYYY-MM-DD) anchors
// cards without dates. The next card keeps only the assignees canView accepts. No open column: nothing is created.
func RecurOps(recs []live.Record, newID func() string, today string, canView func(uid int64) bool) ([]live.Op, error) {
	b := Load(recs)
	open := slices.IndexFunc(b.columns, func(c Column) bool { return !c.IsDone() })
	if open < 0 {
		return nil, nil
	}
	col := b.columns[open].ID
	last := ""
	if cs := b.cards[col]; len(cs) > 0 {
		last = cs[len(cs)-1].At
	}
	var ops []live.Op
	for _, c := range b.columns {
		if !c.IsDone() {
			continue
		}
		for _, k := range b.cards[c.ID] {
			if k.Recur == nil {
				continue
			}
			next, err := nextCard(k, today)
			if err != nil {
				return nil, err
			}
			if next.At, err = sheet.KeyBetween(last, ""); err != nil {
				return nil, err
			}
			last, next.Column = next.At, col
			next.Assignees = slices.DeleteFunc(slices.Clone(k.Assignees), func(uid int64) bool { return !canView(uid) })
			data, err := doc.Marshal(next)
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: newID(), Data: data},
				live.Op{Op: "patch", Coll: "cards", ID: k.ID, Fields: map[string]json.RawMessage{"recur": json.RawMessage("null")}})
		}
	}
	return ops, nil
}

// anchored is the rule for the card after one due on from: it notes the day when a shorter month moved the date to its end.
func anchored(r Recur, from, moved string) (*Recur, error) {
	a, errA := time.Parse(DateLayout, from)
	b, errB := time.Parse(DateLayout, moved)
	if err := errors.Join(errA, errB); err != nil {
		return nil, err
	}
	day := r.monthDay(a)
	if r.Anchor = 0; r.Every == "monthly" && r.Day == 0 && b.Day() < day {
		r.Anchor = day
	}
	return &r, nil
}

func nextCard(k Card, today string) (Card, error) {
	next := k
	next.From, next.Deps = k.ID, nil
	next.Checklist = make([]Check, len(k.Checklist))
	for i, it := range k.Checklist {
		next.Checklist[i] = Check{T: it.T}
	}
	if len(next.Checklist) == 0 {
		next.Checklist = nil
	}
	anchor := cmp.Or(k.Due, k.Start)
	from := cmp.Or(anchor, today)
	moved, err := NextDate(from, *k.Recur)
	if err != nil {
		return next, err
	}
	if next.Recur, err = anchored(*k.Recur, from, moved); err != nil {
		return next, err
	}
	if anchor == "" {
		next.Due = moved
		return next, nil
	}
	days := dayDiff(anchor, moved)
	if k.Due != "" {
		next.Due = moved
	}
	if k.Start != "" {
		next.Start = shift(k.Start, days)
	}
	return next, nil
}

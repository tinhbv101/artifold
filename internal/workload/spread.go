package workload

import (
	"math"
	"strconv"
	"time"

	"teampages/internal/live/tasks"
)

// Hours counts hundredths of an hour, so shares of a card add up to it exactly.
type Hours int64

const hour = 100

func toHours(h float64) Hours { return Hours(math.Round(h * hour)) }

func (h Hours) String() string { return strconv.FormatFloat(h.Float(), 'f', -1, 64) }

func (h Hours) Float() float64 { return float64(h) / hour }

const (
	secondsPerDay = 24 * 60 * 60
	epochDay      = 719162 + 7*100
)

// dayOf numbers a YYYY-MM-DD date so that Mondays are the multiples of seven and every valid date is positive.
func dayOf(date string) (int64, bool) {
	t, err := time.Parse(tasks.DateLayout, date)
	return t.Unix()/secondsPerDay + epochDay, err == nil
}

func dateOf(day int64) string {
	return time.Unix((day-epochDay)*secondsPerDay, 0).UTC().Format(tasks.DateLayout)
}

func monday(day int64) int64 { return day - day%7 }

func workdaysBefore(day int64) int64 { return day/7*5 + min(day%7, 5) }

func share(total Hours, n, i int) Hours {
	return total*Hours(i+1)/Hours(n) - total*Hours(i)/Hours(n)
}

func (c Card) overdue(today int64) bool {
	due, ok := dayOf(c.Due)
	return ok && due < today
}

// in is the part of total that falls in the week starting on Monday week. An overdue card counts whole in today's
// week; a card without a working day in its range counts whole in the week it is due.
func (c Card) in(total Hours, week, today int64) Hours {
	due, ok := dayOf(c.Due)
	if !ok {
		return 0
	}
	whole := monday(due)
	if due < today {
		whole = monday(today)
	} else {
		start, ok := dayOf(c.Start)
		if !ok || start > due {
			start = due
		}
		first, end := workdaysBefore(start), workdaysBefore(due+1)
		if n := end - first; n > 0 {
			until := func(day int64) Hours {
				return total * Hours(min(max(workdaysBefore(day), first), end)-first) / Hours(n)
			}
			return until(week+7) - until(week)
		}
	}
	if whole == week {
		return total
	}
	return 0
}

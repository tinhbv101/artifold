package dailyreport

import (
	"fmt"
	"time"

	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// Weekdays lists the names of the days, Monday first.
func Weekdays() []string { return append([]string(nil), weekdays...) }

func daysOf(mask int) []string {
	out := []string{}
	for i, name := range weekdays {
		if mask&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func maskOf(names []string) (int, error) {
	mask := 0
	for _, name := range names {
		bit := 0
		for i, known := range weekdays {
			if name == known {
				bit = 1 << i
			}
		}
		if bit == 0 {
			mask = 0
			break
		}
		mask |= bit
	}
	if mask == 0 {
		return 0, i18n.Wrap(pages.ErrInvalid, "hãy chọn ít nhất một ngày trong tuần để hỏi")
	}
	return mask, nil
}

func clockText(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

func minuteOf(text string) (int, error) {
	at, err := time.Parse("15:04", text)
	if err != nil {
		return 0, i18n.Wrap(pages.ErrInvalid, "giờ hỏi phải viết dạng HH:MM, từ 00:00 đến 23:59")
	}
	return at.Hour()*60 + at.Minute(), nil
}

func (r Report) location() *time.Location {
	if loc, ok := teamevents.Zone(r.Zone); ok {
		return loc
	}
	return time.UTC
}

func (r Report) today(now time.Time) time.Time {
	y, m, d := now.In(r.location()).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (r Report) chosen(day time.Time) bool { return r.mask&(1<<((int(day.Weekday())+6)%7)) != 0 }

func (r Report) askAt(day time.Time) time.Time {
	return teamevents.Wall(day, time.Duration(r.Minute)*time.Minute, r.location())
}

func (r Report) endOf(day time.Time) time.Time {
	return teamevents.Wall(day.AddDate(0, 0, 1), 0, r.location())
}

func (r Report) nextAsk(now time.Time, todayIsDone bool) time.Time {
	day := r.today(now)
	if todayIsDone {
		day = day.AddDate(0, 0, 1)
	}
	for !r.chosen(day) {
		day = day.AddDate(0, 0, 1)
	}
	return r.askAt(day)
}

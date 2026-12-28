package goals

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

const (
	firstYear = 2000
	lastYear  = 2100
)

var quarterForm = regexp.MustCompile(`^(\d{4})-Q([1-4])$`)

func quarterOf(t time.Time) string {
	return fmt.Sprintf("%04d-Q%d", t.Year(), (int(t.Month())+2)/3)
}

func splitQuarter(q string) (year, n int, ok bool) {
	m := quarterForm.FindStringSubmatch(q)
	if m == nil {
		return 0, 0, false
	}
	year, _ = strconv.Atoi(m[1])
	n, _ = strconv.Atoi(m[2])
	return year, n, year >= firstYear && year <= lastYear
}

// Days are the first and the last day of a quarter written like 2027-Q1.
func Days(q string) (first, last string, ok bool) {
	year, n, ok := splitQuarter(q)
	if !ok {
		return "", "", false
	}
	from := time.Date(year, time.Month(3*n-2), 1, 0, 0, 0, 0, time.UTC)
	return from.Format(time.DateOnly), from.AddDate(0, 3, -1).Format(time.DateOnly), true
}

// Shift is the quarter n quarters after q.
func Shift(q string, n int) string {
	year, i, ok := splitQuarter(q)
	if !ok {
		return ""
	}
	return quarterOf(time.Date(year, time.Month(3*i-2+3*n), 1, 0, 0, 0, 0, time.UTC))
}

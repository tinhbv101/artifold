// Package timeoff keeps the days people are away and the holidays of the team. It never keeps a reason.
package timeoff

import (
	"math/bits"
	"time"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// Part tells which halves of a day are meant; the two halves add up to Whole.
type Part int

const (
	Morning   Part = 1
	Afternoon Part = 2
	Whole     Part = Morning | Afternoon
)

const noon = 12

var partNames = map[Part]string{Whole: "whole", Morning: "morning", Afternoon: "afternoon"}

func (p Part) String() string { return partNames[p] }

// ParsePart reads whole, morning or afternoon; empty is whole.
func ParsePart(s string) (Part, error) {
	if s == "" {
		return Whole, nil
	}
	for p, name := range partNames {
		if name == s {
			return p, nil
		}
	}
	return 0, badPart()
}

func badPart() error {
	return i18n.Wrap(pages.ErrInvalid, "phần của ngày phải là whole, morning hoặc afternoon")
}

// Days are the halves someone is away, by day as YYYY-MM-DD. A day that is missing is not away.
type Days map[string]Part

func (d Days) add(from, to string, part Part) {
	eachDay(from, to, func(day string, _ time.Time) { d[day] |= part })
}

func isWorkday(day time.Time) bool {
	return day.Weekday() != time.Saturday && day.Weekday() != time.Sunday
}

func eachDay(from, to string, do func(day string, at time.Time)) {
	first, errFrom := time.Parse(time.DateOnly, from)
	last, errTo := time.Parse(time.DateOnly, to)
	if errFrom != nil || errTo != nil {
		return
	}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		do(d.Format(time.DateOnly), d)
	}
}

// Halves counts the half days away from Monday to Friday between two days, both included.
func (d Days) Halves(from, to string) int {
	n := 0
	eachDay(from, to, func(day string, at time.Time) {
		if isWorkday(at) {
			n += bits.OnesCount(uint(d[day]))
		}
	})
	return n
}

// All reports whether every working day between two days, both included, is wholly away; without a working day between
// them it is every day.
func (d Days) All(from, to string) bool {
	work, free, days := true, true, 0
	eachDay(from, to, func(day string, at time.Time) {
		switch {
		case isWorkday(at):
			days++
			work = work && d[day] == Whole
		default:
			free = free && d[day] == Whole
		}
	})
	if days > 0 {
		return work
	}
	return free && from <= to
}

func halvesOf(start, end time.Time, loc *time.Location) Days {
	if !end.After(start) {
		end = start.Add(1)
	}
	out := Days{}
	for y, m, d := start.In(loc).Date(); ; d++ {
		from := time.Date(y, m, d, 0, 0, 0, 0, loc)
		if !from.Before(end) {
			return out
		}
		half, to := time.Date(y, m, d, noon, 0, 0, 0, loc), time.Date(y, m, d+1, 0, 0, 0, 0, loc)
		var p Part
		if start.Before(half) {
			p |= Morning
		}
		if end.After(half) && start.Before(to) {
			p |= Afternoon
		}
		out[from.Format(time.DateOnly)] = p
	}
}

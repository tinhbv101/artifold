package teamevents

import "time"

// Wall is the instant when clocks in loc show clock on day. A time that is left out when the clocks go forward falls after
// the gap, one that comes twice is the first.
func Wall(day time.Time, clock time.Duration, loc *time.Location) time.Time {
	return wall(day, clock, loc)
}

// CleanText trims text and reports whether it is at most that many characters without hidden ones; without lines it becomes
// a single line.
func CleanText(s string, most int, lines bool) (string, bool) { return cleanText(s, most, lines) }

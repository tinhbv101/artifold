package calfeed

import (
	"strings"
	"time"
	"unicode/utf8"
)

const maxOctets = 75

// Item is one event: all day on Date, YYYY-MM-DD, or without a Date from Start to End, which are midnights UTC when AllDay.
type Item struct {
	UID, Date, Summary, Description, URL string
	Location                             string
	Start, End                           time.Time
	AllDay                               bool
}

const (
	icsDay  = "20060102"
	icsTime = "20060102T150405Z"
)

func (it Item) span() (from, to string, ok bool) {
	if it.Date != "" {
		day, err := time.Parse(time.DateOnly, it.Date)
		it.Start, it.End, it.AllDay, ok = day, day.AddDate(0, 0, 1), true, err == nil
	} else {
		ok = !it.Start.IsZero()
	}
	if it.AllDay {
		return "DTSTART;VALUE=DATE:" + it.Start.Format(icsDay), "DTEND;VALUE=DATE:" + it.End.Format(icsDay), ok
	}
	return "DTSTART:" + it.Start.UTC().Format(icsTime), "DTEND:" + it.End.UTC().Format(icsTime), ok
}

var escaper = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)

func escape(s string) string { return escaper.Replace(s) }

// fold ends a content line with CRLF, splitting it into lines of at most 75 octets without cutting a UTF-8 sequence.
func fold(line string) string {
	var b strings.Builder
	limit := maxOctets
	for len(line) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
		limit = maxOctets - 1
	}
	b.WriteString(line)
	b.WriteString("\r\n")
	return b.String()
}

// Render writes an RFC 5545 calendar; note may describe it, and stamp becomes every event's DTSTAMP in UTC.
func Render(name, note string, stamp time.Time, items []Item) []byte {
	var b strings.Builder
	head := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Artifold//Lich viec//VI", "CALSCALE:GREGORIAN", "METHOD:PUBLISH", "X-WR-CALNAME:" + escape(name)}
	if note != "" {
		head = append(head, "X-WR-CALDESC:"+escape(note))
	}
	for _, l := range head {
		b.WriteString(fold(l))
	}
	dtstamp := stamp.UTC().Format(icsTime)
	for _, it := range items {
		from, to, ok := it.span()
		if !ok {
			continue
		}
		lines := []string{"BEGIN:VEVENT", "UID:" + escape(it.UID), "DTSTAMP:" + dtstamp,
			from, to, "SUMMARY:" + escape(it.Summary)}
		if it.Location != "" {
			lines = append(lines, "LOCATION:"+escape(it.Location))
		}
		if it.Description != "" {
			lines = append(lines, "DESCRIPTION:"+escape(it.Description))
		}
		if it.URL != "" {
			lines = append(lines, "URL:"+it.URL)
		}
		for _, l := range append(lines, "END:VEVENT") {
			b.WriteString(fold(l))
		}
	}
	b.WriteString(fold("END:VCALENDAR"))
	return []byte(b.String())
}

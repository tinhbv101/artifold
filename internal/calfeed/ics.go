package calfeed

import (
	"strings"
	"time"
	"unicode/utf8"
)

const maxOctets = 75

// Item is one all-day event; Date is YYYY-MM-DD.
type Item struct {
	UID, Date, Summary, Description, URL string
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

// Render writes an RFC 5545 calendar of all-day events; stamp becomes every event's DTSTAMP in UTC.
func Render(name string, stamp time.Time, items []Item) []byte {
	var b strings.Builder
	for _, l := range []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Artifold//Lich viec//VI", "CALSCALE:GREGORIAN", "METHOD:PUBLISH", "X-WR-CALNAME:" + escape(name)} {
		b.WriteString(fold(l))
	}
	dtstamp := stamp.UTC().Format("20060102T150405Z")
	for _, it := range items {
		day, err := time.Parse(time.DateOnly, it.Date)
		if err != nil {
			continue
		}
		lines := []string{"BEGIN:VEVENT", "UID:" + escape(it.UID), "DTSTAMP:" + dtstamp,
			"DTSTART;VALUE=DATE:" + day.Format("20060102"), "DTEND;VALUE=DATE:" + day.AddDate(0, 0, 1).Format("20060102"),
			"SUMMARY:" + escape(it.Summary)}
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

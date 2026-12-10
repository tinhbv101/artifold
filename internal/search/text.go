// Package search keeps a full-text index of page titles and text.
package search

import (
	"bufio"
	"bytes"
	"html"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Tags whose content is never visible body text; the page title is indexed separately.
var rawTags = map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "title": true}

// HTMLText returns the visible text of an HTML document, at most max bytes; a read error ends the text early.
func HTMLText(r io.Reader, max int) string {
	br := bufio.NewReaderSize(r, 32<<10)
	var out strings.Builder
	var run []byte
	full := false
	// flush writes run[:n] and keeps the rest for the next flush.
	flush := func(n int) {
		full = full || appendText(&out, html.UnescapeString(string(run[:n])), max)
		run = run[:copy(run, run[n:])]
	}
	for !full {
		c, err := br.ReadByte()
		if err != nil {
			break
		}
		if c != '<' || !startsTag(br) {
			run = append(run, c)
			// Flushing at whitespace never splits an entity; the hard cap bounds memory on whitespace-free input.
			if isSpace(c) && len(run) >= 4<<10 {
				flush(len(run))
			} else if len(run) >= 64<<10 {
				flush(runeCut(run))
			}
			continue
		}
		flush(len(run))
		full = full || appendText(&out, " ", max)
		if name := skipTag(br); rawTags[name] {
			skipUntilClose(br, name)
		}
	}
	flush(len(run))
	return strings.TrimSpace(out.String())
}

// runeCut returns the length of b without a trailing incomplete rune.
func runeCut(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) || i == 0 {
				return len(b)
			}
			return i
		}
	}
	return len(b)
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// startsTag reports whether the byte after '<' opens a tag, end tag, comment or declaration.
func startsTag(br *bufio.Reader) bool {
	b, err := br.Peek(1)
	if err != nil {
		return false
	}
	c := b[0]
	return c == '/' || c == '!' || c == '?' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// skipTag consumes a tag after '<' and returns its lower-case name, empty for end tags and comments.
func skipTag(br *bufio.Reader) string {
	if b, _ := br.Peek(3); string(b) == "!--" {
		br.Discard(3)
		// "<!-->" and "<!--->" are empty comments.
		if b, _ := br.Peek(2); len(b) > 0 && b[0] == '>' {
			br.Discard(1)
		} else if string(b) == "->" {
			br.Discard(2)
		} else {
			skipPast(br, "-->")
		}
		return ""
	}
	var name []byte
	end := false
	for {
		c, err := br.ReadByte()
		if err != nil {
			return ""
		}
		if c == '/' && len(name) == 0 {
			end = true
			continue
		}
		if c == '>' || isSpace(c) || c == '/' {
			br.UnreadByte()
			break
		}
		if len(name) < 16 {
			name = append(name, c)
		}
	}
	var quote, last byte
	for {
		c, err := br.ReadByte()
		if err != nil {
			return ""
		}
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case (c == '"' || c == '\'') && last == '=':
			// Only a value right after "=" is quoted; O'Reilly in an unquoted value is plain text.
			quote = c
		case c == '>':
			if end {
				return ""
			}
			return string(bytes.ToLower(name))
		}
		if !isSpace(c) {
			last = c
		}
	}
}

// skipUntilClose consumes raw text up to and including </name...>; a quoted "</" alone does not end it.
func skipUntilClose(br *bufio.Reader, name string) {
	want := "/" + name
	for {
		c, err := br.ReadByte()
		if err != nil {
			return
		}
		if c != '<' {
			continue
		}
		// Browsers need a tag-name terminator, so "</scriptx" does not close a script.
		b, _ := br.Peek(len(want) + 1)
		if len(b) >= len(want) && strings.EqualFold(string(b[:len(want)]), want) &&
			(len(b) == len(want) || b[len(want)] == '>' || b[len(want)] == '/' || isSpace(b[len(want)])) {
			br.Discard(len(want))
			skipPast(br, ">")
			return
		}
	}
}

// skipPast consumes bytes through the first occurrence of end.
func skipPast(br *bufio.Reader, end string) {
	matched := 0
	for matched < len(end) {
		c, err := br.ReadByte()
		if err != nil {
			return
		}
		switch {
		case c == end[matched]:
			matched++
		case end == "-->" && matched == 2 && c == '-':
			// "--->" still ends the comment.
		case c == end[0]:
			matched = 1
		default:
			matched = 0
		}
	}
}

// appendText writes s with runs of whitespace and control characters collapsed to one space; it reports when out is full.
func appendText(out *strings.Builder, s string, max int) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			r = ' '
			if out.Len() == 0 || strings.HasSuffix(out.String(), " ") {
				continue
			}
		}
		if out.Len()+utf8.RuneLen(r) > max {
			return true
		}
		out.WriteRune(r)
	}
	return false
}

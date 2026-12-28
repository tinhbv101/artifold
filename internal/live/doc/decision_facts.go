package doc

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	blankChars = `\s\p{Z}\x0B\x{85}\x{200B}-\x{200D}\x{2060}\x{FEFF}`
	markChars  = "*_~+#>-"
	cutChars   = `,;，；、`
	stopChars  = `@()（）` + cutChars

	maxFactGroups = 100
)

var (
	leadRe    = regexp.MustCompile(`^[` + blankChars + `*_~+#>\-]*`)
	oneFactRe = regexp.MustCompile(`(?i)^(?:@+[^` + blankChars + stopChars + `][^()（）]*|[^` + blankChars + stopChars + `\\*_~+#>\-][^` + blankChars + stopChars + `]*@[^` + blankChars + stopChars +
		`]+|\d{4}-\d\d-\d\d|proposed|decided|replaced(?: by [^` + blankChars + `]+)?)$`)

	nameRe     = regexp.MustCompile(`^(?:@+[^\s@].*|[^\s@]+@[^\s@]+)$`)
	someoneRe  = regexp.MustCompile(`[^\s@(),;（），；、]+@[^\s@(),;（），；、]+|@+[^\s@].*`)
	factCutRe  = regexp.MustCompile(`[` + cutChars + `]`)
	proposedRe = regexp.MustCompile(`(?i)\bproposed\b`)
)

func isBlankChar(r rune) bool {
	return unicode.IsSpace(r) || unicode.Is(unicode.Z, r) || r >= 0x200B && r <= 0x200D || r == 0x2060 || r == 0xFEFF
}

type factsLine struct {
	block       Block
	names, rest []string
	read        bool
}

func parseFacts(b Block, inner string, people People) factsLine {
	f := factsLine{block: b}
	for _, part := range factCutRe.Split(inner, -1) {
		part = strings.TrimFunc(part, isBlankChar)
		if _, isLink := linkFact(part); !isLink && people.Find(part) == 0 {
			part = strings.TrimFunc(strings.Trim(part, "*_~`<>"), isBlankChar)
		}
		if part == "" {
			continue
		}
		newer, isLink := linkFact(part)
		status := strings.ToLower(part)
		switch {
		case isLink && f.block.Newer == "":
			f.block.Newer = newer
		case nameRe.MatchString(part):
			if id := people.Find(part); id != 0 && f.block.Who == 0 {
				f.block.Who = id
			} else {
				f.names = append(f.names, strings.TrimLeft(part, "@"))
			}
		case f.block.Due == "" && validDay(part):
			f.block.Due = part
		case f.block.Status == "" && styleFields["status"].MatchString(status):
			f.block.Status = status
		default:
			f.rest = append(f.rest, part)
			f.read = f.read || someoneRe.MatchString(part)
			continue
		}
		f.read = true
	}
	if f.block.Status == "" && slices.ContainsFunc(slices.Concat(f.names, f.rest), proposedRe.MatchString) {
		f.block.Status, f.read = Proposed, true
	}
	return f
}

func linkFact(part string) (newer string, ok bool) {
	link, ok := strings.CutPrefix(part, replacedBy)
	if !ok {
		return "", false
	}
	return ParseNewer(link)
}

func (f factsLine) whole() bool { return f.read && len(f.names)+len(f.rest) == 0 }

func (f *factsLine) dropNames() {
	var words []string
	for _, part := range f.rest {
		for _, name := range someoneRe.FindAllString(part, -1) {
			f.names = append(f.names, strings.TrimLeft(name, "@"))
		}
		if part = strings.TrimFunc(someoneRe.ReplaceAllString(part, ""), isBlankChar); part != "" {
			words = append(words, part)
		}
	}
	f.rest = words
}

func closingBracket(line string) int {
	depth := 0
	for i, r := range line {
		switch r {
		case '(', '（':
			depth++
		case ')', '）':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

func cutBracket(s string) (before string, ok bool) {
	if before, ok = strings.CutSuffix(s, ")"); ok {
		return before, true
	}
	return strings.CutSuffix(s, "）")
}

// nextFacts reads the facts body starts with, if any, and says how much of body they take. Facts without a bracket count only when all of them are facts.
func nextFacts(b Block, body string, people People, first bool) (f factsLine, size int, before, after string) {
	line, _, _ := strings.Cut(body, "\n")
	open := ""
	if strings.HasPrefix(line, "(") || strings.HasPrefix(line, "（") {
		_, width := utf8.DecodeRuneInString(line)
		open = line[:width]
	}
	if open == "" {
		inner, closed, ok := bareFacts(line)
		if !ok {
			return f, 0, "", ""
		}
		f = parseFacts(b, inner, people)
		newFacts := f.block.Due != b.Due || f.block.Status != b.Status || f.block.Newer != b.Newer
		phrase := slices.ContainsFunc(f.names, func(n string) bool { return strings.ContainsFunc(n, isBlankChar) })
		if !f.read || !closed && (len(f.rest) > 0 || phrase && !newFacts) {
			return f, 0, "", ""
		}
		return f, len(line), "", ""
	}
	if inner, closed := cutBracket(strings.TrimRightFunc(line[len(open):], isBlankChar)); first && closed {
		if f = parseFacts(b, inner, people); f.whole() {
			return f, len(line), "(", ")"
		}
	}
	end := closingBracket(line)
	if end < 0 {
		return parseFacts(b, line[len(open):], people), len(line), "(", ""
	}
	_, width := utf8.DecodeRuneInString(line[end:])
	return parseFacts(b, line[len(open):end], people), end + width, "(", ")"
}

// afterFacts is what follows facts that were taken away: without the marks around them and without the rest of their line when it is blank.
func afterFacts(lead, taken, rest string) string {
	rest = strings.TrimLeft(rest, ")）")
	marks := lead[len(strings.TrimRight(lead, "*_~")):]
	if after, closed := strings.CutPrefix(rest, marks); closed {
		rest, marks = after, ""
	} else if strings.Contains(taken, marks) {
		marks = ""
	}
	inLine := strings.TrimLeftFunc(rest, func(r rune) bool { return r != '\n' && isBlankChar(r) })
	if below, ok := strings.CutPrefix(inLine, "\n"); ok || inLine == "" {
		return marks + below
	}
	return marks + inLine
}

// readFacts takes the facts from the start of a decision's words and returns the words that are left. It reads any form a person may write:
// several brackets or lines, blank lines before them, a bracket missing, styles around them. A backslash before them says that they are words.
func readFacts(b *Block, text string, people People, notes *Notes) string {
	got, kept, rest := *b, "", text
	var names []string
	read, unread := false, false
	for range maxFactGroups {
		lead := leadRe.FindString(rest)
		body := rest[len(lead):]
		if words, ok := strings.CutPrefix(body, `\`); ok {
			if words != "" && strings.IndexByte(punct, words[0]) < 0 && factsLike(words) {
				rest = lead + words
			}
			break
		}
		f, size, open, end := nextFacts(got, body, people, !read && kept == "")
		if size == 0 {
			break
		}
		unread = unread || len(f.rest) > 0
		if !f.read {
			kept += lead + body[:size]
			rest = body[size:]
			continue
		}
		read, got = true, f.block
		f.dropNames()
		names = append(names, f.names...)
		if len(f.rest) > 0 {
			if kept != "" {
				kept += lead
			}
			kept += open + strings.Join(f.rest, ", ") + end
		}
		if rest = body[size:]; kept == "" {
			rest = afterFacts(lead, body[:size], rest)
		}
	}
	if unread && got.Status == "" {
		got.Status = Proposed
	}
	*b, notes.Names = got, append(notes.Names, names...)
	return kept + rest
}

// bareFacts reports whether a line may be facts without an opening bracket: all of it, or the first part when it ends with a closing bracket.
func bareFacts(line string) (inner string, closed, ok bool) {
	inner, closed = cutBracket(strings.TrimRightFunc(line, func(r rune) bool { return isBlankChar(r) || strings.ContainsRune(markChars, r) }))
	parts := factCutRe.Split(inner, -1)
	if closed {
		parts = parts[:1]
	}
	return inner, closed, !slices.ContainsFunc(parts, func(p string) bool { return !oneFactRe.MatchString(strings.TrimFunc(p, isBlankChar)) })
}

func factsLike(words string) bool {
	if strings.HasPrefix(words, "(") || strings.HasPrefix(words, "（") {
		return true
	}
	line, _, _ := strings.Cut(words, "\n")
	_, _, ok := bareFacts(line)
	return ok
}

func escapeFacts(text string) string {
	if lead := leadRe.FindString(text); factsLike(text[len(lead):]) {
		return lead + `\` + text[len(lead):]
	}
	return text
}

package doc

import (
	"fmt"
	"regexp"
	"strings"

	"teampages/internal/live"
)

var (
	headingRe  = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	checkRe    = regexp.MustCompile(`^[-*+] \[([ xX])\] ?(.*)$`)
	bulletRe   = regexp.MustCompile(`^[-*+](?:\s+(.*))?$`)
	numberRe   = regexp.MustCompile(`^\d{1,9}[.)] (.*)$`)
	dividerRe  = regexp.MustCompile(`^(-{3,}|\*{3,}|_{3,})$`)
	imageRe    = regexp.MustCompile(`^!\[(.*)\]\((\S+)\)$`)
	tableSepRe = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
	numStartRe = regexp.MustCompile(`^(\d+)([.)])`)
	calloutRe  = regexp.MustCompile(`^\[!([A-Za-z]+)\]$`)
	foldRe     = regexp.MustCompile(`^(?:(.*)\s)?<!-- fold:(open|closed) -->$`)
	notFoldRe  = regexp.MustCompile(`<!-- fold:(open|closed) -->[\s\p{Z}\x{85}]*$`)
	backticks  = regexp.MustCompile("`+")
	calloutOf  = map[string]string{"note": "NOTE", "tip": "TIP", "warning": "WARNING", "danger": "CAUTION", DecisionTone: "DECISION"}
	toneOf     = map[string]string{"NOTE": "note", "IMPORTANT": "note", "TIP": "tip", "WARNING": "warning", "CAUTION": "danger", "DANGER": "danger", "DECISION": DecisionTone}
	decisionRe = regexp.MustCompile(`(?is)^\s*\[!DECISION\][^\S\n]+(\S.*)$`)
	listTypes  = map[string]bool{"bullet": true, "number": true, "check": true}
)

const punct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// ToMarkdown writes blocks as Markdown; people are who a task may name, a person not among them is written by id.
func ToMarkdown(blocks []Block, people ...Person) string {
	var b strings.Builder
	n := 0
	for i, blk := range blocks {
		prev := ""
		if i > 0 {
			prev = blocks[i-1].Type
			if prev == blk.Type && listTypes[prev] {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
			}
		}
		if n = n + 1; prev != "number" {
			n = 1
		}
		b.WriteString(blockMarkdown(blk, n, people))
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	return b.String()
}

func blockMarkdown(b Block, n int, people People) string {
	if b.Poll != nil {
		return pollMarkdown(b.Poll)
	}
	text := Inline(b.Runs)
	switch b.Type {
	case "heading":
		text = notFoldRe.ReplaceAllString(text, `\$0`)
		if b.Fold != "" {
			text = strings.TrimLeft(strings.ReplaceAll(text, "\n", " ")+" <!-- fold:"+b.Fold+" -->", " ")
		}
		return strings.Repeat("#", max(1, min(b.Level, 3))) + " " + text
	case "bullet":
		return "- " + text
	case "number":
		return fmt.Sprintf("%d. %s", n, text)
	case "check":
		text = checkText(b, text, people)
		if b.Checked == 1 {
			return "- [x] " + text
		}
		return "- [ ] " + text
	case "quote":
		if name := calloutOf[b.Tone]; name != "" {
			if b.Tone == DecisionTone {
				text = decisionText(b, text, people)
			}
			if text != "" {
				text = "\n" + text
			}
			text = "[!" + name + "]" + text
		}
		return "> " + strings.ReplaceAll(text, "\n", "\n> ")
	case "code":
		code, fence := PlainText(BaseRuns(b.Runs)), "```"
		for _, run := range backticks.FindAllString(code, -1) {
			if len(run) >= len(fence) {
				fence = run + "`"
			}
		}
		return fence + b.Lang + "\n" + code + "\n" + fence
	case "table":
		return tableMarkdown(b.Rows)
	case "image":
		return "![" + escapeText(b.Alt) + "](" + b.Src + ")"
	case "divider":
		return "---"
	case "embed":
		if b.Block != "" {
			return "[Khối dùng chung](/a/" + b.Page + "#block=" + b.Block + ")"
		}
		return "[Trang nhúng](/a/" + b.Page + ")"
	case "toc":
		return tocMarker
	}
	if strings.ContainsAny(text[:min(1, len(text))], "#>-+|") {
		return `\` + text
	}
	return numStartRe.ReplaceAllString(text, `$1\$2`)
}

func tableMarkdown(rows [][][]Run) string {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	line := func(cells []string) string { return "| " + strings.Join(cells, " | ") + " |" }
	var out []string
	for i, r := range rows {
		cells := make([]string, cols)
		for j := range cells {
			if j < len(r) {
				cells[j] = strings.NewReplacer("|", `\|`, "\n", " ").Replace(Inline(r[j]))
			}
		}
		out = append(out, line(cells))
		if i == 0 {
			out = append(out, line(slicesRepeat("---", cols)))
		}
	}
	return strings.Join(out, "\n")
}

func slicesRepeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func escapeText(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`).Replace(s)
}

func codeSpan(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

func Inline(runs []Run) string {
	var out strings.Builder
	bold, ital := false, false
	for _, r := range BaseRuns(runs) {
		if r.T == "" {
			continue
		}
		rb, ri := r.B == 1, r.I == 1
		if ital && !ri {
			out.WriteString("*")
			ital = false
		}
		if bold && !rb {
			out.WriteString("**")
			bold = false
		}
		if rb && !bold {
			out.WriteString("**")
			bold = true
		}
		if ri && !ital {
			out.WriteString("*")
			ital = true
		}
		body := escapeText(r.T)
		if r.C == 1 {
			body = codeSpan(r.T)
		}
		if r.A != "" {
			body = "[" + body + "](" + r.A + ")"
		}
		out.WriteString(body)
	}
	if ital {
		out.WriteString("*")
	}
	if bold {
		out.WriteString("**")
	}
	return out.String()
}

// FromMarkdown reads Markdown in which a check line is only text, for pages that have no tasks in their text.
func FromMarkdown(md string) []Block { return parseMarkdown(md, nil) }

// FromMarkdownFor is FromMarkdown that also reads "(@name, 2026-12-31)" at the end of a check line, polls and decisions, naming only people.
func FromMarkdownFor(md string, people People) []Block {
	blocks, _ := ReadMarkdown(md, people)
	return blocks
}

// ReadMarkdown is FromMarkdownFor that also tells which names in the facts of decisions it could not record.
func ReadMarkdown(md string, people People) ([]Block, Notes) {
	var notes Notes
	blocks := parseMarkdown(md, func(b *Block, text string) string {
		if b.Type == "quote" {
			return readFacts(b, text, people, &notes)
		}
		return readTask(b, text, people)
	})
	return blocks, notes
}

// ReadNewPage reads the Markdown of a page whose blocks get new ids and that knows no people yet: links to a block of the same page are
// dropped and counted, names of decisions and tasks are dropped and listed.
func ReadNewPage(md string) ([]Block, Notes) {
	var notes Notes
	blocks := parseMarkdown(md, func(b *Block, text string) string {
		if b.Type == "quote" {
			return readFacts(b, text, nil, &notes)
		}
		return newTask(b, text, &notes)
	})
	dropOwnLinks(blocks, &notes)
	return blocks, notes
}

func parseMarkdown(md string, task func(b *Block, text string) string) []Block {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(md, "\r\n", "\n"), "\n"), "\n")
	out := []Block{}
	for i := 0; i < len(lines); {
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		if b, next, ok := parseBlock(lines, i, task); ok {
			out = append(out, b)
			i = next
			continue
		}
		var para []string
		for ; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			if _, _, ok := parseBlock(lines, i, nil); ok && len(para) > 0 {
				break
			}
			para = append(para, strings.TrimSpace(lines[i]))
		}
		out = append(out, Block{Type: "paragraph", Runs: ParseInline(strings.Join(para, "\n"))})
	}
	return out
}

func parseBlock(lines []string, i int, task func(b *Block, text string) string) (Block, int, bool) {
	t := strings.TrimSpace(lines[i])
	switch {
	case strings.HasPrefix(t, "```"):
		j, fence := i+1, backticks.FindString(t)
		for j < len(lines) && !closesFence(strings.TrimSpace(lines[j]), fence) {
			j++
		}
		code := strings.Join(lines[i+1:min(j, len(lines))], "\n")
		b := Block{Type: "code", Lang: fenceLang(t)}
		if code != "" {
			b.Runs = []Run{{T: code}}
		}
		return b, j + 1, true
	case dividerRe.MatchString(t):
		return Block{Type: "divider"}, i + 1, true
	case t == tocMarker:
		return Block{Type: "toc"}, i + 1, true
	}
	if m := headingRe.FindStringSubmatch(t); m != nil {
		b := Block{Type: "heading", Level: min(len(m[1]), 3)}
		if f := foldRe.FindStringSubmatch(m[2]); f != nil {
			m[2], b.Fold = f[1], f[2]
		}
		b.Runs = ParseInline(m[2])
		return b, i + 1, true
	}
	if m := checkRe.FindStringSubmatch(t); m != nil {
		b := Block{Type: "check"}
		if m[1] != " " {
			b.Checked = 1
		}
		if task != nil {
			m[2] = task(&b, m[2])
		}
		b.Runs = ParseInline(m[2])
		return b, i + 1, true
	}
	if m := bulletRe.FindStringSubmatch(t); m != nil {
		return Block{Type: "bullet", Runs: ParseInline(m[1])}, i + 1, true
	}
	if m := numberRe.FindStringSubmatch(t); m != nil {
		return Block{Type: "number", Runs: ParseInline(m[1])}, i + 1, true
	}
	if strings.HasPrefix(t, ">") {
		var q []string
		j := i
		for ; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), ">"); j++ {
			l := strings.TrimPrefix(strings.TrimSpace(lines[j]), ">")
			q = append(q, strings.TrimPrefix(l, " "))
		}
		b := Block{Type: "quote"}
		if task != nil {
			if b.Poll = readPoll(q); b.Poll != nil {
				b.Runs = b.Poll.Runs()
				return b, j, true
			}
		}
		if m := calloutRe.FindStringSubmatch(strings.TrimSpace(q[0])); m != nil {
			if tone := toneOf[strings.ToUpper(m[1])]; tone != "" && (tone != DecisionTone || task != nil) {
				b.Tone, q = tone, q[1:]
			}
		}
		text := strings.Join(q, "\n")
		if m := decisionRe.FindStringSubmatch(text); m != nil && task != nil {
			b.Tone, text = DecisionTone, m[1]
		}
		if b.Tone == DecisionTone {
			text = task(&b, text)
		}
		b.Runs = ParseInline(text)
		return b, j, true
	}
	if strings.HasPrefix(t, "|") && i+1 < len(lines) && tableSepRe.MatchString(strings.TrimSpace(lines[i+1])) {
		rows := [][][]Run{tableCells(t)}
		j := i + 2
		for ; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "|"); j++ {
			rows = append(rows, tableCells(strings.TrimSpace(lines[j])))
		}
		return Block{Type: "table", Rows: rows}, j, true
	}
	if m := imageRe.FindStringSubmatch(t); m != nil && live.ValidImageSrc(m[2]) {
		return Block{Type: "image", Src: m[2], Alt: PlainText(ParseInline(m[1]))}, i + 1, true
	}
	return Block{}, i, false
}

func closesFence(line, fence string) bool {
	return len(line) >= len(fence) && strings.Trim(line, "`") == ""
}

func fenceLang(fence string) string {
	info := strings.Fields(strings.TrimLeft(fence, "`"))
	if len(info) == 0 {
		return ""
	}
	if lang := strings.ToLower(info[0]); styleFields["lang"].MatchString(lang) {
		return lang
	}
	return ""
}

func tableCells(line string) [][]Run {
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = strings.TrimSuffix(line, "|")
	}
	var cells [][]Run
	start := 0
	for k := 0; k <= len(line); k++ {
		switch {
		case k < len(line) && line[k] == '\\':
			k++
		case k == len(line) || line[k] == '|':
			cells = append(cells, ParseInline(strings.TrimSpace(line[start:k])))
			start = k + 1
		}
	}
	return cells
}

type inlineParser struct {
	bold, ital bool
	runs       []Run
}

func ParseInline(s string) []Run {
	p := &inlineParser{}
	p.parse(s, "")
	return Normalize(p.runs)
}

func (p *inlineParser) add(t string, code bool, href string) {
	if t == "" {
		return
	}
	r := Run{T: t, A: href}
	if p.bold {
		r.B = 1
	}
	if p.ital {
		r.I = 1
	}
	if code {
		r.C = 1
	}
	p.runs = append(p.runs, r)
}

func (p *inlineParser) parse(s, href string) {
	var buf strings.Builder
	flush := func() {
		p.add(buf.String(), false, href)
		buf.Reset()
	}
	for k := 0; k < len(s); {
		c := s[k]
		switch {
		case c == '\\' && k+1 < len(s) && strings.IndexByte(punct, s[k+1]) >= 0:
			buf.WriteByte(s[k+1])
			k += 2
		case c == '`':
			n := 1
			for k+n < len(s) && s[k+n] == '`' {
				n++
			}
			end := closingTicks(s, k+n, n)
			if end < 0 {
				buf.WriteString(s[k : k+n])
				k += n
				continue
			}
			flush()
			code := s[k+n : end]
			if n > 1 && len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' {
				code = code[1 : len(code)-1]
			}
			p.add(code, true, href)
			k = end + n
		case c == '*':
			flush()
			if k+1 < len(s) && s[k+1] == '*' {
				p.bold = !p.bold
				k += 2
			} else {
				p.ital = !p.ital
				k++
			}
		case c == '[' && href == "":
			text, link, end, ok := linkAt(s, k)
			if !ok {
				buf.WriteByte(c)
				k++
				continue
			}
			flush()
			if !ValidHref(link) {
				link = ""
			}
			p.parse(text, link)
			k = end
		default:
			buf.WriteByte(c)
			k++
		}
	}
	flush()
}

func closingTicks(s string, from, n int) int {
	for k := from; k < len(s); {
		if s[k] != '`' {
			k++
			continue
		}
		m := 0
		for k+m < len(s) && s[k+m] == '`' {
			m++
		}
		if m == n {
			return k
		}
		k += m
	}
	return -1
}

func linkAt(s string, k int) (text, href string, end int, ok bool) {
	depth := 0
	for j := k; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			if depth--; depth > 0 {
				continue
			}
			if j+1 >= len(s) || s[j+1] != '(' {
				return "", "", 0, false
			}
			close := closingParen(s, j+2)
			if close < 0 {
				return "", "", 0, false
			}
			return s[k+1 : j], strings.TrimSpace(s[j+2 : close]), close + 1, true
		}
	}
	return "", "", 0, false
}

func closingParen(s string, from int) int {
	depth := 0
	for k := from; k < len(s); k++ {
		switch s[k] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return k
			}
			depth--
		}
	}
	return -1
}

func Normalize(runs []Run) []Run {
	var out []Run
	for _, r := range runs {
		if r.T == "" {
			continue
		}
		if n := len(out); n > 0 {
			last := out[n-1]
			if sameFormat(last, r) {
				out[n-1].T += r.T
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

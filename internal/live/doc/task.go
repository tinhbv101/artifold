package doc

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
)

const maxUserID = 1<<53 - 1

// Person is someone a task may name; ToMarkdown writes them as a token that FromMarkdownFor reads back.
type Person struct {
	ID          int64
	Name, Email string
}

type People []Person

// PeopleOf is viewers as tasks name them to reader; a guest learns no e-mail, so tasks name people by id to them.
func PeopleOf(viewers []auth.User, reader auth.User) People {
	out := make(People, len(viewers))
	for i, v := range viewers {
		out[i] = Person{ID: v.ID, Name: v.Name, Email: auth.NormalizeEmail(v.Email)}
		if reader.External {
			out[i].Email = ""
		}
	}
	return out
}

var (
	taskRe    = regexp.MustCompile(`^(?:(.*)\s)?\(@([^(),]*)(?:, (\d{4}-\d{2}-\d{2}))?\)$`)
	notTaskRe = regexp.MustCompile(`\(@[^()]*\)[\s\p{Z}\x{85}]*$`)
)

func validWho(raw json.RawMessage) bool {
	var id int64
	return json.Unmarshal(raw, &id) == nil && id > 0 && id <= maxUserID
}

func validDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func local(email string) string {
	name, _, _ := strings.Cut(email, "@")
	return name
}

func (p People) only(match func(Person) bool) int64 {
	var id int64
	for _, x := range p {
		if match(x) {
			if id != 0 {
				return 0
			}
			id = x.ID
		}
	}
	return id
}

// Has reports whether id is one of the people.
func (p People) Has(id int64) bool {
	return slices.ContainsFunc(p, func(x Person) bool { return x.ID == id })
}

// Ref is how a tool names the person id: their e-mail, or "~id" to a guest; "" when they are not among the people.
func (p People) Ref(id int64) string {
	for _, x := range p {
		if x.ID == id {
			return cmp.Or(x.Email, "~"+strconv.FormatInt(id, 10))
		}
	}
	return ""
}

// With adds the people whom blocks already name and who are no longer among p, so "~id" still means them.
func (p People) With(blocks []Block) People {
	out := slices.Clone(p)
	for _, b := range blocks {
		if b.Who != 0 && !out.Has(b.Who) {
			out = append(out, Person{ID: b.Who})
		}
	}
	return out
}

// Find returns the one person ref means: "~id", else an e-mail, the part before its @, or a full name; 0 when nobody or several fit.
func (p People) Find(ref string) int64 {
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "@")
	if n, ok := strings.CutPrefix(ref, "~"); ok {
		id, _ := strconv.ParseInt(n, 10, 64)
		return p.only(func(x Person) bool { return x.ID == id })
	}
	if ref == "" {
		return 0
	}
	for _, of := range []func(Person) string{
		func(x Person) string { return x.Email },
		func(x Person) string { return local(x.Email) },
		func(x Person) string { return x.Name },
	} {
		same := func(x Person) bool { return strings.EqualFold(of(x), ref) }
		if slices.ContainsFunc(p, same) {
			return p.only(same)
		}
	}
	return 0
}

func (p People) token(id int64) string {
	for _, x := range p {
		if x.ID != id {
			continue
		}
		for _, tok := range []string{local(x.Email), x.Email} {
			if tok != "" && !strings.ContainsAny(tok, "(), ~") && p.Find(tok) == id {
				return tok
			}
		}
	}
	return "~" + strconv.FormatInt(id, 10)
}

func taskSuffix(b Block, people People) string {
	who := ""
	if b.Who != 0 {
		who = people.token(b.Who)
	}
	if b.Due != "" {
		return "(@" + who + ", " + b.Due + ")"
	}
	return "(@" + who + ")"
}

func checkText(b Block, text string, people People) string {
	text = notTaskRe.ReplaceAllString(text, `\$0`)
	if b.Who == 0 && b.Due == "" {
		return text
	}
	return strings.TrimLeft(strings.ReplaceAll(text, "\n", " ")+" "+taskSuffix(b, people), " ")
}

func readTask(b *Block, text string, people People) string {
	m := taskRe.FindStringSubmatch(text)
	if m == nil || m[2] == "" && m[3] == "" || m[3] != "" && !validDay(m[3]) {
		return text
	}
	if m[2] != "" {
		id := people.Find(m[2])
		if id == 0 {
			return text
		}
		b.Who = id
	}
	b.Due = m[3]
	return m[1]
}

// newTask is readTask for a page that knows no people yet: a name is listed in notes instead of staying as text.
func newTask(b *Block, text string, notes *Notes) string {
	at := notTaskRe.FindStringIndex(text)
	if at == nil || at[0] > 0 && text[at[0]-1] == '\\' {
		return text
	}
	inner, _ := strings.CutSuffix(strings.TrimFunc(text[at[0]+1:], isBlankChar), ")")
	var names, rest []string
	due := ""
	for _, part := range strings.Split(inner, ",") {
		part = strings.TrimFunc(part, isBlankChar)
		name, named := strings.CutPrefix(part, "@")
		switch {
		case named && name != "":
			names = append(names, name)
		case named || part == "":
		case due == "" && validDay(part):
			due = part
		default:
			rest = append(rest, part)
		}
	}
	if len(names) == 0 {
		return readTask(b, text, nil)
	}
	b.Due, notes.Names = due, append(notes.Names, names...)
	text = strings.TrimRightFunc(text[:at[0]], isBlankChar)
	if len(rest) > 0 {
		text = strings.TrimLeft(text+" ("+strings.Join(rest, ", ")+")", " ")
	}
	return text
}

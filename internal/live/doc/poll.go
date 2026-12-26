package doc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
)

const (
	minChoices       = 2
	maxChoices       = 10
	maxQuestionRunes = 300
	maxChoiceRunes   = 200
	maxClose         = 253402300799

	showNow    = "now"
	showClosed = "closed"
)

// Poll is a question on a text block. Its votes are kept apart, in Polls; the text of the block is made from it, for readers that know no polls.
type Poll struct {
	Q       string   `json:"q"`
	Choices []Choice `json:"choices"`
	Multi   int      `json:"multi,omitempty"`
	// Anon hides who voted for what; Show says when results are shown: "now", "closed", or after the reader's own vote.
	Anon int    `json:"anon,omitempty"`
	Show string `json:"show,omitempty"`
	// Public lets readers of a public link or a site see results, once Show would show them to someone who has not voted.
	Public int `json:"public,omitempty"`
	// Close is the second (Unix time) from which no vote is taken; 0 for never.
	Close int64 `json:"close,omitempty"`
}

// Choice is one answer; ID stays the same when its words are edited.
type Choice struct {
	ID string `json:"id"`
	T  string `json:"t"`
}

var (
	errPollText   = errors.New("khối này là một bình chọn; hãy sửa nó bằng nút Sửa bình chọn, hoặc tải lại trang")
	errPollShape  = errors.New("bình chọn không hợp lệ")
	pollRe        = regexp.MustCompile(`^\[![Pp][Oo][Ll][Ll]((?: [a-z]+(?:=[A-Za-z0-9:.+-]+)?)*)\]$`)
	pollChoiceRe  = regexp.MustCompile(`^[-*+]\s+(.+)$`)
	oneLine       = func(s string) string { return strings.Join(strings.Fields(s), " ") }
	pollShowNames = []string{"", showNow, showClosed}
)

func decodePoll(raw json.RawMessage) (*Poll, error) {
	var p Poll
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil {
		return nil, errPollShape
	}
	return &p, nil
}

func (p *Poll) valid() error {
	if n := utf8.RuneCountInString(p.Q); n == 0 || n > maxQuestionRunes {
		return fmt.Errorf("câu hỏi của bình chọn dài 1–%d ký tự", maxQuestionRunes)
	}
	if len(p.Choices) < minChoices || len(p.Choices) > maxChoices {
		return fmt.Errorf("bình chọn có %d–%d lựa chọn", minChoices, maxChoices)
	}
	for i, c := range p.Choices {
		if !live.ValidID(c.ID) || slices.ContainsFunc(p.Choices[:i], func(x Choice) bool { return x.ID == c.ID }) {
			return errors.New("mã lựa chọn không hợp lệ")
		}
		if n := utf8.RuneCountInString(c.T); n == 0 || n > maxChoiceRunes || looks(c.T) == "" {
			return fmt.Errorf("mỗi lựa chọn dài 1–%d ký tự", maxChoiceRunes)
		}
		if slices.ContainsFunc(p.Choices[:i], func(x Choice) bool { return looksSame(x.T, c.T) }) {
			return errors.New("các lựa chọn phải khác nhau")
		}
	}
	flag := func(n int) bool { return n == 0 || n == 1 }
	if !flag(p.Multi) || !flag(p.Anon) || !flag(p.Public) || !slices.Contains(pollShowNames, p.Show) || p.Close < 0 || p.Close > maxClose {
		return errPollShape
	}
	return nil
}

func (p *Poll) clean() *Poll {
	c := *p
	c.Q, c.Choices = oneLine(p.Q), slices.Clone(p.Choices)
	for i := range c.Choices {
		c.Choices[i].T = oneLine(c.Choices[i].T)
	}
	return &c
}

func validPoll(raw json.RawMessage) error {
	p, err := decodePoll(raw)
	if err != nil {
		return err
	}
	return p.clean().valid()
}

// Runs is the text of the block, for readers that know no polls.
func (p *Poll) Runs() []Run {
	lines := []string{p.Q}
	for _, c := range p.Choices {
		lines = append(lines, "- "+c.T)
	}
	return []Run{{T: strings.Join(lines, "\n")}}
}

func (p *Poll) closed(now time.Time) bool { return p.Close > 0 && now.Unix() >= p.Close }

func (p *Poll) has(choice string) bool {
	return slices.ContainsFunc(p.Choices, func(c Choice) bool { return c.ID == choice })
}

// KeepIDs is p with its choices tied to those of old: by a known id, else by the same words. Any other choice gets a new id, so no vote moves
// to other words by accident.
func (p *Poll) KeepIDs(old *Poll, newID func() string) *Poll {
	c, free := p.clean(), map[string]bool{}
	for _, o := range old.Choices {
		free[o.ID] = true
	}
	for i, x := range c.Choices {
		if !free[x.ID] {
			c.Choices[i].ID = ""
		}
		delete(free, x.ID)
	}
	for i, x := range c.Choices {
		if x.ID != "" {
			continue
		}
		c.Choices[i].ID = newID()
		if at := slices.IndexFunc(old.Choices, func(o Choice) bool { return free[o.ID] && looksSame(o.T, x.T) }); at >= 0 {
			c.Choices[i].ID = old.Choices[at].ID
			delete(free, old.Choices[at].ID)
		}
	}
	return c
}

// stampPoll writes the text of a poll from its choices and refuses an edit of that text by a tab that knows no polls.
func stampPoll(old, merged map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	p, err := decodePoll(merged["poll"])
	if err != nil {
		return nil, err
	}
	p = p.clean()
	raw, err := Marshal(p)
	if err != nil {
		return nil, err
	}
	runs, err := Marshal(p.Runs())
	if err != nil {
		return nil, err
	}
	if old["poll"] != nil && sameValue(old["poll"], raw) && sameValue(old["runs"], runs) && !sameValue(merged["runs"], runs) {
		return nil, errPollText
	}
	merged["poll"], merged["runs"] = raw, runs
	return merged, nil
}

func pollMarkdown(p *Poll) string {
	head := "[!POLL"
	for _, f := range []struct {
		on   bool
		text string
	}{
		{p.Multi == 1, "multiple"}, {p.Anon == 1, "anonymous"}, {p.Show != "", "results=" + p.Show}, {p.Public == 1, "public"},
		{p.Close > 0, "closes=" + time.Unix(p.Close, 0).UTC().Format(time.RFC3339)},
	} {
		if f.on {
			head += " " + f.text
		}
	}
	q := escapeText(p.Q)
	if strings.ContainsAny(q[:min(1, len(q))], "-+") {
		q = `\` + q
	}
	lines := []string{head + "]", q}
	for _, c := range p.Choices {
		lines = append(lines, "- "+escapeText(c.T))
	}
	return "> " + strings.Join(lines, "\n> ")
}

func readPoll(q []string) *Poll {
	m := pollRe.FindStringSubmatch(strings.TrimSpace(q[0]))
	if m == nil {
		return nil
	}
	p := &Poll{}
	for _, opt := range strings.Fields(m[1]) {
		name, val, set := strings.Cut(opt, "=")
		switch {
		case opt == "multiple":
			p.Multi = 1
		case opt == "anonymous":
			p.Anon = 1
		case opt == "public":
			p.Public = 1
		case name == "results" && (val == showNow || val == showClosed):
			p.Show = val
		case name == "closes" && set:
			at, err := time.Parse(time.RFC3339, val)
			if err != nil || at.Unix() <= 0 {
				return nil
			}
			p.Close = at.Unix()
		default:
			return nil
		}
	}
	for _, l := range q[1:] {
		l = strings.TrimSpace(l)
		m := pollChoiceRe.FindStringSubmatch(l)
		switch {
		case l == "":
		case p.Q == "" && m == nil:
			p.Q = PlainText(ParseInline(l))
		case p.Q != "" && m != nil:
			p.Choices = append(p.Choices, Choice{ID: "c" + strconv.Itoa(len(p.Choices)+1), T: PlainText(ParseInline(m[1]))})
		default:
			return nil
		}
	}
	if p = p.clean(); p.valid() != nil {
		return nil
	}
	return p
}

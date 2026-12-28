package form

import (
	"encoding/json"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"teampages/internal/glossary"
)

const (
	ScoreKey  = "#score"
	MaxKey    = "#max"
	ResultKey = "#result"

	ResultPassed  = "passed"
	ResultFailed  = "failed"
	ResultPending = "pending"

	RevealPass    = "pass"
	RevealScore   = "score"
	RevealAnswers = "answers"

	MaxPoints    = 100
	MaxTries     = 20
	MaxSpellings = 20
)

// QuizTypes are the types of question that can be marked; longtext is marked by hand.
var QuizTypes = []string{"choice", "multi", "number", "text", "longtext"}

// QuizItem is the answer key of one question: the right options, the accepted spellings of a text, or a number with its tolerance.
// It keeps the words and options of the question it was made for: once the question lost one of them, the key fits only when it is back.
type QuizItem struct {
	ID        string   `json:"id" jsonschema:"question id"`
	Type      string   `json:"type,omitempty" jsonschema:"set by the server"`
	Points    int      `json:"points" jsonschema:"1-100"`
	Right     []string `json:"right,omitempty" jsonschema:"choice: the one right option; multi: every right option; text: accepted spellings"`
	Number    *float64 `json:"number,omitempty" jsonschema:"number: the right answer"`
	Tolerance float64  `json:"tolerance,omitempty" jsonschema:"number: how far off is still right"`

	label   string
	options []string
}

type keptItem struct {
	QuizItem
	Label   string   `json:"label"`
	Options []string `json:"options,omitempty"`
}

func keepItems(items []QuizItem) (string, error) {
	kept := make([]keptItem, len(items))
	for i, it := range items {
		kept[i] = keptItem{it, it.label, it.options}
	}
	b, err := json.Marshal(kept)
	return string(b), err
}

func keptItems(raw string) ([]QuizItem, error) {
	var kept []keptItem
	err := json.Unmarshal([]byte(raw), &kept)
	items := make([]QuizItem, len(kept))
	for i, k := range kept {
		items[i] = k.QuizItem
		items[i].label, items[i].options = k.Label, k.Options
	}
	return items, err
}

// Quiz is how a form marks its answers. It holds the answer key: only those who may edit the form get it.
type Quiz struct {
	On     bool       `json:"on"`
	Pass   int        `json:"pass" jsonschema:"percent of the points needed to pass, 1-100"`
	Tries  int        `json:"tries" jsonschema:"tries a member has, 0 for no limit"`
	Reveal string     `json:"reveal" jsonschema:"what the person sees afterwards: pass, score or answers"`
	Items  []QuizItem `json:"questions"`
	Rev    int64      `json:"rev" jsonschema:"version of the key; send back the one you read"`
}

// Mark is what one question of an answer got; no Got means that it waits to be marked. Typed is what a person gave, kept
// whole when the question gives fewer points now or is not marked for the moment.
type Mark struct {
	ID    string `json:"id"`
	Max   int    `json:"max"`
	Got   *int   `json:"got,omitempty"`
	Hand  bool   `json:"hand,omitempty"`
	Typed *int   `json:"typed,omitempty"`
}

func (it QuizItem) staleOn(f Field) bool {
	return f.ID != it.ID || f.Type != it.Type || f.Label != it.label || !holdsAll(f.Options, it.options)
}

func (it QuizItem) follow(was, now Field, names [][2]string) QuizItem {
	renamed := func(list []string) []string {
		out := slices.Clone(list)
		for _, n := range names {
			if i := slices.Index(list, n[0]); i >= 0 {
				out[i] = n[1]
			}
		}
		return out
	}
	if it.staleOn(was) {
		if !it.staleOn(now) {
			it.options = now.Options
		}
		return it
	}
	if now.Type == it.Type && holdsAll(now.Options, renamed(it.options)) {
		if it.Type != "text" {
			it.Right = renamed(it.Right)
		}
		it.label, it.options = now.Label, now.Options
	}
	return it
}

func holdsAll(list, want []string) bool {
	return !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(list, w) })
}

func (it QuizItem) mark(f Field, given json.RawMessage) *int {
	points := func(right bool) *int {
		n := 0
		if right {
			n = it.Points
		}
		return &n
	}
	switch {
	case it.staleOn(f):
		return nil
	case blank(given):
		return points(false)
	}
	switch it.Type {
	case "choice", "text":
		var s string
		if json.Unmarshal(given, &s) != nil {
			return nil
		}
		if it.Type == "text" {
			return points(slices.ContainsFunc(it.Right, func(r string) bool { return spelling(r) == spelling(s) }))
		}
		if !slices.Contains(f.Options, s) {
			return nil
		}
		return points(slices.Contains(it.Right, s))
	case "multi":
		var picks []string
		if json.Unmarshal(given, &picks) != nil || !holdsAll(f.Options, picks) {
			return nil
		}
		return points(holdsAll(it.Right, picks) && holdsAll(picks, it.Right))
	case "number":
		var n float64
		if json.Unmarshal(given, &n) != nil || it.Number == nil {
			return nil
		}
		off := new(big.Rat).Sub(decimal(n), decimal(*it.Number))
		return points(off.Abs(off).Cmp(decimal(it.Tolerance)) <= 0)
	}
	return nil
}

func decimal(n float64) *big.Rat {
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'g', -1, 64))
	return r
}

func spelling(s string) string {
	return strings.Join(strings.Fields(fold(glossary.Compose(glossary.Visible(s)))), " ")
}

func givenAnswers(asked []Field, answers map[string]json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, f := range asked {
		if !slices.Contains(QuizTypes, f.Type) {
			continue
		}
		if out[f.ID] = answers[f.ID]; blank(answers[f.ID]) {
			out[f.ID] = json.RawMessage("null")
		}
	}
	return out
}

func fieldByID(fields []Field, id string) Field {
	if i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id }); i >= 0 {
		return fields[i]
	}
	return Field{}
}

func (q Quiz) grade(fields []Field, given map[string]json.RawMessage, old []Mark) []Mark {
	out := []Mark{}
	for _, it := range q.Items {
		f := fieldByID(fields, it.ID)
		answer, asked := given[it.ID]
		if !asked && f.ID != "" {
			continue
		}
		m := Mark{ID: it.ID, Max: it.Points, Got: it.mark(f, answer)}
		if i := slices.IndexFunc(old, func(o Mark) bool { return o.ID == it.ID }); i >= 0 {
			switch was := old[i]; {
			case was.Typed != nil:
				got := min(*was.Typed, it.Points)
				m.Got, m.Hand, m.Typed = &got, true, was.Typed
			case m.Got != nil || was.Got == nil:
			case *was.Got == was.Max:
				m.Got = &m.Max
			default:
				m.Got = was.Got
			}
		}
		out = append(out, m)
	}
	for _, was := range old {
		if was.Typed != nil && !slices.ContainsFunc(out, func(m Mark) bool { return m.ID == was.ID }) {
			out = append(out, Mark{ID: was.ID, Got: new(int), Typed: was.Typed})
		}
	}
	return out
}

func outcome(marks []Mark, pass int) (status string, score, most int) {
	waits := false
	for _, m := range marks {
		most += m.Max
		if m.Got == nil {
			waits = true
		} else {
			score += *m.Got
		}
	}
	switch {
	case waits:
		return ResultPending, score, most
	case most > 0 && score*100 >= pass*most:
		return ResultPassed, score, most
	}
	return ResultFailed, score, most
}

// StaleItems lists the questions whose key no longer fits the form.
func (q Quiz) StaleItems(fields []Field) []string {
	out := []string{}
	for _, it := range q.Items {
		if it.staleOn(fieldByID(fields, it.ID)) {
			out = append(out, it.ID)
		}
	}
	return out
}

func conditional(fields []Field) []string {
	out, asked, n := []string{}, Shown(fields, nil, true), 0
	for _, f := range fields {
		if !slices.Contains(QuizTypes, f.Type) {
			continue
		}
		if n++; fieldByID(asked, f.ID).ID == "" {
			out = append(out, strconv.Itoa(n)+". "+f.Label)
		}
	}
	return out
}

func (q Quiz) clean(fields []Field) (Quiz, error) {
	switch {
	case q.On && len(q.Items) == 0:
		return q, invalid("hãy cho điểm ít nhất một câu hỏi trước khi bật chấm điểm")
	case q.Pass < 1 || q.Pass > 100:
		return q, invalid("điểm đạt là số phần trăm từ 1 đến 100")
	case q.Tries < 0 || q.Tries > MaxTries:
		return q, invalid("số lượt làm bài từ 1 đến {0}, hoặc 0 là không giới hạn", MaxTries)
	case q.Reveal != RevealPass && q.Reveal != RevealScore && q.Reveal != RevealAnswers:
		return q, invalid("hãy chọn người làm bài xem được gì sau khi gửi")
	case q.Reveal == RevealAnswers && q.Tries == 0:
		return q, invalid("muốn cho xem đáp án đúng thì phải giới hạn số lượt làm bài")
	}
	items, seen := []QuizItem{}, map[string]bool{}
	for _, it := range q.Items {
		f := fieldByID(fields, it.ID)
		if f.ID == "" || seen[it.ID] || !slices.Contains(QuizTypes, f.Type) {
			return q, invalid("đáp án có câu hỏi không còn hoặc không chấm điểm được, hãy tải lại trang")
		}
		seen[it.ID] = true
		c := QuizItem{ID: it.ID, Type: f.Type, Points: it.Points, label: f.Label, options: f.Options}
		if it.Points < 1 || it.Points > MaxPoints {
			return q, invalid("câu “{0}”: điểm là số nguyên từ 1 đến {1}", f.Label, MaxPoints)
		}
		switch f.Type {
		case "choice", "multi":
			c.Right = slices.Compact(slices.Sorted(slices.Values(it.Right)))
			if len(c.Right) == 0 || f.Type == "choice" && len(c.Right) > 1 || !holdsAll(f.Options, c.Right) {
				return q, invalid("câu “{0}”: hãy chọn đáp án đúng trong các lựa chọn hiện có", f.Label)
			}
		case "number":
			if it.Number == nil || !finite(*it.Number) || !finite(it.Tolerance) || it.Tolerance < 0 {
				return q, invalid("câu “{0}”: hãy nhập số đúng, sai số không được âm", f.Label)
			}
			c.Number, c.Tolerance = it.Number, it.Tolerance
		case "text":
			known := map[string]bool{"": true}
			for _, s := range it.Right {
				if folded := spelling(s); !known[folded] {
					known[folded] = true
					c.Right = append(c.Right, strings.Join(strings.Fields(s), " "))
				}
			}
			if len(c.Right) == 0 || len(c.Right) > MaxSpellings || slices.ContainsFunc(c.Right, func(s string) bool { return utf8.RuneCountInString(s) > MaxOptionRunes }) {
				return q, invalid("câu “{0}”: nhập 1 đến {1} cách viết đúng, mỗi cách tối đa {2} ký tự", f.Label, MaxSpellings, MaxOptionRunes)
			}
		}
		items = append(items, c)
	}
	q.Items = items
	return q, nil
}

func finite(n float64) bool { return !math.IsInf(n, 0) && !math.IsNaN(n) }

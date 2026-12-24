package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"teampages/internal/live"
)

const (
	MaxConditions = 5

	OpIs      = "is"
	OpNot     = "not"
	OpHas     = "has"
	OpGreater = "gt"
	OpLess    = "lt"
	OpSet     = "set"

	blanks      = " \t\r\n\u00a0"
	dottedUpper = '\u0130'
)

var opsByType = map[string][]string{
	"text": {OpIs, OpNot, OpHas, OpSet}, "longtext": {OpIs, OpNot, OpHas, OpSet},
	"number": {OpIs, OpNot, OpGreater, OpLess, OpSet}, "rating": {OpIs, OpNot, OpGreater, OpLess, OpSet}, "date": {OpIs, OpNot, OpGreater, OpLess, OpSet},
	"choice": {OpIs, OpNot, OpSet}, "multi": {OpHas, OpSet}, "file": {OpSet},
}

// Cond compares the answer of an earlier question with V, a text or a number; OpSet asks only for an answer.
type Cond struct {
	Q  string `json:"q" jsonschema:"id of an earlier question"`
	Op string `json:"op" jsonschema:"is, not, has (contains), gt, lt or set (is answered)"`
	V  any    `json:"v,omitempty" jsonschema:"text, option, YYYY-MM-DD or number to compare with; none for set"`
}

// Show says when a question is shown: when all of If hold, or any of them.
type Show struct {
	Any int    `json:"any,omitempty" jsonschema:"1 when one condition is enough, else all must hold"`
	If  []Cond `json:"if"`
}

func validShow(raw json.RawMessage) error {
	bad := errors.New("điều kiện hiện câu hỏi không hợp lệ")
	var s Show
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF || s.Any != 0 && s.Any != 1 {
		return bad
	}
	if len(s.If) == 0 || len(s.If) > MaxConditions {
		return fmt.Errorf("mỗi câu hỏi có 1–%d điều kiện", MaxConditions)
	}
	for _, c := range s.If {
		if !live.ValidID(c.Q) || !slices.Contains([]string{OpIs, OpNot, OpHas, OpGreater, OpLess, OpSet}, c.Op) || (c.Op == OpSet) != (c.V == nil) {
			return bad
		}
		switch v := c.V.(type) {
		case nil, float64:
		case string:
			if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > MaxOptionRunes {
				return bad
			}
		default:
			return bad
		}
	}
	return nil
}

// fits reports whether c can be asked of src as it is now.
func (c Cond) fits(src Field) bool {
	if !slices.Contains(opsByType[src.Type], c.Op) {
		return false
	}
	if c.Op == OpSet {
		return true
	}
	text, isText := c.V.(string)
	switch src.Type {
	case "number", "rating":
		_, ok := c.V.(float64)
		return ok
	case "date":
		return validDate(text)
	case "choice", "multi":
		return slices.Contains(src.Options, text)
	}
	return isText
}

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == dottedUpper {
			return r
		}
		return unicode.ToLower(r)
	}, strings.Trim(s, blanks))
}

// given is the answer a condition compares: nil when there is none or it cannot be an answer to f.
func given(f Field, raw json.RawMessage) any {
	if blank(raw) {
		return nil
	}
	switch f.Type {
	case "number", "rating":
		var n float64
		if json.Unmarshal(raw, &n) != nil {
			return nil
		}
		return n
	case "multi", "file":
		var list []string
		if json.Unmarshal(raw, &list) != nil {
			return nil
		}
		return list
	}
	var s string
	if json.Unmarshal(raw, &s) != nil ||
		f.Type == "date" && !validDate(s) || f.Type == "choice" && !slices.Contains(f.Options, s) {
		return nil
	}
	return s
}

func (c Cond) holds(src Field, answer any) bool {
	if answer == nil || c.Op == OpSet {
		return answer != nil
	}
	switch v := answer.(type) {
	case []string:
		return slices.Contains(v, c.V.(string))
	case float64:
		return compare(c.Op, v, c.V.(float64))
	}
	got, want := answer.(string), c.V.(string)
	if src.Type == "text" || src.Type == "longtext" {
		got, want = fold(got), fold(want)
	}
	if c.Op == OpHas {
		return strings.Contains(got, want)
	}
	return compare(c.Op, got, want)
}

func compare[T string | float64](op string, got, want T) bool {
	switch op {
	case OpIs:
		return got == want
	case OpNot:
		return got != want
	case OpGreater:
		return got > want
	}
	return got < want
}

func (s *Show) met(earlier map[string]Field, answers map[string]any) bool {
	asked, held := 0, 0
	for _, c := range s.If {
		src, ok := earlier[c.Q]
		if !ok || !c.fits(src) {
			continue
		}
		asked++
		if c.holds(src, answers[c.Q]) {
			held++
		}
	}
	return asked == 0 || held == asked || s.Any == 1 && held > 0
}

// Shown lists the fields to ask for, in order, given the answers sent. A condition whose question is gone, comes later
// or no longer fits it is left out, so a question is rather asked too often than lost; an answer to a question that is
// itself hidden counts as none. Without files, file questions are not asked.
func Shown(fields []Field, raw map[string]json.RawMessage, files bool) []Field {
	out, earlier, answers := []Field{}, map[string]Field{}, map[string]any{}
	for _, f := range fields {
		if (f.Type != "file" || files) && (f.Show == nil || f.Show.met(earlier, answers)) {
			out = append(out, f)
			if v := given(f, raw[f.ID]); v != nil {
				answers[f.ID] = v
			}
		}
		earlier[f.ID] = f
	}
	return out
}

// UnfitConditions lists the ids of fields with a condition that Shown leaves out.
func (f *Form) UnfitConditions() []string {
	var out []string
	earlier := map[string]Field{}
	for _, fl := range f.Fields {
		if fl.Show != nil && slices.ContainsFunc(fl.Show.If, func(c Cond) bool {
			src, ok := earlier[c.Q]
			return !ok || !c.fits(src)
		}) {
			out = append(out, fl.ID)
		}
		earlier[fl.ID] = fl
	}
	return out
}

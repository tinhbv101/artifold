package form

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/pages"
)

// AnswerError refuses a response: Fields holds a message per field id, Message one for the whole response.
type AnswerError struct {
	Message string
	Fields  map[string]string
}

func (e *AnswerError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Vui lòng sửa các câu trả lời được đánh dấu"
}

// Answers checks a response against the fields and returns sheet cell inputs by field id;
// the answer to a file question is the list of its upload ids, and text is prefixed with ' so the sheet never reads it as a formula, number or boolean.
func Answers(fields []Field, raw map[string]json.RawMessage) (map[string]any, error) {
	if len(raw) > MaxFields {
		return nil, &AnswerError{Message: fmt.Sprintf("tối đa %d câu trả lời", MaxFields)}
	}
	cells, bad, total := map[string]any{}, map[string]string{}, 0
	for _, f := range fields {
		if f.Type == "heading" {
			continue
		}
		v, runes, msg := answer(f, raw[f.ID])
		total += runes
		switch {
		case msg != "":
			bad[f.ID] = msg
		case v == nil && f.Required == 1:
			bad[f.ID] = "Câu này bắt buộc"
		case v != nil:
			cells[f.ID] = v
		}
	}
	if len(bad) > 0 {
		return nil, &AnswerError{Fields: bad}
	}
	if total > MaxTotalRunes {
		return nil, &AnswerError{Message: fmt.Sprintf("Câu trả lời quá dài: tổng cộng tối đa %d ký tự", MaxTotalRunes)}
	}
	return cells, nil
}

func blank(raw json.RawMessage) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	}
	return false
}

func answer(f Field, raw json.RawMessage) (any, int, string) {
	if blank(raw) {
		return nil, 0, ""
	}
	switch f.Type {
	case "number":
		var n float64
		if json.Unmarshal(raw, &n) != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, 0, "Hãy nhập một số"
		}
		return n, 0, ""
	case "file":
		var ids []string
		if json.Unmarshal(raw, &ids) != nil || slices.ContainsFunc(ids, func(id string) bool { return !pages.ValidFormFileID(id) }) ||
			len(slices.Compact(slices.Sorted(slices.Values(ids)))) != len(ids) {
			return nil, 0, "Hãy tải lại trang rồi chọn tệp"
		}
		if len(ids) > MaxFiles {
			return nil, 0, fmt.Sprintf("Tối đa %d tệp", MaxFiles)
		}
		return ids, 0, ""
	case "rating":
		var n float64
		if json.Unmarshal(raw, &n) != nil || n != math.Trunc(n) || n < 1 || n > MaxRating {
			return nil, 0, fmt.Sprintf("Chọn từ 1 đến %d", MaxRating)
		}
		return n, 0, ""
	case "multi":
		var picks []string
		if json.Unmarshal(raw, &picks) != nil || len(picks) > len(f.Options) {
			return nil, 0, "Lựa chọn không hợp lệ"
		}
		seen := map[string]bool{}
		for _, p := range picks {
			if !slices.Contains(f.Options, p) || seen[p] {
				return nil, 0, "Lựa chọn không hợp lệ"
			}
			seen[p] = true
		}
		inOrder := slices.DeleteFunc(slices.Clone(f.Options), func(o string) bool { return !seen[o] })
		s := strings.Join(inOrder, ", ")
		return "'" + s, utf8.RuneCountInString(s), ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil, 0, "Câu trả lời phải là chữ"
	}
	n := utf8.RuneCountInString(s)
	switch {
	case n > MaxAnswerRunes:
		return nil, 0, fmt.Sprintf("Tối đa %d ký tự", MaxAnswerRunes)
	case f.Type == "choice" && !slices.Contains(f.Options, s):
		return nil, 0, "Lựa chọn không hợp lệ"
	case f.Type == "date" && !validDate(s):
		return nil, 0, "Ngày phải có dạng YYYY-MM-DD"
	}
	return "'" + s, n, ""
}

func validDate(s string) bool {
	t, err := time.Parse(DateLayout, s)
	return err == nil && t.Format(DateLayout) == s
}

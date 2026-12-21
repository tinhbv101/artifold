package webhooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"teampages/internal/live/tasks"
)

const (
	MaxPayloadBytes = 64 << 10
	maxPathLen      = 200
	maxColumns      = 50
)

var colRe = regexp.MustCompile(`^[A-Z]{1,2}$`)

// ColumnMap writes the value at Path into sheet column Col.
type ColumnMap struct {
	Col  string `json:"col" jsonschema:"sheet column letter such as A or AB"`
	Path string `json:"path" jsonschema:"dotted path into the JSON payload such as order.items.0.name"`
}

// Mapping picks payload values by dotted path: Columns for a sheet target, the card fields for a task board.
type Mapping struct {
	Tab      string      `json:"tab,omitempty" jsonschema:"sheet tab name; default the first tab"`
	Columns  []ColumnMap `json:"columns,omitempty" jsonschema:"sheet target: one entry per column to fill"`
	Column   string      `json:"column,omitempty" jsonschema:"task board target: column id or title for new cards; default the first column"`
	Title    string      `json:"title,omitempty" jsonschema:"task board target: path of the card title (required)"`
	Desc     string      `json:"desc,omitempty" jsonschema:"path of the card description"`
	Assignee string      `json:"assignee,omitempty" jsonschema:"path of an assignee email or a list of emails"`
	Due      string      `json:"due,omitempty" jsonschema:"path of a due date (YYYY-MM-DD or an RFC 3339 time)"`
	Labels   string      `json:"labels,omitempty" jsonschema:"path of a label name, a comma list or a list of names"`
}

func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "$" {
		return ""
	}
	return strings.TrimPrefix(p, "$.")
}

func checkPath(p, what string, required bool) error {
	if p == "" && required {
		return fmt.Errorf("thiếu đường dẫn cho %s", what)
	}
	if len(p) > maxPathLen {
		return fmt.Errorf("đường dẫn %s dài tối đa %d ký tự", what, maxPathLen)
	}
	return nil
}

func validMapping(target string, m Mapping) (Mapping, error) {
	m.Tab, m.Column = strings.TrimSpace(m.Tab), strings.TrimSpace(m.Column)
	for _, p := range []*string{&m.Title, &m.Desc, &m.Assignee, &m.Due, &m.Labels} {
		*p = cleanPath(*p)
	}
	switch target {
	case TargetSheet:
		if len(m.Columns) == 0 || len(m.Columns) > maxColumns {
			return m, fmt.Errorf("cần 1–%d cột", maxColumns)
		}
		if m.Title+m.Desc+m.Assignee+m.Due+m.Labels+m.Column != "" {
			return m, errors.New("bảng tính chỉ nhận ánh xạ cột")
		}
		seen := map[string]bool{}
		cols := make([]ColumnMap, len(m.Columns))
		for i, c := range m.Columns {
			c.Col, c.Path = strings.ToUpper(strings.TrimSpace(c.Col)), cleanPath(c.Path)
			if !colRe.MatchString(c.Col) || seen[c.Col] {
				return m, fmt.Errorf("cột %q không hợp lệ hoặc bị lặp", c.Col)
			}
			if err := checkPath(c.Path, "cột "+c.Col, true); err != nil {
				return m, err
			}
			seen[c.Col], cols[i] = true, c
		}
		m.Columns = cols
	case TargetTasks:
		if len(m.Columns) > 0 || m.Tab != "" {
			return m, errors.New("bảng việc không nhận ánh xạ cột bảng tính")
		}
		if err := checkPath(m.Title, "tên việc", true); err != nil {
			return m, err
		}
		for what, p := range map[string]string{"mô tả": m.Desc, "người được giao": m.Assignee, "hạn chót": m.Due, "nhãn": m.Labels} {
			if err := checkPath(p, what, false); err != nil {
				return m, err
			}
		}
	default:
		return m, errors.New("đích phải là bảng tính hoặc bảng việc")
	}
	return m, nil
}

func decodePayload(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func lookup(v any, path string) (any, bool) {
	path = cleanPath(path)
	if path == "" {
		return v, v != nil
	}
	for _, key := range strings.Split(path, ".") {
		switch cur := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = cur[key]; !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(cur) {
				return nil, false
			}
			v = cur[i]
		default:
			return nil, false
		}
	}
	return v, v != nil
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func lookupText(v any, path string) (string, bool) {
	x, ok := lookup(v, path)
	if !ok {
		return "", false
	}
	return text(x), true
}

func lookupList(v any, path string) []string {
	if path == "" {
		return nil
	}
	x, ok := lookup(v, path)
	if !ok {
		return nil
	}
	var out []string
	if list, isList := x.([]any); isList {
		for _, it := range list {
			if s := strings.TrimSpace(text(it)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	for _, s := range strings.Split(text(x), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// sheetCells maps column letter to cell input; every value is written as text so a payload can never inject a formula.
func sheetCells(m Mapping, payload any) map[string]string {
	out := map[string]string{}
	for _, c := range m.Columns {
		if s, ok := lookupText(payload, c.Path); ok {
			out[c.Col] = "'" + s
		}
	}
	return out
}

func dueDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < len(tasks.DateLayout) {
		return ""
	}
	d := s[:len(tasks.DateLayout)]
	if _, err := time.Parse(tasks.DateLayout, d); err != nil {
		return ""
	}
	if len(s) > len(d) && s[len(d)] != 'T' && s[len(d)] != ' ' {
		return ""
	}
	return d
}

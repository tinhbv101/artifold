package notion

import (
	"strconv"
	"strings"
)

// Flatten turns one Notion property value into a plain JSON value; unknown types become nil.
func Flatten(prop map[string]any) any {
	t, _ := prop["type"].(string)
	v := prop[t]
	switch t {
	case "title", "rich_text":
		return plainText(v)
	// string, boolean and array only occur inside formula and rollup values.
	case "number", "checkbox", "url", "email", "phone_number", "created_time", "last_edited_time", "string", "boolean":
		return v
	case "select", "status", "created_by", "last_edited_by":
		return field(v, "name")
	case "multi_select", "people":
		return collect(v, func(m map[string]any) any { return field(m, "name") })
	case "relation":
		return collect(v, func(m map[string]any) any { return field(m, "id") })
	case "files":
		return collect(v, func(m map[string]any) any {
			t, _ := m["type"].(string)
			return field(m[t], "url")
		})
	case "date":
		return date(v)
	case "formula", "rollup":
		if m, ok := v.(map[string]any); ok {
			return Flatten(m)
		}
	case "array":
		return collect(v, Flatten)
	case "unique_id":
		return uniqueID(v)
	}
	return nil
}

func plainText(v any) string {
	items, _ := v.([]any)
	var b strings.Builder
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			s, _ := m["plain_text"].(string)
			b.WriteString(s)
		}
	}
	return b.String()
}

// field returns m[key] when v is an object holding a non-empty string there, else nil.
func field(v any, key string) any {
	m, _ := v.(map[string]any)
	if s, ok := m[key].(string); ok && s != "" {
		return s
	}
	return nil
}

// collect maps each object in an array, skipping nil results.
func collect(v any, f func(map[string]any) any) any {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := []any{}
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if x := f(m); x != nil {
				out = append(out, x)
			}
		}
	}
	return out
}

func date(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	if m["end"] == nil {
		return m["start"]
	}
	return map[string]any{"start": m["start"], "end": m["end"]}
}

func uniqueID(v any) any {
	m, _ := v.(map[string]any)
	n, ok := m["number"].(float64)
	if !ok {
		return nil
	}
	s := strconv.FormatFloat(n, 'f', -1, 64)
	if p, _ := m["prefix"].(string); p != "" {
		return p + "-" + s
	}
	return s
}

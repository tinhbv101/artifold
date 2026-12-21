package templates

import (
	"bytes"
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

const (
	maxPlaceholders = 20
	maxValueRunes   = 500
)

var placeholderRe = regexp.MustCompile(`\{\{\s*([^{}<>&"'\n]{1,40}?)\s*\}\}`)

// placeholders lists the distinct {{name}} names in text, in order of first appearance.
func placeholders(texts ...string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range texts {
		for _, m := range placeholderRe.FindAllStringSubmatch(t, -1) {
			name := strings.TrimSpace(m[1])
			if name == "" || seen[name] || len(out) >= maxPlaceholders {
				continue
			}
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// fillText replaces every {{name}} in s that has a value; other placeholders stay as they are.
func fillText(s string, values map[string]string, escape func(string) string) string {
	if len(values) == 0 {
		return s
	}
	return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		v, ok := values[strings.TrimSpace(placeholderRe.FindStringSubmatch(m)[1])]
		if !ok {
			return m
		}
		return escape(v)
	})
}

// htmlTexts calls fn on each run of text outside tags, comments, script and style, and rebuilds the document with what fn returns.
func htmlTexts(doc string, fn func(string) string) string {
	var b strings.Builder
	lower := strings.ToLower(doc)
	i := 0
	for i < len(doc) {
		lt := strings.IndexByte(doc[i:], '<')
		if lt < 0 {
			b.WriteString(fn(doc[i:]))
			break
		}
		b.WriteString(fn(doc[i : i+lt]))
		i += lt
		end := tagEnd(doc, lower, i)
		b.WriteString(doc[i:end])
		i = end
	}
	return b.String()
}

func tagEnd(doc, lower string, i int) int {
	if strings.HasPrefix(doc[i:], "<!--") {
		if j := strings.Index(doc[i+4:], "-->"); j >= 0 {
			return i + 4 + j + 3
		}
		return len(doc)
	}
	j := i + 1
	var quote byte
	for ; j < len(doc); j++ {
		c := doc[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			j++
			for _, raw := range []string{"script", "style"} {
				if rawStart(lower, i, raw) {
					if k := strings.Index(lower[j:], "</"+raw); k >= 0 {
						return j + k
					}
					return len(doc)
				}
			}
			return j
		}
	}
	return len(doc)
}

func rawStart(lower string, i int, name string) bool {
	rest := lower[i+1:]
	if !strings.HasPrefix(rest, name) || len(rest) == len(name) {
		return false
	}
	c := rest[len(name)]
	return c == '>' || c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '/'
}

func htmlTextRuns(doc string) []string {
	var texts []string
	htmlTexts(doc, func(t string) string {
		texts = append(texts, t)
		return t
	})
	return texts
}

func fillHTML(doc string, values map[string]string) string {
	return htmlTexts(doc, func(t string) string { return fillText(t, values, html.EscapeString) })
}

func jsonStrings(raw json.RawMessage, fn func(string) string) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(walkStrings(v, fn))
}

func walkStrings(v any, fn func(string) string) any {
	switch x := v.(type) {
	case string:
		return fn(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = walkStrings(e, fn)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = walkStrings(e, fn)
		}
		return out
	}
	return v
}

func isHTML(path string) bool {
	p := strings.ToLower(path)
	return strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".htm")
}

package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var (
	action     = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	control    = regexp.MustCompile(`(?s)<(button|a|summary)\b([^>]*)>(.*?)</(?:button|a|summary)>`)
	markupTag  = regexp.MustCompile(`(?s)<(svg|style|script|code)\b.*?</(?:svg|style|script|code)>|<[^>]*>`)
	field      = regexp.MustCompile(`(?s)<(input|select|textarea)\b[^>]*>`)
	shownAttr  = regexp.MustCompile(`(?:aria-label|title|placeholder|hx-confirm|data-done|alt)="([^"]*)"`)
	word       = regexp.MustCompile(`\p{L}{2,}`)
	example    = regexp.MustCompile(`^[a-z0-9_\x01.:/@…-]+$`)
	quotedArg  = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)
	properName = regexp.MustCompile(`Artifold|Claude Code|GitHub|GitLab|Notion|Chrome|One-Click|English|Tiếng Việt|UTC|MB|AI|Menu|index\.html|/api/v1/openapi\.json`)
)

func eachTemplate(t *testing.T, check func(name, src string)) {
	t.Helper()
	names, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(names) == 0 {
		t.Fatalf("templates: %v", err)
	}
	for _, n := range names {
		b, err := fs.ReadFile(templateFS, n)
		if err != nil {
			t.Fatal(err)
		}
		check(strings.TrimPrefix(n, "templates/"), action.ReplaceAllStringFunc(string(b), flattenAction))
	}
}

// flattenAction keeps the markup regular: icons vanish, output becomes a placeholder and control flow is dropped.
func flattenAction(a string) string {
	body := strings.TrimSpace(strings.Trim(a, "{}-"))
	for _, kw := range []string{"if", "else", "end", "range", "with", "define", "template", "/*"} {
		if strings.HasPrefix(body, kw) {
			return ""
		}
	}
	if strings.Contains(body, ":=") {
		return ""
	}
	return "\x01"
}

func TestIconOnlyControlsHaveAccessibleNames(t *testing.T) {
	eachTemplate(t, func(name, src string) {
		for _, m := range control.FindAllStringSubmatch(src, -1) {
			if strings.TrimSpace(markupTag.ReplaceAllString(m[3], "")) == "" && !regexp.MustCompile(`aria-label(ledby)?="[^"]+"`).MatchString(m[2]) {
				t.Errorf("%s: <%s%s> has no accessible name", name, m[1], m[2])
			}
		}
	})
}

func TestFormFieldsHaveLabels(t *testing.T) {
	eachTemplate(t, func(name, src string) {
		for _, at := range field.FindAllStringIndex(src, -1) {
			tag, before := src[at[0]:at[1]], src[:at[0]]
			if strings.Contains(tag, `type="hidden"`) || strings.Contains(tag, "aria-label") || strings.LastIndex(before, "<label") > strings.LastIndex(before, "</label>") {
				continue
			}
			if id := regexp.MustCompile(` id="([^"]+)"`).FindStringSubmatch(tag); id != nil && strings.Contains(src, `for="`+id[1]+`"`) {
				continue
			}
			t.Errorf("%s: %s has no label", name, tag)
		}
	})
}

func TestTemplatesHoldNoUntranslatedText(t *testing.T) {
	eachTemplate(t, func(name, src string) {
		shown := []string{}
		for _, m := range shownAttr.FindAllStringSubmatch(src, -1) {
			shown = append(shown, m[1])
		}
		text := markupTag.ReplaceAllString(src, "\n")
		shown = append(shown, strings.Split(text, "\n")...)
		for _, s := range shown {
			s = quotedArg.ReplaceAllString(s, "")
			if strings.ContainsAny(s, "<>=&{") || example.MatchString(strings.TrimSpace(s)) {
				continue
			}
			if word.MatchString(properName.ReplaceAllString(s, "")) {
				t.Errorf("%s: %q is not in the catalog", name, strings.TrimSpace(s))
			}
		}
	})
}

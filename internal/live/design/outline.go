package design

import (
	"html"
	"regexp"
	"strings"
)

const (
	maxOutlineLines = 20
	maxOutlineRunes = 80
)

var (
	// shortcut: regex tokenizer (no HTML parser dependency), so unclosed or oddly nested tags are skipped.
	hiddenRe  = regexp.MustCompile(`(?is)<script\b.*?</script\s*>|<style\b.*?</style\s*>|<!--.*?-->`)
	outlineRe = regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1\s*>|<h2\b[^>]*>(.*?)</h2\s*>|<h3\b[^>]*>(.*?)</h3\s*>` +
		`|<button\b[^>]*>(.*?)</button\s*>|<a\b[^>]*>(.*?)</a\s*>`)
	tagRe       = regexp.MustCompile(`<[^>]*>`)
	outlineTags = []string{"h1", "h2", "h3", "button", "a"}
)

// Outline lists up to 20 lines of heading, button and link text from an artboard's HTML, for Claude to navigate.
func Outline(doc string) []string {
	out := []string{}
	for _, m := range outlineRe.FindAllStringSubmatch(hiddenRe.ReplaceAllString(doc, ""), -1) {
		for i, tag := range outlineTags {
			if m[i+1] == "" {
				continue
			}
			text := strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(m[i+1], " "))), " ")
			if text == "" {
				break
			}
			line := []rune(tag + ": " + text)
			if len(line) > maxOutlineRunes {
				line = append(line[:maxOutlineRunes-1], '…')
			}
			out = append(out, string(line))
			break
		}
		if len(out) == maxOutlineLines {
			break
		}
	}
	return out
}

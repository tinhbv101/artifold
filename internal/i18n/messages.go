package i18n

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// messages.en.json maps Vietnamese Go string literals (fmt verbs kept) to English, so error text built deep in
// services can be translated where it reaches the user.
var messagesEN = load("messages.en.json")

var fmtVerb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*\d*(?:\.\d+)?([a-zA-Z%])`)

type message struct {
	vi      string
	pattern *regexp.Regexp
	en      string
}

const minInlineRunes = 10

var messages = compileMessages(messagesEN)

// messages.vi.json is the reverse, for errors whose source text is English.
var messagesVI = compileMessages(load("messages.vi.json"))

func compileMessages(m map[string]string) []message {
	out := make([]message, 0, len(m))
	for vi, en := range m {
		out = append(out, message{vi: vi, pattern: messagePattern(vi), en: fmtVerb.ReplaceAllStringFunc(en, func(v string) string {
			sub := fmtVerb.FindStringSubmatch(v)
			if sub[2] == "%" {
				return v
			}
			return "%" + sub[1] + "s"
		})})
	}
	slices.SortFunc(out, func(a, b message) int { return cmp.Or(len(b.vi)-len(a.vi), strings.Compare(a.vi, b.vi)) })
	return out
}

func messagePattern(vi string) *regexp.Regexp {
	var b strings.Builder
	last := 0
	for _, loc := range fmtVerb.FindAllStringSubmatchIndex(vi, -1) {
		b.WriteString(regexp.QuoteMeta(vi[last:loc[0]]))
		switch vi[loc[4]:loc[5]] {
		case "%":
			b.WriteString("%")
		case "d":
			b.WriteString(`(-?\d+)`)
		case "g", "f":
			b.WriteString(`(-?[0-9.e+]+)`)
		default:
			b.WriteString(`(.+?)`)
		}
		last = loc[1]
	}
	b.WriteString(regexp.QuoteMeta(vi[last:]))
	return regexp.MustCompile(b.String())
}

func sortedVerbs(s string) string {
	vs := fmtVerb.FindAllString(s, -1)
	for i, v := range vs {
		if !strings.HasSuffix(v, "%") {
			vs[i] = "%v"
		}
	}
	return strings.Join(vs, ",")
}

// LocalizeText translates the Vietnamese Go messages found in text to lang; unknown text is left as it is.
// Short messages are only replaced when they are the whole text, so words inside user content stay untouched.
func LocalizeText(text, lang string) string {
	if Normalize(lang) != EN || !strings.ContainsFunc(text, func(r rune) bool { return r > utf8.RuneSelf }) {
		return text
	}
	return replaceMessages(text, messages)
}

// LocalizePage is Localize for the web UI, where Vietnamese readers also get service errors written in English.
func LocalizePage(err error, lang string) string {
	text := Localize(err, lang)
	if Normalize(lang) == VI {
		return replaceMessages(text, messagesVI)
	}
	return text
}

func replaceMessages(text string, messages []message) string {
	for _, m := range messages {
		if utf8.RuneCountInString(m.vi) < minInlineRunes {
			if strings.TrimSpace(text) == strings.TrimSpace(m.vi) {
				return m.en
			}
			continue
		}
		text = m.pattern.ReplaceAllStringFunc(text, func(hit string) string {
			sub := m.pattern.FindStringSubmatch(hit)
			args := make([]any, len(sub)-1)
			for i, s := range sub[1:] {
				args[i] = s
			}
			return fmt.Sprintf(m.en, args...)
		})
	}
	return text
}

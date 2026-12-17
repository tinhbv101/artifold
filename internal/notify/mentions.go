// Package notify stores in-app notifications and finds @mentions.
package notify

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"teampages/internal/auth"
)

// The leading class keeps "a@tinh" in plain email text from counting as a mention.
var mentionRE = regexp.MustCompile(`(?:^|[^\pL\pN_])@([A-Za-z0-9._-]+(?:@[A-Za-z0-9.-]+\.[A-Za-z]{2,})?)`)

// Mentions returns the ids of viewers mentioned in text, deduped, in order of first mention.
func Mentions(text string, viewers []auth.User) []int64 {
	var ids []int64
	for _, m := range mentionRE.FindAllStringSubmatchIndex(text, -1) {
		// "@a+b@x.com" captures only "a"; a later "@" before a space or delimiter means the address was cut short.
		rest := text[m[1]:]
		if i := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",;:()/<>[]\"'", r) }); i >= 0 {
			rest = rest[:i]
		}
		if strings.Contains(rest, "@") {
			continue
		}
		tok := strings.ToLower(strings.TrimRight(text[m[2]:m[3]], "."))
		if tok == "" {
			continue
		}
		var hits []int64
		for _, v := range viewers {
			email := auth.NormalizeEmail(v.Email)
			local, _, _ := strings.Cut(email, "@")
			if email == tok || (!strings.Contains(tok, "@") && local == tok) {
				hits = append(hits, v.ID)
			}
		}
		// An ambiguous local part notifies no one.
		if len(hits) == 1 && !slices.Contains(ids, hits[0]) {
			ids = append(ids, hits[0])
		}
	}
	return ids
}

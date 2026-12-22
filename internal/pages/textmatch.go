package pages

import "strings"

// FoldVietnamese lower-cases s and drops Vietnamese marks, for matching text regardless of accents.
func FoldVietnamese(s string) string { return foldVietnamese(s) }

// MatchText reports whether every word of q is in title or body, ignoring case and Vietnamese marks,
// whether the title alone holds them all, and the part of body around the first match.
func MatchText(title, body, q string) (snippet string, inTitle, ok bool) {
	terms := strings.Fields(foldVietnamese(q))
	head, text := foldVietnamese(title), foldVietnamese(body)
	if len(terms) == 0 || !allTerms(head+" "+text, terms) {
		return "", false, false
	}
	return snippetAt(body, text, terms), allTerms(head, terms), true
}

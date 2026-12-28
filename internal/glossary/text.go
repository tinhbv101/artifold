package glossary

import (
	"slices"
	"strings"
	"unicode"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

func key(s string) string {
	if strings.ContainsFunc(s, unicode.IsUpper) && !strings.ContainsFunc(s, unicode.IsLower) {
		return "=" + s
	}
	return strings.ToLower(s)
}

const joiner = '\u200d'

var invisible = strings.NewReplacer("\u200b", "", "\u00ad", "", "\ufeff", "")

// Visible drops the zero-width spaces, soft hyphens and byte order marks that a paste can bring along unseen.
func Visible(s string) string { return invisible.Replace(s) }

func hidden(r rune) bool { return !unicode.IsGraphic(r) }

func cleanTerm(s string) (string, error) {
	s = strings.Join(strings.Fields(Compose(invisible.Replace(s))), " ")
	n := len([]rune(s))
	switch {
	case n < 2 || n > MaxTerm:
		return "", i18n.Wrap(pages.ErrInvalid, "thuật ngữ và mỗi cách viết phải dài từ 2 đến {0} ký tự", MaxTerm)
	case strings.ContainsFunc(s, hidden):
		return "", i18n.Wrap(pages.ErrInvalid, "thuật ngữ có ký tự không hiển thị được")
	case !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }):
		return "", i18n.Wrap(pages.ErrInvalid, "thuật ngữ phải có ít nhất một chữ cái hoặc chữ số")
	}
	return s, nil
}

func cleanMeaning(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(Compose(invisible.Replace(s)), "\r\n", "\n"))
	if n := len([]rune(s)); n == 0 || n > MaxMeaning {
		return "", i18n.Wrap(pages.ErrInvalid, "phần giải thích phải dài từ 1 đến {0} ký tự", MaxMeaning)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return hidden(r) && r != '\n' && r != '\t' && r != joiner }) {
		return "", i18n.Wrap(pages.ErrInvalid, "phần giải thích có ký tự không hiển thị được")
	}
	return s, nil
}

func cleanSpellings(term string, list []string) ([]string, error) {
	out, seen := []string{}, []string{key(term)}
	for _, s := range list {
		if strings.TrimSpace(s) == "" {
			continue
		}
		s, err := cleanTerm(s)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(seen, key(s)) {
			out, seen = append(out, s), append(seen, key(s))
		}
	}
	if len(out) > MaxSpellings {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi thuật ngữ có tối đa {0} cách viết khác", MaxSpellings)
	}
	return out, nil
}

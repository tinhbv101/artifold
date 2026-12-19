package pages

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxSiteQueryRunes = 100
	maxSiteHits       = 20
	siteSnippetRunes  = 160
)

// SiteHit is one page of a site matching a search.
type SiteHit struct {
	Path, Title, Snippet, PageID string
}

// SiteText returns an entry's public text: no comments, no private collections.
type SiteText func(ctx context.Context, e SiteEntry) (string, error)

// SearchSite matches every word of q, ignoring case and Vietnamese marks, against the titles and public text
// of the site's own pages only; title matches come first. A nil text reads plain pages' files and gives live pages titles only.
func (s *Service) SearchSite(ctx context.Context, st Site, q string, text SiteText) ([]SiteHit, error) {
	if utf8.RuneCountInString(q) > maxSiteQueryRunes {
		q = string([]rune(q)[:maxSiteQueryRunes])
	}
	terms := strings.Fields(foldVietnamese(q))
	if len(terms) == 0 {
		return nil, nil
	}
	if text == nil {
		text = s.plainSiteText
	}
	var titled, other []SiteHit
	for _, e := range st.Entries() {
		body, err := text(ctx, e)
		if err != nil {
			return nil, err
		}
		title := foldVietnamese(e.Name())
		folded := foldVietnamese(body)
		if !allTerms(title+" "+folded, terms) {
			continue
		}
		h := SiteHit{Path: e.Path(), Title: e.Name(), PageID: e.PageID, Snippet: snippetAt(body, folded, terms)}
		if allTerms(title, terms) {
			titled = append(titled, h)
		} else {
			other = append(other, h)
		}
	}
	hits := append(titled, other...)
	return hits[:min(len(hits), maxSiteHits)], nil
}

func (s *Service) plainSiteText(_ context.Context, e SiteEntry) (string, error) {
	if e.LiveKind != "" {
		return "", nil
	}
	return s.PublicBody(e.PageID, e.Version)
}

func allTerms(hay string, terms []string) bool {
	return !slices.ContainsFunc(terms, func(t string) bool { return !strings.Contains(hay, t) })
}

func snippetAt(body, folded string, terms []string) string {
	at := -1
	for _, t := range terms {
		if i := strings.Index(folded, t); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		return ""
	}
	r := []rune(body)
	start := max(0, utf8.RuneCountInString(folded[:at])-siteSnippetRunes/3)
	end := min(len(r), start+siteSnippetRunes)
	out := string(r[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

var viBase = func() map[rune]rune {
	m := map[rune]rune{'đ': 'd'}
	for base, forms := range map[rune]string{
		'a': "àảãáạăằẳẵắặâầẩẫấậ", 'e': "èẻẽéẹêềểễếệ", 'i': "ìỉĩíị", 'o': "òỏõóọôồổỗốộơờởỡớợ",
		'u': "ùủũúụưừửữứự", 'y': "ỳỷỹýỵ",
	} {
		for _, r := range forms {
			m[r] = base
		}
	}
	return m
}()

// foldVietnamese lower-cases s and drops Vietnamese marks rune for rune, so rune offsets match s.
func foldVietnamese(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if b, ok := viBase[r]; ok {
			return b
		}
		return r
	}, s)
}

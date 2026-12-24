package web

import (
	"cmp"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

const (
	listMatches  = 20
	quickMatches = 5
)

type matchView struct {
	URL, Title, PageTitle, Text string
	Mark                        []int
	Comment                     bool
}

func (h pageHandlers) matches(r *http.Request, u auth.User, f pages.ListFilter, limit int) ([]matchView, error) {
	ms, err := h.d.Pages.Matches(r.Context(), u, f, limit)
	if err != nil {
		return nil, err
	}
	lang := reqLang(r)
	out := make([]matchView, len(ms))
	for i, m := range ms {
		title := m.File
		switch {
		case m.Kind == pages.MatchComment && m.File != "":
			title = i18n.T(lang, "list.match_comment_on_0", m.File)
		case m.Kind == pages.MatchComment:
			title = i18n.T(lang, "list.match_comment")
		case m.PageNo > 0:
			title += " · " + i18n.T(lang, "list.match_page_0", m.PageNo)
		}
		out[i] = matchView{URL: m.Path(), Title: title, PageTitle: m.PageTitle, Text: m.Snippet, Mark: m.SnippetMatch, Comment: m.Kind == pages.MatchComment}
	}
	return out, nil
}

func (h pageHandlers) quickMatches(r *http.Request, u auth.User, f pages.ListFilter) ([]quickItem, error) {
	ms, err := h.matches(r, u, f, quickMatches)
	if err != nil {
		return nil, err
	}
	out := make([]quickItem, len(ms))
	for i, m := range ms {
		out[i] = quickItem{Title: m.Title, Owner: m.PageTitle, URL: m.URL}
		if m.Comment {
			out[i].Title, out[i].Owner = cmp.Or(m.Text, m.Title), m.Title+" · "+m.PageTitle
		}
	}
	return out, nil
}

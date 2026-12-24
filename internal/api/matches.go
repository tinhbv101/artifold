package api

import "teampages/internal/pages"

const maxMatches = 20

type matchJSON struct {
	Kind         string `json:"kind"`
	PageID       string `json:"page_id"`
	PageTitle    string `json:"page_title"`
	AttachmentID int64  `json:"attachment_id,omitempty"`
	File         string `json:"file,omitempty"`
	PageNo       int    `json:"page_no,omitempty"`
	Snippet      string `json:"snippet"`
	SnippetMatch []int  `json:"snippet_match,omitempty"`
	URL          string `json:"url"`
}

func (a api) matchesJSON(ms []pages.Match) []matchJSON {
	out := make([]matchJSON, len(ms))
	for i, m := range ms {
		out[i] = matchJSON{m.Kind, m.PageID, m.PageTitle, m.AttachmentID, m.File, m.PageNo, m.Snippet, m.SnippetMatch, a.d.Cfg.AppOrigin + m.Path()}
	}
	return out
}

package mcpserver

import "teampages/internal/pages"

const maxMatches = 20

type MatchOut struct {
	Kind         string `json:"kind" jsonschema:"file or comment"`
	PageID       string `json:"page_id"`
	PageTitle    string `json:"page_title"`
	AttachmentID int64  `json:"attachment_id,omitempty" jsonschema:"the file found, or the file the comment is on"`
	File         string `json:"file,omitempty"`
	PageNo       int    `json:"page_no,omitempty" jsonschema:"PDF page of the match, when known"`
	Snippet      string `json:"snippet"`
	URL          string `json:"url"`
}

func matchesOut(origin string, ms []pages.Match) []MatchOut {
	out := make([]MatchOut, len(ms))
	for i, m := range ms {
		out[i] = MatchOut{m.Kind, m.PageID, m.PageTitle, m.AttachmentID, m.File, m.PageNo, m.Snippet, origin + m.Path()}
	}
	return out
}

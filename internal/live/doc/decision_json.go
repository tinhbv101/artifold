package doc

import (
	"context"
	"fmt"
	"slices"

	"teampages/internal/pages"
)

const maxQueryRunes = 200

// DecisionJSON is a Decision as the API and the MCP tool give it.
type DecisionJSON struct {
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	BlockID   string `json:"block_id"`
	Text      string `json:"text" jsonschema:"the decision as plain text, at most 500 characters"`
	Status    string `json:"status" jsonschema:"proposed, decided or replaced"`
	Day       string `json:"day,omitempty" jsonschema:"YYYY-MM-DD"`
	// DecidedBy is absent when nobody is named or the person can no longer open the page, which DecidedByLost says.
	DecidedBy     *DecisionPersonJSON `json:"decided_by,omitempty"`
	DecidedByLost bool                `json:"decided_by_lost,omitempty"`
	ReplacedBy    *DecisionRefJSON    `json:"replaced_by,omitempty" jsonschema:"the decision that replaced it, when the user can open that one too"`
	URL           string              `json:"url"`
}

// DecisionPersonJSON is who decided.
type DecisionPersonJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// DecisionRefJSON is a DecisionRef for the API.
type DecisionRefJSON struct {
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	BlockID   string `json:"block_id"`
	Text      string `json:"text"`
	URL       string `json:"url"`
}

// DecisionsJSON is one list of decisions; More says that there are others beyond the limit.
type DecisionsJSON struct {
	Items []DecisionJSON `json:"items"`
	More  bool           `json:"more" jsonschema:"true when the limit cut some off: narrow the search"`
	// Building says that documents the reader can open are not in the list yet.
	Building bool `json:"building,omitempty" jsonschema:"true while the list is still being built and may miss some: ask again in a few minutes"`
}

// Listed is List for the API and the MCP tool; links start with origin.
func (x *DecisionIndex) Listed(ctx context.Context, q DecisionQuery, origin string) (DecisionsJSON, error) {
	if q.Status != "" && !slices.Contains(Statuses, q.Status) {
		return DecisionsJSON{}, fmt.Errorf("%w: status is proposed, decided or replaced", pages.ErrInvalid)
	}
	if len([]rune(q.Words)) > maxQueryRunes {
		return DecisionsJSON{}, fmt.Errorf("%w: at most %d characters to search for", pages.ErrInvalid, maxQueryRunes)
	}
	if len(q.Links) > MaxLinks {
		return DecisionsJSON{}, fmt.Errorf("%w: at most %d links", pages.ErrInvalid, MaxLinks)
	}
	building, err := x.CatchUp(ctx, q.Viewer)
	if err != nil {
		return DecisionsJSON{}, err
	}
	list, more, err := x.List(ctx, q)
	if err != nil {
		return DecisionsJSON{}, err
	}
	out := DecisionsJSON{Items: make([]DecisionJSON, len(list)), More: more, Building: building}
	for i, d := range list {
		j := DecisionJSON{PageID: d.Page, PageTitle: d.Title, BlockID: d.Block, Text: d.Text, Status: d.Status, Day: d.Day, DecidedByLost: d.Lost, URL: origin + d.Path()}
		if d.Who != 0 {
			j.DecidedBy = &DecisionPersonJSON{d.Who, d.Name}
		}
		if n := d.Newer; n != nil {
			j.ReplacedBy = &DecisionRefJSON{n.Page, n.Title, n.Block, n.Text, origin + n.Path()}
		}
		out.Items[i] = j
	}
	return out, nil
}

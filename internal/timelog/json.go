package timelog

import (
	"context"
	"time"

	"teampages/internal/auth"
)

// JSON is an entry as the API and the MCP tools give it.
type JSON struct {
	ID        string  `json:"id,omitempty" jsonschema:"missing in someone else's entries, which only they change"`
	Day       string  `json:"day"`
	Hours     float64 `json:"hours"`
	Note      string  `json:"note"`
	Open      bool    `json:"open" jsonschema:"false when the board cannot be opened now; page and card are empty then"`
	PageID    string  `json:"page_id"`
	PageTitle string  `json:"page_title"`
	CardID    string  `json:"card_id"`
	CardTitle string  `json:"card_title" jsonschema:"empty when the card was deleted"`
}

// ClockJSON is a running clock as the API and the MCP tools give it.
type ClockJSON struct {
	ID         string  `json:"id"`
	StartedAt  string  `json:"started_at"`
	Hours      float64 `json:"hours" jsonschema:"how long it has run"`
	NeedsHours bool    `json:"needs_hours" jsonschema:"true when it ran over 12 hours or under 15 minutes: stopping it takes hours then"`
	Open       bool    `json:"open"`
	PageID     string  `json:"page_id"`
	PageTitle  string  `json:"page_title"`
	CardID     string  `json:"card_id"`
	CardTitle  string  `json:"card_title"`
}

// WeekJSON is a person's own week as the API and the MCP tools give it.
type WeekJSON struct {
	Week    string     `json:"week" jsonschema:"the Monday"`
	Total   float64    `json:"total"`
	Entries []JSON     `json:"entries"`
	Partial bool       `json:"partial" jsonschema:"true when there are more entries than these; total counts all"`
	Clock   *ClockJSON `json:"clock,omitempty" jsonschema:"the clock that runs now"`
}

// PersonJSON is what one person wrote down on a board.
type PersonJSON struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	State   string  `json:"state" jsonschema:"member, guest or former"`
	Total   float64 `json:"total"`
	Entries []JSON  `json:"entries"`
}

// ReportJSON is a week of a board, for its owner.
type ReportJSON struct {
	Week    string       `json:"week" jsonschema:"the Monday"`
	PageID  string       `json:"page_id"`
	Total   float64      `json:"total"`
	People  []PersonJSON `json:"people"`
	Partial bool         `json:"partial" jsonschema:"true when there are more entries than these; the totals count all"`
}

// Body is what the API and the MCP tools take to add or change an entry.
type Body struct {
	PageID string   `json:"page_id,omitempty" jsonschema:"the task board"`
	CardID string   `json:"card_id,omitempty" jsonschema:"the card, by its id from tasks_read"`
	Hours  *float64 `json:"hours,omitempty" jsonschema:"0.25 to 24, with at most two decimals"`
	Day    *string  `json:"day,omitempty" jsonschema:"YYYY-MM-DD, not after today; today when left out"`
	Note   *string  `json:"note,omitempty" jsonschema:"at most 300 characters; the owner of the board reads it too"`
}

// JSON gives the entry in the shape of the API.
func (x Entry) JSON() JSON {
	return JSON{x.ID, x.Day, x.Hours.Float(), x.Note, x.Open, x.Page, x.Board, x.Card, x.Title}
}

func list(entries []Entry) []JSON {
	out := make([]JSON, 0, len(entries))
	for _, x := range entries {
		out = append(out, x.JSON())
	}
	return out
}

// JSON gives the clock in the shape of the API; no clock stays nil.
func (c *Clock) JSON() *ClockJSON {
	if c == nil {
		return nil
	}
	return &ClockJSON{c.ID, c.Started.UTC().Format(time.RFC3339), c.Ran.Float(), c.Asks, c.Open, c.Page, c.Board, c.Card, c.Title}
}

// JSON gives the week in the shape of the API.
func (w Week) JSON() WeekJSON {
	return WeekJSON{w.From, w.Total.Float(), list(w.Entries), w.More, w.Clock.JSON()}
}

// JSON gives the report in the shape of the API.
func (r Report) JSON() ReportJSON {
	out := ReportJSON{Week: r.From, PageID: r.Page, Total: r.Total.Float(), People: []PersonJSON{}, Partial: r.More}
	for _, p := range r.People {
		out.People = append(out.People, PersonJSON{p.Person.ID, p.Person.Name, p.Person.State, p.Total.Float(), list(p.Entries)})
	}
	return out
}

func orZero[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// AddFrom is Add for the API and the MCP tools.
func (s *Service) AddFrom(ctx context.Context, u auth.User, b Body) (Entry, error) {
	return s.Add(ctx, u, Input{b.PageID, b.CardID, orZero(b.Hours), orZero(b.Day), orZero(b.Note)})
}

// ChangeFrom is Change for the API and the MCP tools; an entry never moves to another card.
func (s *Service) ChangeFrom(ctx context.Context, u auth.User, id string, b Body) (Entry, error) {
	return s.Change(ctx, u, id, Patch{b.Hours, b.Day, b.Note})
}

// StopFrom is Stop for the API and the MCP tools. Hours that are given always count, a 0 too, which is refused.
func (s *Service) StopFrom(ctx context.Context, u auth.User, id string, b Body) (Entry, error) {
	if b.Hours != nil {
		if _, err := hoursOf(*b.Hours); err != nil {
			return Entry{}, err
		}
	}
	return s.Stop(ctx, u, id, orZero(b.Hours), orZero(b.Note))
}

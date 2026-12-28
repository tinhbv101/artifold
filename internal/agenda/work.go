package agenda

import (
	"context"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
)

// Work is My work as the JSON API and MCP give it.
type Work struct {
	Today    string     `json:"today" jsonschema:"the current day in timezone"`
	Timezone string     `json:"timezone"`
	Items    []WorkItem `json:"items"`
	// Events stand apart from Items, whose kinds existing clients know.
	Events  []teamevents.JSON `json:"events" jsonschema:"events of today and this week the user takes part in"`
	Paths   []paths.JSON      `json:"paths" jsonschema:"reading paths with a step the user can open and has not done, without their steps"`
	Partial bool              `json:"partial" jsonschema:"true when there was too much and the pages changed longest ago were left out"`
}

// WorkItem is one Entry of My work.
type WorkItem struct {
	Kind      string `json:"kind" jsonschema:"card, doc_task, review, approval, read, review_day or reminder"`
	Group     string `json:"group" jsonschema:"overdue, today, week, later or none"`
	Title     string `json:"title"`
	PageID    string `json:"page_id,omitempty"`
	PageTitle string `json:"page_title,omitempty"`
	ID        string `json:"id,omitempty" jsonschema:"card, block, review round, approval request, reading round or reminder id"`
	Day       string `json:"day,omitempty" jsonschema:"YYYY-MM-DD"`
	At        string `json:"at,omitempty" jsonschema:"RFC 3339 time of a reminder"`
	From      string `json:"from,omitempty" jsonschema:"who asks"`
	CanFinish bool   `json:"can_finish,omitempty" jsonschema:"the user may mark it as done"`
	Lost      bool   `json:"lost,omitempty" jsonschema:"a reminder about a page that can no longer be opened"`
	URL       string `json:"url,omitempty"`
}

// Work lists what waits for u with today taken in the named zone, or in the server's when zone is empty; links start with origin.
// Pages to confirm are only for signed-in people: byKey leaves them out.
func (s *Service) Work(ctx context.Context, u auth.User, kind, zone, origin string, byKey bool) (Work, error) {
	loc, ok := s.ServerZone(), true
	if zone != "" {
		loc, ok = Zone(zone)
	}
	if !ok {
		return Work{}, i18n.Wrap(pages.ErrInvalid, "múi giờ không hợp lệ")
	}
	l, err := s.waiting(ctx, u, kind, loc, byKey)
	if err != nil {
		return Work{}, err
	}
	out := Work{Today: l.Today, Timezone: l.Zone, Items: []WorkItem{}, Events: []teamevents.JSON{}, Paths: []paths.JSON{}, Partial: l.Partial}
	for _, e := range l.Entries {
		if e.Event != nil {
			out.Events = append(out.Events, e.Event.JSON(origin))
			continue
		}
		if e.Reading != nil {
			out.Paths = append(out.Paths, e.Reading.JSON(origin))
			continue
		}
		x := WorkItem{Kind: e.Kind, Group: e.Group(l.Today), Title: e.Title, PageID: e.Page, PageTitle: e.PageTitle, ID: e.ID, Day: e.Day, From: e.Detail, CanFinish: e.CanTick, Lost: e.Lost}
		if !e.At.IsZero() {
			x.At = e.At.UTC().Format(time.RFC3339)
		}
		if e.Path != "" {
			x.URL = origin + e.Path
		}
		out.Items = append(out.Items, x)
	}
	return out, nil
}

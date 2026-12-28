package teamevents

import (
	"context"
	"net/url"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// JSON is an Event as the JSON API and MCP give it.
type JSON struct {
	ID          string   `json:"id"`
	Day         string   `json:"day" jsonschema:"names one occurrence: the day it was planned for, YYYY-MM-DD"`
	Title       string   `json:"title"`
	Start       string   `json:"start" jsonschema:"RFC 3339, or YYYY-MM-DD for whole days"`
	End         string   `json:"end" jsonschema:"RFC 3339, or the last day for whole days"`
	AllDay      bool     `json:"all_day,omitempty"`
	Timezone    string   `json:"timezone" jsonschema:"the time zone the event was made in"`
	Place       string   `json:"place,omitempty"`
	Note        string   `json:"note,omitempty"`
	Repeat      *Repeat  `json:"repeat,omitempty"`
	Moved       bool     `json:"moved,omitempty" jsonschema:"this occurrence was moved from its planned time"`
	Remind      int      `json:"remind_minutes,omitempty"`
	Private     bool     `json:"private,omitempty" jsonschema:"only the author and the invited people see it"`
	WorkspaceID int64    `json:"workspace_id,omitempty"`
	Workspace   string   `json:"workspace,omitempty"`
	PageID      string   `json:"page_id,omitempty"`
	PageTitle   string   `json:"page_title,omitempty"`
	Author      string   `json:"author,omitempty"`
	CanEdit     bool     `json:"can_edit"`
	Invited     bool     `json:"invited" jsonschema:"the user takes part"`
	Answer      string   `json:"answer,omitempty" jsonschema:"the user's own answer: yes, no or maybe"`
	People      []Person `json:"people,omitempty" jsonschema:"only when one event is read"`
	URL         string   `json:"url"`
}

// Path is the app path of the occurrence.
func (e Event) Path() string {
	return "/calendar/events/" + url.PathEscape(e.ID) + "?" + url.Values{"day": {e.Day}}.Encode()
}

// JSON renders the occurrence; its link starts with origin.
func (e Event) JSON(origin string) JSON {
	out := JSON{ID: e.ID, Day: e.Day, Title: e.Title, AllDay: e.AllDay, Timezone: e.Zone, Place: e.Place, Note: e.Note, Moved: e.Moved, Remind: e.Remind,
		Private: e.Private, WorkspaceID: e.WorkspaceID, Workspace: e.WorkspaceName, PageID: e.PageID, PageTitle: e.PageTitle, Author: e.Author, CanEdit: e.CanEdit,
		Invited: e.Invited, Answer: e.Answer, People: e.People, URL: origin + e.Path()}
	out.Start, out.End = e.Times()
	if e.Repeat.Every != "" {
		out.Repeat = &e.Repeat
	}
	return out
}

// Times writes the start and the end the way an Input takes them.
func (e Event) Times() (start, end string) {
	if e.AllDay {
		return e.Start.Format(time.DateOnly), e.End.AddDate(0, 0, -1).Format(time.DateOnly)
	}
	return e.Start.In(e.Location()).Format(time.RFC3339), e.End.In(e.Location()).Format(time.RFC3339)
}

// Location is the time zone the event was made in.
func (e Event) Location() *time.Location { return e.rule.loc }

// Over reports whether the occurrence has ended at now.
func (e Event) Over(now time.Time) bool {
	return !e.ends(slot{allDay: e.AllDay, start: e.Start, end: e.End}).After(now)
}

// Body is what the JSON API and MCP take to add or change an event; fields left out keep their value.
type Body struct {
	Title       *string   `json:"title,omitempty"`
	Start       *string   `json:"start,omitempty" jsonschema:"YYYY-MM-DDTHH:MM in timezone, or RFC 3339; YYYY-MM-DD when all_day"`
	End         *string   `json:"end,omitempty" jsonschema:"like start; for all_day the last day, included. With start alone a change keeps the length"`
	AllDay      *bool     `json:"all_day,omitempty"`
	Timezone    *string   `json:"timezone,omitempty" jsonschema:"IANA time zone such as Asia/Ho_Chi_Minh, needed for a new event; a repeating event keeps its clock time there"`
	Place       *string   `json:"place,omitempty" jsonschema:"where, or an http or https address"`
	Note        *string   `json:"note,omitempty" jsonschema:"plain text"`
	WorkspaceID *int64    `json:"workspace_id,omitempty" jsonschema:"a workspace your user belongs to, whose members see the event; 0 for the whole team"`
	Private     *bool     `json:"private,omitempty" jsonschema:"only the author and the invited people see that it exists"`
	PageID      *string   `json:"page_id,omitempty" jsonschema:"a page about it; empty text removes it"`
	People      *[]string `json:"people,omitempty" jsonschema:"e-mail addresses of the invited members; replaces the whole list. The author always takes part"`
	Repeat      *Repeat   `json:"repeat,omitempty" jsonschema:"every is daily, weekly, monthly or empty for once; needs until or times"`
	Remind      *int      `json:"remind_minutes,omitempty" jsonschema:"remind everyone who has not declined this long before the start: 0 for never, 10, 60 or 1440"`
}

// Listing is a range of occurrences as the JSON API and MCP give it.
type Listing struct {
	Items   []JSON `json:"items"`
	Partial bool   `json:"partial" jsonschema:"true when there are more after the last one; ask for a shorter range"`
}

func (s *Service) invited(ctx context.Context, emails *[]string) (*[]int64, error) {
	if emails == nil {
		return nil, nil
	}
	if len(*emails) > MaxPeople {
		return nil, tooManyPeople()
	}
	ids, err := s.IDs(ctx, *emails)
	return &ids, err
}

// CreateFrom is Create for the JSON API and MCP.
func (s *Service) CreateFrom(ctx context.Context, u auth.User, b Body) (Event, error) {
	if u.External {
		return Event{}, pages.ErrNotFound
	}
	people, err := s.invited(ctx, b.People)
	if err != nil {
		return Event{}, err
	}
	var in Input
	set(&in.Title, b.Title)
	set(&in.Start, b.Start)
	set(&in.End, b.End)
	set(&in.AllDay, b.AllDay)
	set(&in.Zone, b.Timezone)
	set(&in.Place, b.Place)
	set(&in.Note, b.Note)
	set(&in.Workspace, b.WorkspaceID)
	set(&in.Private, b.Private)
	set(&in.Page, b.PageID)
	set(&in.People, people)
	set(&in.Repeat, b.Repeat)
	set(&in.Remind, b.Remind)
	return s.Create(ctx, u, in)
}

// UpdateFrom is Update for the JSON API and MCP.
func (s *Service) UpdateFrom(ctx context.Context, u auth.User, id, day, scope string, b Body) (Event, error) {
	if _, err := s.Get(ctx, u, id, day); err != nil {
		return Event{}, err
	}
	people, err := s.invited(ctx, b.People)
	if err != nil {
		return Event{}, err
	}
	return s.Update(ctx, u, id, Change{Day: day, Scope: scope, Title: b.Title, Start: b.Start, End: b.End, AllDay: b.AllDay, Zone: b.Timezone, Place: b.Place, Note: b.Note,
		Workspace: b.WorkspaceID, Private: b.Private, Page: b.PageID, People: people, Repeat: b.Repeat, Remind: b.Remind})
}

// Listing is List for the JSON API and MCP; the days are those of the named zone, or of the server's without one.
func (s *Service) Listing(ctx context.Context, u auth.User, zone, origin string, q Query) (Listing, error) {
	q.Zone = s.d.Now().Location()
	if zone != "" {
		var ok bool
		if q.Zone, ok = Zone(zone); !ok {
			return Listing{}, badZone()
		}
	}
	list, more, err := s.List(ctx, u, q)
	out := Listing{Items: make([]JSON, len(list)), Partial: more}
	for i, e := range list {
		out.Items[i] = e.JSON(origin)
	}
	return out, err
}

package timechoice

import (
	"context"
	"net/url"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// PathOf is the app path of the question id.
func PathOf(id string) string { return notify.TimesPath + "/" + url.PathEscape(id) }

// JSON is a Choice as the JSON API and MCP give it.
type JSON struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	State       string       `json:"state" jsonschema:"open, decided or closed (without a choice)"`
	Timezone    string       `json:"timezone" jsonschema:"the time zone of the author, used for the times here"`
	Minutes     int          `json:"minutes"`
	Slots       []SlotJSON   `json:"slots"`
	Closes      string       `json:"closes" jsonschema:"when the question closes by itself: the start of the last slot, RFC 3339"`
	Place       string       `json:"place,omitempty"`
	Note        string       `json:"note,omitempty"`
	Private     bool         `json:"private,omitempty" jsonschema:"the event will be private"`
	WorkspaceID int64        `json:"workspace_id,omitempty"`
	Workspace   string       `json:"workspace,omitempty"`
	Author      string       `json:"author,omitempty"`
	Asked       bool         `json:"asked" jsonschema:"the user is among the people asked"`
	CanDecide   bool         `json:"can_decide"`
	Answered    int          `json:"answered" jsonschema:"how many people have answered"`
	Total       int          `json:"total" jsonschema:"how many people were asked"`
	Chosen      int          `json:"chosen,omitempty" jsonschema:"the number of the chosen slot"`
	EventID     string       `json:"event_id,omitempty" jsonschema:"the event made from the chosen slot, when the user can see it"`
	People      []PersonJSON `json:"people,omitempty" jsonschema:"only when one question is read"`
	URL         string       `json:"url"`
}

// SlotJSON is a Slot as the JSON API and MCP give it.
type SlotJSON struct {
	Slot   int    `json:"slot" jsonschema:"the number of the slot, from 1"`
	Start  string `json:"start" jsonschema:"RFC 3339"`
	End    string `json:"end" jsonschema:"RFC 3339"`
	Over   bool   `json:"over,omitempty" jsonschema:"the slot has begun, so it can be neither answered nor chosen"`
	Answer string `json:"answer,omitempty" jsonschema:"the user's own answer: yes, maybe or no"`
	Taken  string `json:"taken,omitempty" jsonschema:"for the user alone, when one open question is read: away or busy at that time, or unknown when one of their events cannot be read"`
	Count  *Count `json:"count,omitempty" jsonschema:"only when one question is read"`
}

// Count is how many people gave each answer.
type Count struct {
	Yes   int `json:"yes"`
	Maybe int `json:"maybe"`
	No    int `json:"no"`
}

// PersonJSON is a Person as the JSON API and MCP give it.
type PersonJSON struct {
	Name    string   `json:"name"`
	Email   string   `json:"email"`
	Answers []string `json:"answers" jsonschema:"one word for each slot, in order; empty text while there is no answer"`
	Away    []int    `json:"away,omitempty" jsonschema:"slots during this person's days away; only for a user who may decide"`
}

// JSON renders the question; its link starts with origin.
func (c Choice) JSON(origin string) JSON {
	loc := c.Location()
	at := func(t time.Time) string { return t.In(loc).Format(time.RFC3339) }
	out := JSON{ID: c.ID, Title: c.Title, State: c.State, Timezone: c.Zone, Minutes: c.Minutes, Slots: make([]SlotJSON, len(c.Slots)), Closes: at(c.Closes), Place: c.Place, Note: c.Note,
		Private: c.Private, WorkspaceID: c.WorkspaceID, Workspace: c.WorkspaceName, Author: c.Author, Asked: c.Asked, CanDecide: c.CanDecide, Answered: c.Answered, Total: c.Total,
		Chosen: c.Chosen, EventID: c.EventID, URL: origin + c.Path()}
	for i, s := range c.Slots {
		out.Slots[i] = SlotJSON{Slot: s.N, Start: at(s.Start), End: at(s.End), Over: s.Over, Answer: s.Mine, Taken: s.Taken}
		if c.People != nil {
			out.Slots[i].Count = &Count{s.Yes, s.Maybe, s.No}
		}
	}
	for _, p := range c.People {
		out.People = append(out.People, PersonJSON{p.Name, p.Email, p.Answers, p.Away})
	}
	return out
}

// Body is what the JSON API and MCP take to ask a question.
type Body struct {
	Title       string   `json:"title,omitempty"`
	Timezone    string   `json:"timezone,omitempty" jsonschema:"IANA time zone such as Asia/Ho_Chi_Minh"`
	Minutes     int      `json:"minutes,omitempty" jsonschema:"how long the meeting is, 5 to 1440"`
	Starts      []string `json:"starts,omitempty" jsonschema:"2 to 20 starts, YYYY-MM-DDTHH:MM in timezone or RFC 3339, within the next 366 days"`
	People      []string `json:"people,omitempty" jsonschema:"e-mail addresses of the members to ask, 1 to 200, without the user"`
	Place       string   `json:"place,omitempty"`
	Note        string   `json:"note,omitempty" jsonschema:"plain text"`
	WorkspaceID int64    `json:"workspace_id,omitempty" jsonschema:"the event is seen by the members of this workspace; 0 for the whole team"`
	Private     bool     `json:"private,omitempty" jsonschema:"the event is seen only by the people who take part"`
	Once        string   `json:"once,omitempty" jsonschema:"a random word of the caller: the same question sent again with it gives back the one already asked and tells nobody again"`
}

// Listing is a list of questions as the JSON API and MCP give it.
type Listing struct {
	Items   []JSON `json:"items"`
	Partial bool   `json:"partial" jsonschema:"true when there are more after the last one"`
}

// AskFrom is Ask for the JSON API and MCP.
func (s *Service) AskFrom(ctx context.Context, u auth.User, b Body) (Choice, error) {
	if u.External {
		return Choice{}, pages.ErrNotFound
	}
	if len(b.People) > MaxPeople {
		return Choice{}, badPeople()
	}
	people, err := s.d.Events.IDs(ctx, b.People)
	if err != nil {
		return Choice{}, err
	}
	return s.Ask(ctx, u, Input{Title: b.Title, Place: b.Place, Note: b.Note, Zone: b.Timezone, Minutes: b.Minutes, Starts: b.Starts, Workspace: b.WorkspaceID, Private: b.Private, People: people, Once: b.Once})
}

// Listing is List for the JSON API and MCP.
func (s *Service) Listing(ctx context.Context, u auth.User, origin string) (Listing, error) {
	list, more, err := s.List(ctx, u)
	out := Listing{Items: make([]JSON, len(list)), Partial: more}
	for i, c := range list {
		out.Items[i] = c.JSON(origin)
	}
	return out, err
}

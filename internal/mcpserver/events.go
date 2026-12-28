package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

const (
	eventsDesc = "Read the events of the team calendar: list the occurrences between two days (from and to, at most 366 days and 500 occurrences, the earliest first), or read one by id with its people and their answers." +
		" Only events your user may see: those of the whole team, of the workspaces they belong to, and private ones they made or are invited to. A repeating event gives one item per occurrence; day names the occurrence. Due dates of cards are not here: use my_work."
	eventWriteDesc = "Add an event (title, start, end and timezone), or by id change it, cancel it or answer an invitation. Invited people get a notice, also when the time or place changes and when it is cancelled, so ask your user before you add, move or cancel one." +
		" Any member adds; only the author or an administrator who sees the event changes or cancels it. For a repeating event give day and scope: one (this occurrence only, whose start and end alone can change) or following (this one and all later ones, which become a new event with its own id; occurrences moved or cancelled before stay unless you change the time or the repeat, then they return to the schedule and the invited are told)." +
		" answer holds for every occurrence. Times are HH:MM in the event's time zone. Returns the event as saved, or nothing after cancelling."
)

type EventsIn struct {
	ID       string `json:"id,omitempty" jsonschema:"read this event; leave out to list"`
	Day      string `json:"day,omitempty" jsonschema:"with id: the occurrence of this day; the next one when left out"`
	From     string `json:"from,omitempty" jsonschema:"first day of the list, YYYY-MM-DD"`
	To       string `json:"to,omitempty" jsonschema:"last day of the list, YYYY-MM-DD"`
	Timezone string `json:"timezone,omitempty" jsonschema:"the IANA time zone of from and to; the server's own when left out"`
	PageID   string `json:"page_id,omitempty" jsonschema:"only events linked to this page"`
	Mine     bool   `json:"mine,omitempty" jsonschema:"only what your user takes part in and has not declined"`
}

type EventWriteIn struct {
	ID     string `json:"id,omitempty" jsonschema:"the event to change, cancel or answer; leave out to add one"`
	Day    string `json:"day,omitempty" jsonschema:"for a repeating event: the day of the occurrence, as the events tool gives it"`
	Scope  string `json:"scope,omitempty" jsonschema:"for a repeating event: one or following"`
	Cancel bool   `json:"cancel,omitempty"`
	Answer string `json:"answer,omitempty" jsonschema:"your user's answer: yes, no or maybe"`
	teamevents.Body
}

// WithEvents turns on events and event_write.
func WithEvents(s *teamevents.Service) Option { return func(h *handler) { h.events = s } }

func (h *handler) addEventTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "events", Description: eventsDesc}, h.eventsRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "event_write", Description: eventWriteDesc}, h.eventWrite)
}

func (h *handler) eventsRead(ctx context.Context, req *mcp.CallToolRequest, in EventsIn) (*mcp.CallToolResult, teamevents.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, teamevents.Listing{}, toolErr("events", err)
	}
	var out teamevents.Listing
	if in.ID != "" {
		out, err = h.oneEvent(h.events.Get(ctx, u, in.ID, in.Day))
	} else {
		out, err = h.events.Listing(ctx, u, in.Timezone, h.appOrigin, teamevents.Query{From: in.From, To: in.To, Page: in.PageID, Mine: in.Mine})
	}
	if err != nil {
		return nil, teamevents.Listing{}, toolErr("events", err)
	}
	return nil, out, nil
}

func (h *handler) oneEvent(e teamevents.Event, err error) (teamevents.Listing, error) {
	if err != nil {
		return teamevents.Listing{}, err
	}
	return teamevents.Listing{Items: []teamevents.JSON{e.JSON(h.appOrigin)}}, nil
}

func (h *handler) eventWrite(ctx context.Context, req *mcp.CallToolRequest, in EventWriteIn) (*mcp.CallToolResult, teamevents.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, teamevents.Listing{}, toolErr("event_write", err)
	}
	out := teamevents.Listing{Items: []teamevents.JSON{}}
	changes := in.Body != (teamevents.Body{})
	switch {
	case in.Cancel && (in.ID == "" || in.Answer != "" || changes), in.Answer != "" && (in.ID == "" || changes):
		err = fmt.Errorf("%w: cancel and answer each need an id and nothing else to change", pages.ErrInvalid)
	case in.Cancel:
		err = h.events.Cancel(ctx, u, in.ID, in.Day, in.Scope, nil)
	case in.Answer != "":
		if err = h.events.Answer(ctx, u, in.ID, in.Answer); err == nil {
			out, err = h.oneEvent(h.events.Get(ctx, u, in.ID, in.Day))
		}
	case in.ID == "":
		out, err = h.oneEvent(h.events.CreateFrom(ctx, u, in.Body))
	default:
		out, err = h.oneEvent(h.events.UpdateFrom(ctx, u, in.ID, in.Day, in.Scope, in.Body))
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, teamevents.Listing{}, errors.New("forbidden: only the author or an administrator changes this event, and only invited people answer")
	}
	if err != nil {
		return nil, teamevents.Listing{}, toolErr("event_write", err)
	}
	return nil, out, nil
}

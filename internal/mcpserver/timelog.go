package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
	"teampages/internal/timelog"
)

const (
	timeLogDesc = "Read the hours your user wrote down for cards of task boards in one week, with the clock that runs now." +
		" With page_id it is that board by person instead, for the present owner of the board only; for anyone else it is not found. Hours logged before an administrator handed the board over are left out. Hours are personal: do not copy them into pages, comments or messages unless your user asks."
	timeLogWriteDesc = "Write down hours your user spent on a card of a task board, or run their clock. action: add (page_id, card_id, hours, optional day and note), change (id and what changes) and delete (id) for their own entries;" +
		" start (page_id, card_id), stop (optional id, hours and note) and discard (id) for the clock, of which a person has one. A clock that ran over 12 hours or under 15 minutes is stopped only with hours: ask your user, never guess." +
		" A day holds at most 24 hours and 50 entries, clocks included; a clock that does not fit goes on until it is stopped with the right hours. Stopping a clock that was stopped before with other values is refused and says what was saved." +
		" The time of a clock belongs to the day it was started. It takes the right to edit the board or being an assignee of the card; a locked page takes hours too. The owner of the board, also a later one, sees the hours and the note."
)

type TimeLogIn struct {
	Week   string `json:"week,omitempty" jsonschema:"any day of the week, YYYY-MM-DD; this week when left out"`
	PageID string `json:"page_id,omitempty" jsonschema:"a task board your user owns, to read it by person"`
}

type TimeLogOut struct {
	Own   *timelog.WeekJSON   `json:"own,omitempty"`
	Board *timelog.ReportJSON `json:"board,omitempty"`
}

type TimeLogWriteIn struct {
	Action string `json:"action" jsonschema:"add, change, delete, start, stop or discard"`
	ID     string `json:"id,omitempty" jsonschema:"the entry to change or delete, or the clock to stop or discard"`
	timelog.Body
}

type TimeLogWriteOut struct {
	Entry *timelog.JSON      `json:"entry,omitempty" jsonschema:"the entry as saved"`
	Clock *timelog.ClockJSON `json:"clock,omitempty" jsonschema:"the clock that was started"`
}

// WithTimeLog turns on time_log and time_log_write.
func WithTimeLog(s *timelog.Service) Option { return func(h *handler) { h.hours = s } }

func (h *handler) addTimeLogTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "time_log", Description: timeLogDesc}, h.timeLogRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "time_log_write", Description: timeLogWriteDesc}, h.timeLogWrite)
}

func (h *handler) timeLogRead(ctx context.Context, req *mcp.CallToolRequest, in TimeLogIn) (*mcp.CallToolResult, TimeLogOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TimeLogOut{}, toolErr("time_log", err)
	}
	if in.PageID != "" {
		r, err := h.hours.Board(ctx, u, in.PageID, in.Week)
		if err != nil {
			return nil, TimeLogOut{}, toolErr("time_log", err)
		}
		out := r.JSON()
		return nil, TimeLogOut{Board: &out}, nil
	}
	w, err := h.hours.Week(ctx, u, in.Week)
	if err != nil {
		return nil, TimeLogOut{}, toolErr("time_log", err)
	}
	out := w.JSON()
	return nil, TimeLogOut{Own: &out}, nil
}

func (h *handler) timeLogWrite(ctx context.Context, req *mcp.CallToolRequest, in TimeLogWriteIn) (*mcp.CallToolResult, TimeLogWriteOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TimeLogWriteOut{}, toolErr("time_log_write", err)
	}
	var x timelog.Entry
	var out TimeLogWriteOut
	switch in.Action {
	case "add":
		x, err = h.hours.AddFrom(ctx, u, in.Body)
	case "change":
		x, err = h.hours.ChangeFrom(ctx, u, in.ID, in.Body)
	case "stop":
		x, err = h.hours.StopFrom(ctx, u, in.ID, in.Body)
	case "delete":
		err = h.hours.Delete(ctx, u, in.ID)
	case "discard":
		err = h.hours.Discard(ctx, u, in.ID)
	case "start":
		var c timelog.Clock
		if c, err = h.hours.Start(ctx, u, in.PageID, in.CardID); err == nil {
			out.Clock = c.JSON()
		}
	default:
		err = fmt.Errorf("%w: action must be add, change, delete, start, stop or discard", pages.ErrInvalid)
	}
	if err != nil {
		return nil, TimeLogWriteOut{}, toolErr("time_log_write", err)
	}
	if x.ID != "" {
		saved := x.JSON()
		out.Entry = &saved
	}
	return nil, out, nil
}

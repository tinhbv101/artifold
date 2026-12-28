package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
	"teampages/internal/timeoff"
)

const (
	timeOffDesc = "Read which days members of the team are away, and the team's holidays, from a day on (today when left out), the earliest first." +
		" Look here before you give someone a card, a document task or an invitation for a day: writes never warn that the person is away. There is no reason in it, and you should not ask for one or write one anywhere."
	timeOffWriteDesc = "Add days your user is away (from, to and part), or by id change or delete them. Everyone in the team sees the days, so ask your user first; there is no field for a reason." +
		" Only the person changes their own days; an administrator may enter, change or delete someone else's, and that person gets a notice. With holiday (its name) it is a day off of the whole team instead: administrators add one with from and to, or delete one by id." +
		" Returns the entry as saved, or nothing after deleting and for holidays."
)

type TimeOffIn struct {
	From   string `json:"from,omitempty" jsonschema:"first day, YYYY-MM-DD; today when left out"`
	To     string `json:"to,omitempty" jsonschema:"last day, YYYY-MM-DD; open when left out"`
	Person string `json:"person,omitempty" jsonschema:"only this member, by e-mail address; an administrator may also name someone who left and still has days here"`
}

type TimeOffWriteIn struct {
	ID      int64  `json:"id,omitempty" jsonschema:"the entry, or with holiday the holiday, to change or delete; leave out to add"`
	Delete  bool   `json:"delete,omitempty"`
	Holiday string `json:"holiday,omitempty" jsonschema:"the name of a holiday of the whole team"`
	timeoff.Body
}

// WithTimeOff turns on time_off and time_off_write.
func WithTimeOff(s *timeoff.Service) Option { return func(h *handler) { h.timeOff = s } }

func (h *handler) addTimeOffTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "time_off", Description: timeOffDesc}, h.timeOffRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "time_off_write", Description: timeOffWriteDesc}, h.timeOffWrite)
}

func (h *handler) timeOffRead(ctx context.Context, req *mcp.CallToolRequest, in TimeOffIn) (*mcp.CallToolResult, timeoff.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, timeoff.Listing{}, toolErr("time_off", err)
	}
	out, err := h.timeOff.Listing(ctx, u, in.From, in.To, in.Person)
	if err != nil {
		return nil, timeoff.Listing{}, toolErr("time_off", err)
	}
	return nil, out, nil
}

func (h *handler) timeOffWrite(ctx context.Context, req *mcp.CallToolRequest, in TimeOffWriteIn) (*mcp.CallToolResult, timeoff.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, timeoff.Listing{}, toolErr("time_off_write", err)
	}
	out := timeoff.Listing{Items: []timeoff.JSON{}, Holidays: []timeoff.HolidayJSON{}}
	switch {
	case in.Delete && (in.ID == 0 || in.Body != (timeoff.Body{})), in.Holiday != "" && in.ID != 0 && !in.Delete:
		err = fmt.Errorf("%w: delete needs an id and nothing to change; a holiday is deleted and added again, not changed", pages.ErrInvalid)
	case in.Holiday != "" && in.Delete:
		err = h.timeOff.DeleteHoliday(ctx, u, in.ID)
	case in.Holiday != "":
		err = h.timeOff.AddHoliday(ctx, u, timeoff.Holiday{From: in.From, To: in.To, Name: in.Holiday})
	case in.Delete:
		err = h.timeOff.Delete(ctx, u, in.ID)
	default:
		var e timeoff.Entry
		if e, err = h.timeOff.SaveFrom(ctx, u, in.ID, in.Body); err == nil {
			out.Items = append(out.Items, e.JSON())
		}
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, timeoff.Listing{}, errors.New("forbidden: only the person or an administrator changes days away, and only an administrator changes holidays")
	}
	if err != nil {
		return nil, timeoff.Listing{}, toolErr("time_off_write", err)
	}
	return nil, out, nil
}

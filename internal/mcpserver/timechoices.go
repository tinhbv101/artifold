package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
	"teampages/internal/timechoice"
)

const (
	timeChoicesDesc = "Read the questions about a meeting time your user asked or was asked: without id a list, the open ones first; with id one question with every person's answers." +
		" Nobody else can see a question. taken marks the slots where your user is away or busy, or unknown when one of their events cannot be read; it is about your user alone, so do not pass it on to others."
	timeChoiceWriteDesc = "Ask people which of 2 to 20 times suits them (title, timezone, minutes, starts and people), or by id do one of: answer for your user (answers), choose a slot (decide) or end the question without one (close)." +
		" The people asked get a notice, and a reminder a day before the last slot begins when they have not answered. Only the author, or an administrator who was asked, decides or closes; when the author leaves, the question closes for good unless that administrator can still decide. A slot that has begun can be neither answered nor chosen. Give once when you ask, so that a repeat does not ask twice." +
		" decide makes one event with everyone who still belongs, invites them and cannot be undone, so ask your user before you ask, answer, decide or close. Returns the question as it is now."
)

type TimeChoicesIn struct {
	ID string `json:"id,omitempty" jsonschema:"read this question; leave out to list"`
}

type TimeChoiceWriteIn struct {
	ID      string              `json:"id,omitempty" jsonschema:"the question to answer, decide or close; leave out to ask a new one"`
	Answers []timechoice.Answer `json:"answers,omitempty" jsonschema:"your user's answers, one for every slot that has not begun"`
	Decide  int                 `json:"decide,omitempty" jsonschema:"the number of the slot to choose"`
	Close   bool                `json:"close,omitempty"`
	timechoice.Body
}

// WithTimeChoices turns on time_choices and time_choice_write.
func WithTimeChoices(s *timechoice.Service) Option { return func(h *handler) { h.times = s } }

func (h *handler) addTimeChoiceTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "time_choices", Description: timeChoicesDesc}, h.timeChoices)
	mcp.AddTool(srv, &mcp.Tool{Name: "time_choice_write", Description: timeChoiceWriteDesc}, h.timeChoiceWrite)
}

func (h *handler) oneTimeChoice(c timechoice.Choice, err error) (timechoice.Listing, error) {
	if err != nil {
		return timechoice.Listing{}, err
	}
	return timechoice.Listing{Items: []timechoice.JSON{c.JSON(h.appOrigin)}}, nil
}

func (h *handler) timeChoices(ctx context.Context, req *mcp.CallToolRequest, in TimeChoicesIn) (*mcp.CallToolResult, timechoice.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, timechoice.Listing{}, toolErr("time_choices", err)
	}
	var out timechoice.Listing
	if in.ID != "" {
		out, err = h.oneTimeChoice(h.times.Get(ctx, u, in.ID))
	} else {
		out, err = h.times.Listing(ctx, u, h.appOrigin)
	}
	if err != nil {
		return nil, timechoice.Listing{}, toolErr("time_choices", err)
	}
	return nil, out, nil
}

func (in TimeChoiceWriteIn) valid() bool {
	actions := 0
	for _, asked := range []bool{in.Answers != nil, in.Decide != 0, in.Close} {
		if asked {
			actions++
		}
	}
	if in.ID == "" {
		return actions == 0
	}
	return actions == 1 && reflect.ValueOf(in.Body).IsZero()
}

func (h *handler) timeChoiceWrite(ctx context.Context, req *mcp.CallToolRequest, in TimeChoiceWriteIn) (*mcp.CallToolResult, timechoice.Listing, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, timechoice.Listing{}, toolErr("time_choice_write", err)
	}
	var c timechoice.Choice
	switch {
	case !in.valid():
		err = fmt.Errorf("%w: with an id give exactly one of answers, decide and close; without one ask a new question", pages.ErrInvalid)
	case in.ID == "":
		c, err = h.times.AskFrom(ctx, u, in.Body)
	case in.Decide != 0:
		c, err = h.times.Decide(ctx, u, in.ID, in.Decide)
	default:
		if in.Close {
			err = h.times.Close(ctx, u, in.ID)
		} else {
			err = h.times.Answer(ctx, u, in.ID, in.Answers)
		}
		if err == nil {
			c, err = h.times.Get(ctx, u, in.ID)
		}
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, timechoice.Listing{}, errors.New("forbidden: only the author or an administrator who was asked decides or closes, and only people who were asked answer")
	}
	if err != nil {
		return nil, timechoice.Listing{}, toolErr("time_choice_write", err)
	}
	out, err := h.oneTimeChoice(c, nil)
	return nil, out, err
}

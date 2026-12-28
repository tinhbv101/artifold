package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/paths"
)

const (
	pathsDesc = "Read the reading paths your user can see: without id a list, their own first; with id one path with its steps in order." +
		" A step with open false is a page your user cannot open: nothing else is known about it, so do not guess, and tell them to ask for access from the path's screen. Only the author and those in charge get people, with everyone's progress since they were assigned, and never with a read-only key; it is personal, so do not pass it on to others."
	pathWriteDesc = "Change reading paths. action: add (title and optionally note, workspace_id, steps), edit (id and the fields to change; steps is the whole list in its order, a step that is there by id, a new one by page_id), delete (id)," +
		" assign (id, assign), unassign (id, email), lead (id, leads: the whole list of people in charge next to the author), read and unread (id, step_id: your user's own mark)." +
		" The author and those in charge edit, assign and see progress; the author alone, or an administrator, deletes and names who is in charge; administrators edit the path but see nobody on it." +
		" assign first answers with done false and blocked when some people cannot open some steps: nothing has changed then, a path gives no access. Tell your user, and only if they agree call again with confirm. People who were not on the path get one notice, and one reminder the day before their day. An empty due keeps the day of those on the path already, no_due takes it away." +
		" read is only for a page your user says they have read; it counts on every path of theirs that has the page. A quiz step is done only by passing the quiz. Returns the path as it is now, or nothing after deleting."
)

type PathsIn struct {
	ID string `json:"id,omitempty" jsonschema:"read this path; leave out to list"`
}

type PathWriteIn struct {
	Action string `json:"action" jsonschema:"add, edit, delete, assign, unassign, lead, read or unread"`
	ID     string `json:"id,omitempty"`
	paths.Body
	Assign *paths.AssignBody `json:"assign,omitempty"`
	Email  string            `json:"email,omitempty" jsonschema:"for unassign"`
	Leads  []string          `json:"leads,omitempty" jsonschema:"for lead: e-mail addresses, at most 10; none to leave the author alone in charge"`
	StepID string            `json:"step_id,omitempty" jsonschema:"for read and unread"`
}

// PathsOut is what both tools answer; Assigned only after assign.
type PathsOut struct {
	paths.Listing
	Assigned *paths.Assigned `json:"assigned,omitempty"`
}

// WithPaths turns on paths and path_write.
func WithPaths(s *paths.Service) Option { return func(h *handler) { h.paths = s } }

func (h *handler) addPathTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "paths", Description: pathsDesc}, h.pathsRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "path_write", Description: pathWriteDesc}, h.pathWrite)
}

func (h *handler) onePath(p paths.Path) PathsOut {
	return PathsOut{Listing: paths.Listing{Items: []paths.JSON{p.JSON(h.appOrigin)}}}
}

func (h *handler) pathsRead(ctx context.Context, req *mcp.CallToolRequest, in PathsIn) (*mcp.CallToolResult, PathsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PathsOut{}, toolErr("paths", err)
	}
	var out PathsOut
	if in.ID == "" {
		out.Listing, err = h.paths.Listing(ctx, u, h.appOrigin)
	} else {
		var p paths.Path
		p, err = h.paths.Get(ctx, u, in.ID)
		if readOnlyKey(req) {
			p.People = nil
		}
		out = h.onePath(p)
	}
	if err != nil {
		return nil, PathsOut{}, toolErr("paths", err)
	}
	return nil, out, nil
}

func (h *handler) pathWrite(ctx context.Context, req *mcp.CallToolRequest, in PathWriteIn) (*mcp.CallToolResult, PathsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PathsOut{}, toolErr("path_write", err)
	}
	out, err := h.changePath(ctx, u, in)
	switch {
	case errors.Is(err, pages.ErrForbidden):
		return nil, PathsOut{}, errors.New("forbidden: the author and those in charge edit, assign and see progress, administrators edit, only the author or an administrator deletes, and only someone on the path marks steps as read")
	case err != nil:
		return nil, PathsOut{}, toolErr("path_write", err)
	}
	return nil, out, nil
}

func (h *handler) changePath(ctx context.Context, u auth.User, in PathWriteIn) (PathsOut, error) {
	var p paths.Path
	var done *paths.Assigned
	var err error
	switch in.Action {
	case "add":
		p, err = h.paths.CreateFrom(ctx, u, in.Body)
		in.ID = p.ID
	case "edit":
		_, err = h.paths.UpdateFrom(ctx, u, in.ID, in.Body)
	case "delete":
		return PathsOut{Listing: paths.Listing{Items: []paths.JSON{}}}, h.paths.Delete(ctx, u, in.ID)
	case "assign":
		if in.Assign == nil {
			return PathsOut{}, fmt.Errorf("%w: assign needs assign", pages.ErrInvalid)
		}
		var got paths.Assigned
		got, err = h.paths.AssignFrom(ctx, u, in.ID, *in.Assign)
		done = &got
	case "unassign":
		err = h.paths.RemoveFrom(ctx, u, in.ID, in.Email)
	case "lead":
		err = h.paths.LeadsFrom(ctx, u, in.ID, in.Leads)
	case "read", "unread":
		_, err = h.paths.Tick(ctx, u, in.ID, in.StepID, in.Action == "read")
	default:
		err = fmt.Errorf("%w: action must be add, edit, delete, assign, unassign, lead, read or unread", pages.ErrInvalid)
	}
	if err == nil {
		p, err = h.paths.Get(ctx, u, in.ID)
	}
	out := h.onePath(p)
	out.Assigned = done
	return out, err
}

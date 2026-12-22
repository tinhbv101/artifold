package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

type GroupOut struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Members int    `json:"members" jsonschema:"number of people in the group"`
}

type GroupsOut struct {
	Groups []GroupOut `json:"groups"`
}

type WorkspaceOut struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type WorkspacesOut struct {
	Workspaces []WorkspaceOut `json:"workspaces"`
}

type GroupShareOut struct {
	Group int64  `json:"group"`
	Name  string `json:"name"`
	Role  string `json:"role" jsonschema:"view or edit"`
}

type MoveWorkspaceIn struct {
	ID        string `json:"id" jsonschema:"page id"`
	Workspace int64  `json:"workspace" jsonschema:"workspace id from workspaces, or 0 to take the page out of any workspace"`
	Confirm   string `json:"confirm,omitempty" jsonschema:"the confirm code from the error, only after the user agreed that more people gain access"`
}

const moveWorkspaceDesc = "Move a page you own into a workspace you belong to, or out of any workspace with 0. " +
	"Team access on a page in a workspace reaches only that workspace's members; taking it out opens team access to the whole team, which fails with a confirm code; call again with that code once the user agrees."

func (h *handler) addGroupTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "groups", Description: "List the team's groups (ids for share with group)."}, h.groups)
	mcp.AddTool(srv, &mcp.Tool{Name: "workspaces", Description: "List the workspaces you belong to (ids for move_workspace and list)."}, h.workspaces)
	mcp.AddTool(srv, &mcp.Tool{Name: "move_workspace", Description: moveWorkspaceDesc}, h.moveWorkspace)
}

func (h *handler) groups(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, GroupsOut, error) {
	if _, err := h.user(ctx, req); err != nil {
		return nil, GroupsOut{}, toolErr("groups", err)
	}
	gs, err := h.svc.Groups(ctx)
	if err != nil {
		return nil, GroupsOut{}, toolErr("groups", err)
	}
	out := GroupsOut{Groups: make([]GroupOut, 0, len(gs))}
	for _, g := range gs {
		out.Groups = append(out.Groups, GroupOut{g.ID, g.Name, len(g.Members)})
	}
	return nil, out, nil
}

func (h *handler) workspaces(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, WorkspacesOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, WorkspacesOut{}, toolErr("workspaces", err)
	}
	ws, err := h.svc.Workspaces(ctx, u)
	if err != nil {
		return nil, WorkspacesOut{}, toolErr("workspaces", err)
	}
	out := WorkspacesOut{Workspaces: make([]WorkspaceOut, 0, len(ws))}
	for _, w := range ws {
		out.Workspaces = append(out.Workspaces, WorkspaceOut{w.ID, w.Name})
	}
	return nil, out, nil
}

func (h *handler) moveWorkspace(ctx context.Context, req *mcp.CallToolRequest, in MoveWorkspaceIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, OKOut{}, toolErr("move_workspace", err)
	}
	if err := h.svc.MoveToWorkspace(ctx, u, in.ID, in.Workspace, in.Confirm); err != nil {
		if p, gerr := h.svc.Get(ctx, u, in.ID); gerr == nil && p.MyRole == pages.RoleOwner && errors.Is(err, pages.ErrForbidden) {
			return nil, OKOut{}, errors.New("forbidden: you are not a member of that workspace")
		}
		return nil, OKOut{}, ownerOnly("move_workspace", "move it", err)
	}
	return nil, OKOut{OK: true}, nil
}

func groupSharesOut(gs []pages.GroupShare) []GroupShareOut {
	out := make([]GroupShareOut, 0, len(gs))
	for _, g := range gs {
		out = append(out, GroupShareOut{g.GroupID, g.Name, g.Role.String()})
	}
	return out
}

package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

type PageTreeIn struct {
	Workspace int64  `json:"workspace,omitempty" jsonschema:"only pages in this workspace (ids from workspaces)"`
	Root      string `json:"root,omitempty" jsonschema:"only the subpages below this page"`
}

type TreeNodeOut struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	ParentID      string `json:"parent_id,omitempty" jsonschema:"omitted at the top level and when you cannot open the parent"`
	Depth         int    `json:"depth"`
	Position      int    `json:"position" jsonschema:"order among its siblings, 0 first"`
	InheritAccess bool   `json:"inherit_access,omitempty" jsonschema:"everyone who can open the parent can open this page"`
	HasChildren   bool   `json:"has_children,omitempty"`
	Kind          string `json:"kind,omitempty"`
	Role          string `json:"role" jsonschema:"your role: owner, edit or view"`
}

type PageTreeOut struct {
	Nodes []TreeNodeOut `json:"nodes" jsonschema:"depth-first order: each page is followed by its subpages"`
}

const pageTreeDesc = "The wiki page tree you can see, depth-first: each page with its depth and parent. Pages whose parent you cannot open appear at the top level. Use move with parent_id to nest a page."

func (h *handler) addTreeTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "page_tree", Description: pageTreeDesc}, h.pageTree)
}

func (h *handler) pageTree(ctx context.Context, req *mcp.CallToolRequest, in PageTreeIn) (*mcp.CallToolResult, PageTreeOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PageTreeOut{}, toolErr("page_tree", err)
	}
	nodes, err := h.svc.PageTree(ctx, u, in.Workspace, in.Root)
	if err != nil {
		return nil, PageTreeOut{}, toolErr("page_tree", err)
	}
	out := PageTreeOut{Nodes: make([]TreeNodeOut, 0, len(nodes))}
	for _, n := range nodes {
		p := n.Page
		out.Nodes = append(out.Nodes, TreeNodeOut{ID: p.ID, Title: p.Title, ParentID: p.ParentID, Depth: n.Depth, Position: p.Position,
			InheritAccess: p.InheritAccess, HasChildren: n.HasChildren, Kind: p.LiveKind, Role: p.MyRole.String()})
	}
	return nil, out, nil
}

func audienceErr(err error) (error, bool) {
	var grows *pages.AudienceError
	if !errors.As(err, &grows) {
		return nil, false
	}
	return fmt.Errorf("needs confirm: %s; tell the user, and if they agree call again with confirm: %q", grows.Error(), grows.Hash), true
}

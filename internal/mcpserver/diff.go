package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pagediff"
)

type DiffIn struct {
	ID   string `json:"id" jsonschema:"page id"`
	From string `json:"from" jsonschema:"older side: a version number (plain pages, from versions) or a snapshot id (live pages, from live_history), or current"`
	To   string `json:"to" jsonschema:"newer side, same forms as from"`
}

const diffDesc = "Compare two versions of a page; any member who can view it may. Plain pages: version numbers, giving files added, removed or changed with unified line hunks (op =, -, +; files over 20,000 lines or 2 MB report too_large, binary files only their sizes)." +
	" Live pages: snapshot ids from live_history or current. Docs give changed blocks (added, removed, moved, changed with a word diff), sheets changed tabs and cells (before and after input, formulas in A1 form, at most 2,000 cells)," +
	" whiteboards, designs, task boards and other kinds the records added, removed or changed with a short summary and the changed field names. Comments are never included."

func (h *handler) addDiffTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "diff", Description: diffDesc}, h.diff)
}

func (h *handler) diff(ctx context.Context, req *mcp.CallToolRequest, in DiffIn) (*mcp.CallToolResult, pagediff.Result, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, pagediff.Result{}, toolErr("diff", err)
	}
	res, err := pagediff.Compare(ctx, h.svc, h.boards, u, in.ID, in.From, in.To)
	if err != nil {
		return nil, pagediff.Result{}, historyErr("diff", err)
	}
	return nil, res, nil
}

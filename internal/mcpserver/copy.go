package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const copyDesc = "Copy a page you can open into a new private page of your user: its current files, or its live content as your user sees it. Shares, public links, comments, suggestions, history, attachments, form answers, votes, protected ranges, data sources, automations and webhooks stay behind, and the copy is not locked. Dashboard cards, embeds and relations keep pointing at their source pages. People are taken off tasks and database rows; keep_mine keeps your own user where they are assigned. Nobody is notified."

type CopyIn struct {
	ID       string `json:"id" jsonschema:"id of the page to copy"`
	Title    string `json:"title,omitempty" jsonschema:"title of the copy, at most 200 characters; default: Copy of and the page's title, in your user's language"`
	KeepMine bool   `json:"keep_mine,omitempty" jsonschema:"documents, task boards and databases: keep what is assigned to your user"`
}

func (h *handler) copyPage(ctx context.Context, req *mcp.CallToolRequest, in CopyIn) (*mcp.CallToolResult, PublishOut, error) {
	u, err := h.user(ctx, req)
	if err == nil && in.Title == "" {
		var src pages.Page
		src, err = h.svc.Get(ctx, u, in.ID)
		in.Title = pages.CopyTitle(u.Lang, src.Title)
	}
	if err != nil {
		return nil, PublishOut{}, toolErr("copy", err)
	}
	p, err := h.svc.Copy(ctx, u, in.ID, pages.CopyInput{Title: in.Title, KeepMine: in.KeepMine})
	if err != nil {
		return nil, PublishOut{}, toolErr("copy", err)
	}
	return nil, h.out(p), nil
}

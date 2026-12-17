package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/templates"
)

const templatesDesc = "List the starter templates publish can create a page from: name, title, description and kind (board, sheet or design)." +
	" publish {template: name, title?} makes a new live page holding the template's content; edit it afterwards with the kind's read/write tools."

type TemplatesIn struct{}

type TemplatesOut struct {
	Templates []templates.Template `json:"templates"`
}

func (h *handler) templates(context.Context, *mcp.CallToolRequest, TemplatesIn) (*mcp.CallToolResult, TemplatesOut, error) {
	return nil, TemplatesOut{Templates: templates.List()}, nil
}

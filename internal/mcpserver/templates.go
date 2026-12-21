package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const templatesDesc = "List the starter templates publish can create a page from: name, title, description and kind (board, sheet or design)." +
	" publish {template: name, title?} makes a new live page holding the template's content; edit it afterwards with the kind's read/write tools." +
	" team_templates are pages members saved for the whole team or a workspace you belong to (name team-<n>; kind empty for a plain HTML page);" +
	" fill their {{placeholders}} with publish {template, values: {placeholder: text}}. They never include comments or history."

// WithTeamTemplates lists team templates in templates and lets publish create pages from them.
func WithTeamTemplates(t *templates.Team) Option { return func(h *handler) { h.team = t } }

type TemplatesIn struct{}

type TemplatesOut struct {
	Templates     []templates.Template     `json:"templates"`
	TeamTemplates []templates.TeamTemplate `json:"team_templates,omitempty"`
}

func (h *handler) templates(ctx context.Context, req *mcp.CallToolRequest, _ TemplatesIn) (*mcp.CallToolResult, TemplatesOut, error) {
	out := TemplatesOut{Templates: templates.List()}
	if h.team == nil {
		return nil, out, nil
	}
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TemplatesOut{}, toolErr("templates", err)
	}
	if out.TeamTemplates, err = h.team.List(ctx, u); err != nil {
		return nil, TemplatesOut{}, toolErr("templates", err)
	}
	return nil, out, nil
}

func (h *handler) publishTeam(ctx context.Context, u auth.User, in PublishIn, files int) (*mcp.CallToolResult, PublishOut, error) {
	if files > 0 {
		return nil, PublishOut{}, toolErr("publish", fmt.Errorf("%w: chọn mẫu hoặc tải tệp lên, không dùng cả hai", pages.ErrInvalid))
	}
	p, err := h.team.Create(ctx, u, in.Template, in.Title, in.Values)
	if err != nil {
		return nil, PublishOut{}, toolErr("publish", err)
	}
	return nil, h.out(p), nil
}

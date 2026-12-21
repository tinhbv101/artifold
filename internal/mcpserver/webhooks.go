package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/calfeed"
	"teampages/internal/events"
	"teampages/internal/webhooks"
)

// WithWebhooks adds the webhooks and calendar_feed tools.
func WithWebhooks(hooks *webhooks.Service, cal *calfeed.Service) Option {
	return func(h *handler) { h.hooks, h.cal = hooks, cal }
}

type WebhooksIn struct {
	Action      string            `json:"action" jsonschema:"list, create_incoming, rotate_incoming, resume_incoming, delete_incoming, create_outgoing, delete_outgoing or deliveries"`
	ID          int64             `json:"id,omitempty" jsonschema:"hook id for rotate, resume, delete and deliveries"`
	Kind        string            `json:"kind,omitempty" jsonschema:"deliveries: in or out"`
	PageID      string            `json:"page_id,omitempty" jsonschema:"create_incoming: a sheet or task board you can edit; create_outgoing: a page you can view"`
	Name        string            `json:"name,omitempty" jsonschema:"create_incoming: a label for the hook"`
	Mapping     *webhooks.Mapping `json:"mapping,omitempty" jsonschema:"create_incoming: which payload paths fill which sheet columns or card fields"`
	WorkspaceID int64             `json:"workspace_id,omitempty" jsonschema:"create_outgoing: a workspace you belong to, instead of page_id"`
	URL         string            `json:"url,omitempty" jsonschema:"create_outgoing: https receiver address"`
	Events      []string          `json:"events,omitempty" jsonschema:"create_outgoing: page.created, page.versioned, form.response, review.decided, task.moved"`
}

type WebhooksOut struct {
	IncomingHooks []webhooks.Incoming `json:"incoming,omitempty"`
	OutgoingHooks []webhooks.Outgoing `json:"outgoing,omitempty"`
	Incoming      *webhooks.Incoming  `json:"hook,omitempty"`
	Outgoing      *webhooks.Outgoing  `json:"subscription,omitempty"`
	URL           string              `json:"url,omitempty" jsonschema:"secret incoming address; shown only now"`
	Secret        string              `json:"secret,omitempty" jsonschema:"signing secret of a new subscription; shown only now"`
	Deliveries    []webhooks.Delivery `json:"deliveries,omitempty" jsonschema:"newest first, at most 100"`
	Events        []string            `json:"events,omitempty"`
}

type CalendarIn struct {
	Action       string `json:"action" jsonschema:"status, rotate (turn on or get a new secret URL), set_pinned or revoke"`
	PinnedBoards bool   `json:"pinned_boards,omitempty" jsonschema:"set_pinned: also list every dated card of task boards you pinned"`
}

type CalendarOut struct {
	Feed calfeed.Feed `json:"feed"`
	URL  string       `json:"url,omitempty" jsonschema:"secret ICS address; shown only after rotate"`
}

const (
	webhooksDesc = "Manage your webhooks. Incoming: a secret URL (POST JSON up to 64 KB) that appends a row to a sheet or creates a card on a task board you can edit, acting as you; values are always written as text." +
		" Mapping for a sheet: {tab?, columns:[{col:\"A\", path:\"order.id\"}]}; for a board: {column?, title, desc?, assignee?, due?, labels?} with dotted paths into the payload." +
		" A hook pauses when you lose edit access; resume it after access is back. Outgoing: POSTs signed JSON (ids, titles and URLs only) to an https URL for events on one page or a workspace;" +
		" header X-Artifold-Signature is sha256=HMAC-SHA256(secret, \"<X-Artifold-Timestamp>.<body>\"); reject timestamps older than 5 minutes. Secrets and URLs are shown once."
	calendarDesc = "Manage your private calendar feed (ICS) of task due dates assigned to you, optionally with every dated card of task boards you pinned. Anyone holding the URL can read it; rotate to replace it."
)

func (h *handler) addWebhookTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "webhooks", Description: webhooksDesc}, h.webhooksTool)
	mcp.AddTool(srv, &mcp.Tool{Name: "calendar_feed", Description: calendarDesc}, h.calendarTool)
}

func (h *handler) webhooksTool(ctx context.Context, req *mcp.CallToolRequest, in WebhooksIn) (*mcp.CallToolResult, WebhooksOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, WebhooksOut{}, toolErr("webhooks", err)
	}
	var out WebhooksOut
	switch in.Action {
	case "list":
		if out.IncomingHooks, err = h.hooks.ListIncoming(ctx, u.ID); err == nil {
			out.OutgoingHooks, err = h.hooks.ListOutgoing(ctx, u.ID)
		}
		out.Events = events.Types
	case "create_incoming":
		var m webhooks.Mapping
		if in.Mapping != nil {
			m = *in.Mapping
		}
		var hook webhooks.Incoming
		var tok string
		hook, tok, err = h.hooks.CreateIncoming(ctx, u, in.PageID, in.Name, m)
		out.Incoming, out.URL = &hook, h.hooks.IncomingURL(tok)
	case "rotate_incoming":
		var tok string
		tok, err = h.hooks.RotateIncoming(ctx, u.ID, in.ID)
		out.URL = h.hooks.IncomingURL(tok)
	case "resume_incoming":
		err = h.hooks.ResumeIncoming(ctx, u.ID, in.ID)
	case "delete_incoming":
		err = h.hooks.DeleteIncoming(ctx, u.ID, in.ID)
	case "create_outgoing":
		var sub webhooks.Outgoing
		sub, out.Secret, err = h.hooks.CreateOutgoing(ctx, u, in.PageID, in.WorkspaceID, in.URL, in.Events)
		out.Outgoing = &sub
	case "delete_outgoing":
		err = h.hooks.DeleteOutgoing(ctx, u.ID, in.ID)
	case "deliveries":
		out.Deliveries, err = h.hooks.Deliveries(ctx, u.ID, in.Kind, in.ID)
	default:
		return nil, WebhooksOut{}, fmt.Errorf("unknown action %q", in.Action)
	}
	if err != nil {
		return nil, WebhooksOut{}, toolErr("webhooks", err)
	}
	return nil, out, nil
}

func (h *handler) calendarTool(ctx context.Context, req *mcp.CallToolRequest, in CalendarIn) (*mcp.CallToolResult, CalendarOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, CalendarOut{}, toolErr("calendar_feed", err)
	}
	var out CalendarOut
	switch in.Action {
	case "status":
	case "rotate":
		var tok string
		if tok, err = h.cal.Rotate(ctx, u.ID); err == nil {
			out.URL = h.cal.URL(tok)
		}
	case "set_pinned":
		err = h.cal.SetPinned(ctx, u.ID, in.PinnedBoards)
	case "revoke":
		err = h.cal.Revoke(ctx, u.ID)
	default:
		return nil, CalendarOut{}, fmt.Errorf("unknown action %q", in.Action)
	}
	if err == nil {
		out.Feed, err = h.cal.Feed(ctx, u.ID)
	}
	if err != nil {
		return nil, CalendarOut{}, toolErr("calendar_feed", err)
	}
	return nil, out, nil
}

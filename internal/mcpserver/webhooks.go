package mcpserver

import (
	"context"
	"errors"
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
	Action string `json:"action" jsonschema:"list, resume_incoming, delete_incoming, delete_outgoing or deliveries"`
	ID     int64  `json:"id,omitempty" jsonschema:"hook id for resume, delete and deliveries"`
	Kind   string `json:"kind,omitempty" jsonschema:"deliveries: in or out"`
}

type WebhooksOut struct {
	IncomingHooks []webhooks.Incoming `json:"incoming,omitempty"`
	OutgoingHooks []webhooks.Outgoing `json:"outgoing,omitempty"`
	Deliveries    []webhooks.Delivery `json:"deliveries,omitempty" jsonschema:"newest first, at most 100"`
	Events        []string            `json:"events,omitempty"`
}

type CalendarIn struct {
	Action       string `json:"action" jsonschema:"status, set_pinned or revoke"`
	PinnedBoards bool   `json:"pinned_boards,omitempty" jsonschema:"set_pinned: also list every dated card of task boards you pinned"`
}

type CalendarOut struct {
	Feed calfeed.Feed `json:"feed"`
}

const (
	webhooksDesc = "List your webhooks and their deliveries, resume or delete them. Incoming: a secret URL that appends a row to a sheet or creates a card on a task board you can edit, acting as you." +
		" A hook pauses when you lose edit access; resume it after access is back. Outgoing: POSTs signed JSON to an https URL for events on one page or a workspace;" +
		" header X-Artifold-Signature is sha256=HMAC-SHA256(secret, \"<X-Artifold-Timestamp>.<body>\"); reject timestamps older than 5 minutes." +
		" Creating a webhook or getting a new secret URL needs a signed-in session: send the user to Settings, Webhooks."
	calendarDesc   = "Your private calendar feed (ICS) of task due dates assigned to you, optionally with every dated card of task boards you pinned: see whether it is on, set_pinned or revoke it. Turning it on or replacing its secret URL needs a signed-in session: send the user to Settings."
	sessionOnlyMsg = "this needs a signed-in session, not an API key: ask the user to do it in Settings on the web"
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
	case "create_incoming", "rotate_incoming", "create_outgoing":
		return nil, WebhooksOut{}, errors.New(sessionOnlyMsg)
	case "resume_incoming":
		err = h.hooks.ResumeIncoming(ctx, u.ID, in.ID)
	case "delete_incoming":
		err = h.hooks.DeleteIncoming(ctx, u.ID, in.ID)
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
		return nil, CalendarOut{}, errors.New(sessionOnlyMsg)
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

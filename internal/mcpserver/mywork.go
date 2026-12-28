package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/agenda"
)

const myWorkDesc = "List what is waiting for your user, by day: open cards and document tasks assigned to them, review and approval requests they have to decide, review days they are in charge of, and their own reminders, and apart in events the events of today and this week they take part in, and in paths the reading paths they have not finished. Only pages the user can open now. Pages the user was asked to confirm reading are not listed: only the user sees those, in Artifold. " +
	"Pass timezone so that overdue, today and this week follow the user's day. This tool only reads: finish a card with tasks_write, a document task with doc_write."

type MyWorkIn struct {
	Kind     string `json:"kind,omitempty" jsonschema:"only this kind: card, doc_task, review, approval, review_day, reminder, event or path"`
	Timezone string `json:"timezone,omitempty" jsonschema:"the user's IANA time zone, such as Asia/Ho_Chi_Minh; the server's own when left out"`
}

// WithAgenda turns on my_work.
func WithAgenda(s *agenda.Service) Option { return func(h *handler) { h.agenda = s } }

func (h *handler) addAgendaTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "my_work", Description: myWorkDesc}, h.myWork)
}

func (h *handler) myWork(ctx context.Context, req *mcp.CallToolRequest, in MyWorkIn) (*mcp.CallToolResult, agenda.Work, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, agenda.Work{}, toolErr("my_work", err)
	}
	out, err := h.agenda.Work(ctx, u, in.Kind, in.Timezone, h.appOrigin, true)
	if err != nil {
		return nil, agenda.Work{}, toolErr("my_work", err)
	}
	return nil, out, nil
}

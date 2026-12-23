package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/automations"
)

// WithAutomations adds the automations and automation_write tools.
func WithAutomations(s *automations.Service) Option {
	return func(h *handler) { h.autos = s }
}

type AutomationsIn struct {
	ID int64 `json:"id,omitempty" jsonschema:"a rule id to read with its run log; omit to list your rules"`
}

type AutomationsOut struct {
	Rules    []automations.Rule   `json:"rules,omitempty"`
	Rule     *automations.Rule    `json:"rule,omitempty"`
	Runs     []automations.Run    `json:"runs,omitempty" jsonschema:"newest first, kept 30 days"`
	Triggers []automations.Option `json:"triggers,omitempty"`
	Actions  []automations.Option `json:"actions,omitempty"`
	Fields   []string             `json:"fields,omitempty" jsonschema:"names usable as {{field}} in templates and conditions"`
}

type AutomationWriteIn struct {
	Action string            `json:"action" jsonschema:"create, update, enable, disable or delete"`
	ID     int64             `json:"id,omitempty" jsonschema:"rule id for update, enable, disable and delete"`
	Rule   *automations.Rule `json:"rule,omitempty" jsonschema:"create and update: {name, page_id or workspace_id, trigger, conditions?, actions}"`
}

const (
	automationsDesc     = "List your automation rules (\"khi <trigger> thì <action>\") with the trigger, action and template field names, or read one rule with its run log."
	automationWriteDesc = "Create, update, enable, disable or delete one of your automation rules. A rule belongs to one page (page_id) or workspace (workspace_id) and runs as you with your current access;" +
		" it pauses when you lose access, and enable re-checks it. Trigger: {type: form.response|form.approval|task.created|task.moved|task.assigned|task.due|review.requested|review.decided|page.created|page.versioned|comment|schedule," +
		" keyword (comment), every: daily|weekly, weekday 0-6 (Sunday 0), at \"HH:MM\" (schedule, task.due; Vietnam time)}." +
		" Conditions: [{field, op: equals|contains, value}], all must hold. Actions (1-10): create_card {page_id, column?, title, text?}, move_card {page_id?, card?, column}," +
		" add_label {page_id?, card?, text}, add_tag {page_id?, text}, notify {users: [ids], text, page_id?}, post_channel {channel_id, text}, webhook {webhook_id of your outgoing webhook}," +
		" append_row {page_id, tab?, cells: [{col: \"A\", value}]} (always written as text). Text fields are templates: {{field}} is replaced by the trigger's value, nothing else is evaluated." +
		" Card actions default to the trigger's board and card ({{card_id}}). Changes made by rules never trigger rules; each rule runs at most 50 times an hour."
)

func (h *handler) addAutomationTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "automations", Description: automationsDesc}, h.automationsTool)
	mcp.AddTool(srv, &mcp.Tool{Name: "automation_write", Description: automationWriteDesc}, h.automationWrite)
}

func (h *handler) automationsTool(ctx context.Context, req *mcp.CallToolRequest, in AutomationsIn) (*mcp.CallToolResult, AutomationsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, AutomationsOut{}, toolErr("automations", err)
	}
	out := AutomationsOut{Triggers: automations.Triggers, Actions: automations.Actions, Fields: automations.Fields}
	if in.ID == 0 {
		out.Rules, err = h.autos.List(ctx, u.ID)
	} else {
		var r automations.Rule
		if r, err = h.autos.Get(ctx, u.ID, in.ID); err == nil {
			out.Rule = &r
			out.Runs, err = h.autos.Runs(ctx, u.ID, in.ID)
		}
	}
	if err != nil {
		return nil, AutomationsOut{}, toolErr("automations", err)
	}
	return nil, out, nil
}

func (h *handler) automationWrite(ctx context.Context, req *mcp.CallToolRequest, in AutomationWriteIn) (*mcp.CallToolResult, AutomationsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, AutomationsOut{}, toolErr("automation_write", err)
	}
	var rule automations.Rule
	if in.Rule != nil {
		rule = *in.Rule
	}
	var out AutomationsOut
	switch in.Action {
	case "create":
		rule, err = h.autos.Create(ctx, u, rule)
		out.Rule = &rule
	case "update":
		rule, err = h.autos.Update(ctx, u, in.ID, rule)
		out.Rule = &rule
	case "enable", "disable":
		err = h.autos.SetEnabled(ctx, u, in.ID, in.Action == "enable")
	case "delete":
		err = h.autos.Delete(ctx, u.ID, in.ID)
	default:
		return nil, AutomationsOut{}, fmt.Errorf("unknown action %q", in.Action)
	}
	if err != nil {
		return nil, AutomationsOut{}, toolErr("automation_write", err)
	}
	return nil, out, nil
}

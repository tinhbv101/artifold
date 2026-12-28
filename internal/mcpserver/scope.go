package mcpserver

import (
	"context"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
)

// readTools are the tools a read-scoped key may list and call; any tool not named here changes data.
var readTools = map[string]bool{
	"list": true, "read": true, "templates": true, "comments": true, "versions": true, "sharing": true,
	"notifications": true, "reminders": true, "review_status": true, "site_list": true, "diff": true, "live_history": true,
	"groups": true, "workspaces": true, "automations": true, "export": true,
	"board_read": true, "sheet_read": true, "design_read": true, "doc_read": true, "db_read": true,
	"form_read": true, "tasks_read": true, "dashboard_read": true,
	"page_tree": true, "attachments": true, "approvals": true, "quiz_read": true, "my_work": true, "glossary": true, "events": true, "time_choices": true, "daily_reports": true, "time_off": true, "time_log": true, "goals": true, "decisions": true, "paths": true,
}

func readOnlyKey(req mcp.Request) bool {
	extra := req.GetExtra()
	return extra == nil || extra.TokenInfo == nil || slices.Contains(extra.TokenInfo.Scopes, apikey.ScopeRead)
}

// readScope hides and refuses write tools for read-scoped keys.
func readScope(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if !readOnlyKey(req) {
			return next(ctx, method, req)
		}
		switch r := req.(type) {
		case *mcp.CallToolRequest:
			if !readTools[r.Params.Name] {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
					Text: "this API key is read-only; " + r.Params.Name + " changes data"}}}, nil
			}
		case *mcp.ListToolsRequest:
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if err != nil || !ok {
				return res, err
			}
			out := *list
			out.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(t *mcp.Tool) bool { return !readTools[t.Name] })
			return &out, nil
		}
		return next(ctx, method, req)
	}
}

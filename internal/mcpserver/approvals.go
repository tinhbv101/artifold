package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/live/form"
	"teampages/internal/pages"
)

// WithForms adds the approvals, approval_decide and approval_withdraw tools.
func WithForms(s *form.Service) Option { return func(h *handler) { h.forms = s } }

type ApprovalsIn struct {
	ID int64 `json:"id,omitempty" jsonschema:"a request id to read with its answers, steps, decisions and notes; omit to list"`
}

type ApprovalsOut struct {
	Waiting []form.Request `json:"waiting,omitempty" jsonschema:"requests you can decide now, oldest first"`
	Mine    []form.Request `json:"mine,omitempty" jsonschema:"your own requests, running ones first"`
	Request *form.Request  `json:"request,omitempty"`
}

type ApprovalDecideIn struct {
	ID       int64  `json:"id" jsonschema:"request id"`
	Step     int    `json:"step" jsonschema:"the step you read and decide on; refused when it is no longer open"`
	Decision string `json:"decision" jsonschema:"approved or refused"`
	Note     string `json:"note,omitempty" jsonschema:"message shown with the decision"`
}

type ApprovalWithdrawIn struct {
	ID int64 `json:"id" jsonschema:"request id"`
}

const (
	approvalsDesc = "List form responses waiting for your approval and your own requests, or read one request with the answers exactly as they were sent." +
		" A form's owner sets its approval steps on the web."
	approvalDecideDesc = "Approve or refuse a request on its open step, as an approver named on it. Read the request first and get the person's explicit decision. A refusal ends the request;" +
		" the last approval approves it. The submitter is told the result."
	approvalWithdrawDesc = "Withdraw your own request while it is running."
)

func (h *handler) addApprovalTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "approvals", Description: approvalsDesc}, h.approvals)
	mcp.AddTool(srv, &mcp.Tool{Name: "approval_decide", Description: approvalDecideDesc}, h.approvalDecide)
	mcp.AddTool(srv, &mcp.Tool{Name: "approval_withdraw", Description: approvalWithdrawDesc}, h.approvalWithdraw)
}

func (h *handler) approvals(ctx context.Context, req *mcp.CallToolRequest, in ApprovalsIn) (*mcp.CallToolResult, ApprovalsOut, error) {
	u, err := h.user(ctx, req)
	var out ApprovalsOut
	switch {
	case err != nil:
	case in.ID != 0:
		var r form.Request
		r, err = h.forms.Request(ctx, u, in.ID)
		out.Request = &r
	default:
		if out.Waiting, err = h.forms.Waiting(ctx, u); err == nil {
			out.Mine, err = h.forms.Mine(ctx, u)
		}
	}
	if err != nil {
		return nil, ApprovalsOut{}, toolErr("approvals", err)
	}
	return nil, out, nil
}

func (h *handler) approvalDecide(ctx context.Context, req *mcp.CallToolRequest, in ApprovalDecideIn) (*mcp.CallToolResult, ApprovalsOut, error) {
	return h.approvalChange(ctx, req, "approval_decide", in.ID, func(u auth.User) (form.Request, error) {
		return h.forms.Decide(ctx, u, in.ID, in.Step, in.Decision, in.Note)
	})
}

func (h *handler) approvalWithdraw(ctx context.Context, req *mcp.CallToolRequest, in ApprovalWithdrawIn) (*mcp.CallToolResult, ApprovalsOut, error) {
	return h.approvalChange(ctx, req, "approval_withdraw", in.ID, func(u auth.User) (form.Request, error) {
		return h.forms.Withdraw(ctx, u, in.ID)
	})
}

func (h *handler) approvalChange(ctx context.Context, req *mcp.CallToolRequest, tool string, id int64, do func(auth.User) (form.Request, error)) (*mcp.CallToolResult, ApprovalsOut, error) {
	u, err := h.user(ctx, req)
	var r form.Request
	if err == nil {
		r, err = do(u)
	}
	if errors.Is(err, form.ErrStepClosed) {
		if r, err = h.forms.Request(ctx, u, id); err == nil {
			return nil, ApprovalsOut{}, fmt.Errorf("conflict: that step is not open; the request is %s at step %d of %d", r.Status, r.Step, r.StepCount)
		}
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, ApprovalsOut{}, errors.New("forbidden: only a person this request waits for can do that")
	}
	if err != nil {
		return nil, ApprovalsOut{}, toolErr(tool, err)
	}
	return nil, ApprovalsOut{Request: &r}, nil
}

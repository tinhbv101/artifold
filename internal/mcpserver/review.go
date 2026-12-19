package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

type ReviewStatusIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type ReviewRequestIn struct {
	ID        string   `json:"id" jsonschema:"page id"`
	Reviewers []string `json:"reviewers" jsonschema:"1-5 emails of members who can view the page, not yourself"`
	Note      string   `json:"note,omitempty" jsonschema:"message to the reviewers"`
}

type ReviewDecideIn struct {
	ID       string `json:"id" jsonschema:"page id"`
	Decision string `json:"decision" jsonschema:"approved or changes"`
	Note     string `json:"note,omitempty" jsonschema:"comment for the requester; required with changes"`
}

type ReviewerOut struct {
	Email     string `json:"email"`
	Name      string `json:"name,omitempty"`
	Decision  string `json:"decision" jsonschema:"pending, approved or changes"`
	Note      string `json:"note,omitempty"`
	DecidedAt string `json:"decided_at,omitempty"`
}

type ReviewRoundOut struct {
	Round     int           `json:"round"`
	Requester string        `json:"requester" jsonschema:"requester email"`
	Note      string        `json:"note,omitempty"`
	Status    string        `json:"status"`
	CreatedAt string        `json:"created_at"`
	Reviewers []ReviewerOut `json:"reviewers"`
}

type ReviewOut struct {
	Status     string           `json:"status" jsonschema:"draft (never requested), pending, changes or approved; from the latest round"`
	CanRequest bool             `json:"can_request"`
	CanDecide  bool             `json:"can_decide" jsonschema:"you are a reviewer on the latest round"`
	Rounds     []ReviewRoundOut `json:"rounds" jsonschema:"newest first"`
}

const (
	reviewStatusDesc  = "Read a page's review status and history (rounds, reviewers, decisions and notes). Anyone who can view the page may read."
	reviewRequestDesc = "Ask 1-5 members who can view a page to review it (edit access needed). Each request starts a new round; reviewers are notified. Status becomes pending."
	reviewDecideDesc  = "Approve a page or request changes as a reviewer named on its latest round. The requester is notified. Status: changes if any reviewer asked for changes, else pending until all approve, then approved."
)

func (h *handler) addReviewTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "review_status", Description: reviewStatusDesc}, h.reviewStatus)
	mcp.AddTool(srv, &mcp.Tool{Name: "review_request", Description: reviewRequestDesc}, h.reviewRequest)
	mcp.AddTool(srv, &mcp.Tool{Name: "review_decide", Description: reviewDecideDesc}, h.reviewDecide)
}

func reviewOut(r pages.Review) ReviewOut {
	out := ReviewOut{Status: r.Status, CanRequest: r.CanRequest, CanDecide: r.CanDecide, Rounds: []ReviewRoundOut{}}
	for _, rd := range r.Rounds {
		ro := ReviewRoundOut{Round: rd.Round, Requester: rd.RequesterEmail, Note: rd.Note, Status: rd.Status,
			CreatedAt: rfc3339(rd.CreatedAt), Reviewers: []ReviewerOut{}}
		for _, v := range rd.Reviewers {
			vo := ReviewerOut{Email: v.Email, Name: v.Name, Decision: v.Decision, Note: v.Note}
			if v.DecidedAt != nil {
				vo.DecidedAt = rfc3339(*v.DecidedAt)
			}
			ro.Reviewers = append(ro.Reviewers, vo)
		}
		out.Rounds = append(out.Rounds, ro)
	}
	return out
}

func (h *handler) reviewStatus(ctx context.Context, req *mcp.CallToolRequest, in ReviewStatusIn) (*mcp.CallToolResult, ReviewOut, error) {
	u, err := h.user(ctx, req)
	var r pages.Review
	if err == nil {
		r, err = h.svc.ReviewOf(ctx, u, in.ID)
	}
	if err != nil {
		return nil, ReviewOut{}, toolErr("review_status", err)
	}
	return nil, reviewOut(r), nil
}

func (h *handler) reviewRequest(ctx context.Context, req *mcp.CallToolRequest, in ReviewRequestIn) (*mcp.CallToolResult, ReviewOut, error) {
	u, err := h.user(ctx, req)
	var r pages.Review
	if err == nil {
		r, err = h.svc.RequestReview(ctx, u, in.ID, in.Reviewers, in.Note)
	}
	if err != nil {
		return nil, ReviewOut{}, toolErr("review_request", err)
	}
	return nil, reviewOut(r), nil
}

func (h *handler) reviewDecide(ctx context.Context, req *mcp.CallToolRequest, in ReviewDecideIn) (*mcp.CallToolResult, ReviewOut, error) {
	u, err := h.user(ctx, req)
	var r pages.Review
	if err == nil {
		r, err = h.svc.DecideReview(ctx, u, in.ID, in.Decision, in.Note)
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, ReviewOut{}, errors.New("forbidden: only a reviewer named on the latest round can decide")
	}
	if err != nil {
		return nil, ReviewOut{}, toolErr("review_decide", err)
	}
	return nil, reviewOut(r), nil
}

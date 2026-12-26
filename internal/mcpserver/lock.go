package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const lockDesc = "Lock a page (locked: true) so that nobody, its owner included, changes its content until it is unlocked (locked: false). The owner may, and an editor when the owner allows it; an editor unlocks only their own lock. Comments, reactions, sharing and reviews go on. editors_too (owner only) allows or forbids editors to lock this page. Every write to a locked page answers that it is locked: ask the user before unlocking one."

type LockIn struct {
	ID         string `json:"id" jsonschema:"page id"`
	Locked     *bool  `json:"locked,omitempty" jsonschema:"true locks the page, false unlocks it; omit to leave it as it is"`
	EditorsToo *bool  `json:"editors_too,omitempty" jsonschema:"owner only: whether editors may lock this page"`
}

type LockOut struct {
	Locked     bool   `json:"locked"`
	LockedBy   string `json:"locked_by,omitempty"`
	LockedAt   string `json:"locked_at,omitempty" jsonschema:"RFC 3339 time"`
	EditorsToo bool   `json:"editors_too"`
}

func (h *handler) lock(ctx context.Context, req *mcp.CallToolRequest, in LockIn) (*mcp.CallToolResult, LockOut, error) {
	u, err := h.user(ctx, req)
	if err == nil && in.EditorsToo != nil {
		err = h.svc.SetEditorsLock(ctx, u, in.ID, *in.EditorsToo)
	}
	if err == nil && in.Locked != nil {
		set := h.svc.Unlock
		if *in.Locked {
			set = h.svc.Lock
		}
		err = set(ctx, u, in.ID)
	}
	var p pages.Page
	if err == nil {
		p, err = h.svc.Get(ctx, u, in.ID)
	}
	if err != nil {
		return nil, LockOut{}, ownerOnly("lock", "do that, or an editor the owner allows, who unlocks only their own lock", err)
	}
	out := LockOut{Locked: p.LockedAt != nil, LockedBy: p.LockedBy, EditorsToo: p.EditorsLock}
	if out.Locked {
		out.LockedAt = rfc3339(*p.LockedAt)
	}
	return nil, out, nil
}

package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
)

type SnapshotOut struct {
	ID      int64  `json:"id" jsonschema:"snapshot id, for live_restore"`
	At      string `json:"at" jsonschema:"RFC 3339 time it was taken"`
	Author  string `json:"author" jsonschema:"who last edited the page before it; empty for the system"`
	Reason  string `json:"reason" jsonschema:"auto (every 10 minutes while edited), batch (before a large write), checkpoint (before an import) or restore (before a restore)"`
	Records int    `json:"records"`
}

type LiveHistoryOut struct {
	Snapshots []SnapshotOut `json:"snapshots" jsonschema:"newest first"`
}

type LiveRestoreIn struct {
	ID       string `json:"id" jsonschema:"page id"`
	Snapshot int64  `json:"snapshot" jsonschema:"snapshot id from live_history"`
	Confirm  string `json:"confirm,omitempty" jsonschema:"only after a needs confirm answer and the user's yes: the value it gave"`
	// ClearVotes restores also the polls that people have voted in since; without it they are kept as they are.
	ClearVotes bool `json:"clear_votes,omitempty" jsonschema:"documents: also restores polls that have votes and deletes votes that no longer fit; only when the user agreed. Without it such polls are kept as they are and named in kept_polls"`
}

type LiveRestoreOut struct {
	Seq       int64    `json:"seq" jsonschema:"page version after the restore"`
	KeptPolls []string `json:"kept_polls,omitempty" jsonschema:"questions of polls left as they are because people have voted"`
}

const liveHistoryDesc = "List the saved snapshots of a live page (whiteboard, sheet or design), newest first. One is kept at most every 10 minutes while the page is edited, and before large writes, imports and restores; at most 50 per page: up to 20 kept as one a day for days older than 24 hours, the rest the most recent. A restore by the same person on the same page is allowed once every 30 seconds. Any member who can view the page may list."

const liveRestoreDesc = "Restore a live page to a snapshot from live_history (edit access needed). It lands as one change under your name that everyone watching sees at once; the current state is saved first, so a restore can be undone by restoring that snapshot. Comments are not changed. On a dashboard that is already public, a snapshot that would show data of more source pages answers needs confirm and names them; call again with that confirm once the user agrees."

func (h *handler) addHistoryTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "live_history", Description: liveHistoryDesc}, h.liveHistory)
	mcp.AddTool(srv, &mcp.Tool{Name: "live_restore", Description: liveRestoreDesc}, h.liveRestore)
}

func historyErr(tool string, err error) error {
	switch {
	case errors.Is(err, live.ErrNotLive):
		return errors.New("not a live page: snapshots exist only for whiteboard, sheet and design pages")
	case errors.Is(err, live.ErrLimit), errors.Is(err, live.ErrRate), errors.As(err, new(*live.RefusedError)):
		return err
	}
	return toolErr(tool, err)
}

func (h *handler) liveHistory(ctx context.Context, req *mcp.CallToolRequest, in IDIn) (*mcp.CallToolResult, LiveHistoryOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, LiveHistoryOut{}, toolErr("live_history", err)
	}
	snaps, err := h.boards.History(ctx, u.ID, in.ID)
	if err != nil {
		return nil, LiveHistoryOut{}, historyErr("live_history", err)
	}
	out := LiveHistoryOut{Snapshots: make([]SnapshotOut, 0, len(snaps))}
	for _, s := range snaps {
		out.Snapshots = append(out.Snapshots, SnapshotOut{s.ID, rfc3339(s.At), s.Author, s.Reason, s.Records})
	}
	return nil, out, nil
}

func (h *handler) liveRestore(ctx context.Context, req *mcp.CallToolRequest, in LiveRestoreIn) (*mcp.CallToolResult, LiveRestoreOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, LiveRestoreOut{}, toolErr("live_restore", err)
	}
	if err := dashboard.ConfirmChange(ctx, h.boards, h.svc, u, in.ID, in.Confirm, dashboard.RestoredFrom(ctx, h.boards, u, in.Snapshot)); err != nil {
		return nil, LiveRestoreOut{}, historyErr("live_restore", err)
	}
	done, err := h.boards.Restore(doc.ForTool(ctx, in.ClearVotes, nil), u.ID, in.ID, in.Snapshot)
	if err != nil {
		return nil, LiveRestoreOut{}, historyErr("live_restore", err)
	}
	if h.polls != nil && in.ClearVotes {
		h.polls.Cleared(in.ID)
	}
	return nil, LiveRestoreOut{Seq: done.Seq, KeptPolls: done.Kept}, nil
}

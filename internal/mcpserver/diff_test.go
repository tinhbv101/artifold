package mcpserver

import (
	"fmt"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pagediff"
)

func TestDiffTool(t *testing.T) {
	e := newEnv(t)
	_, oKey := e.user(t, "a@example.com")
	_, sKey := e.user(t, "stranger@example.com")
	os := e.session(t, oKey)
	var plain PublishOut
	mustCall(t, os, "publish", PublishIn{Title: "P", Files: site("một\nhai\n")}, &plain)
	mustCall(t, os, "update", UpdateIn{ID: plain.ID, BaseVersion: 1, Files: site("một\nba\n")}, nil)
	var got pagediff.Result
	mustCall(t, os, "diff", DiffIn{ID: plain.ID, From: "1", To: "current"}, &got)
	if got.Kind != "plain" || len(got.Files) != 1 || len(got.Files[0].Hunks) != 1 || len(got.Files[0].Hunks[0].Lines) != 3 {
		t.Fatalf("plain diff = %+v", got)
	}
	if msg := call(t, e.session(t, sKey), "diff", DiffIn{ID: plain.ID, From: "1", To: "2"}, nil); !strings.Contains(msg, "not found") {
		t.Fatalf("stranger = %q", msg)
	}
	if msg := call(t, os, "diff", DiffIn{ID: plain.ID, From: "x", To: "2"}, nil); !strings.Contains(msg, "invalid") {
		t.Fatalf("bad from = %q", msg)
	}

	var board PublishOut
	mustCall(t, os, "publish", PublishIn{Title: "B", Files: []FileIn{
		{Path: "index.html", Content: `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`},
	}}, &board)
	el := func(id string) BoardOp {
		return BoardOp{Op: "set", Coll: "elements", ID: id, Data: map[string]any{"type": "text", "x": 0, "y": 0, "text": "Ghi chú " + id}}
	}
	mustCall(t, os, "board_write", BoardWriteIn{ID: board.ID, Ops: []BoardOp{el("keep")}}, nil)
	var many []BoardOp
	for i := range live.BigBatch + 1 {
		many = append(many, el(fmt.Sprintf("n%d", i)))
	}
	mustCall(t, os, "board_write", BoardWriteIn{ID: board.ID, Ops: many}, nil)
	var h LiveHistoryOut
	mustCall(t, os, "live_history", IDIn{ID: board.ID}, &h)
	var bd pagediff.Result
	mustCall(t, os, "diff", DiffIn{ID: board.ID, From: fmt.Sprint(h.Snapshots[0].ID), To: "current"}, &bd)
	if bd.Kind != "board" || len(bd.Records) != live.BigBatch+1 || bd.Records[0].Status != "added" || !strings.HasPrefix(bd.Records[0].Summary, "Ghi chú n") {
		t.Fatalf("board diff = %+v", bd)
	}
}

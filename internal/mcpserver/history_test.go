package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestLiveHistoryTools(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	var pub PublishOut
	os := e.session(t, oKey)
	mustCall(t, os, "publish", PublishIn{Title: "B", Files: []FileIn{
		{Path: "index.html", Content: `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`},
	}}, &pub)
	if err := e.pages.SetShare(context.Background(), owner, pub.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	el := func(id string) BoardOp {
		return BoardOp{Op: "set", Coll: "elements", ID: id, Data: map[string]any{"type": "text", "x": 0, "y": 0, "text": id}}
	}
	mustCall(t, os, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{el("keep")}}, nil)
	var many []BoardOp
	for i := range live.BigBatch + 1 {
		many = append(many, el(fmt.Sprintf("n%d", i)))
	}
	mustCall(t, os, "board_write", BoardWriteIn{ID: pub.ID, Ops: many}, nil)

	vs := e.session(t, vKey)
	var h LiveHistoryOut
	mustCall(t, vs, "live_history", IDIn{ID: pub.ID}, &h)
	if len(h.Snapshots) != 1 || h.Snapshots[0].Reason != "batch" || h.Snapshots[0].Author != "a@example.com" || h.Snapshots[0].Records != 1 {
		t.Fatalf("live_history = %+v", h)
	}
	in := LiveRestoreIn{ID: pub.ID, Snapshot: h.Snapshots[0].ID}
	if msg := call(t, vs, "live_restore", in, nil); !strings.Contains(msg, "forbidden") {
		t.Fatalf("viewer restore = %q", msg)
	}
	var out BoardWriteOut
	mustCall(t, os, "live_restore", in, &out)
	var rd BoardReadOut
	mustCall(t, os, "board_read", BoardReadIn{ID: pub.ID}, &rd)
	if rd.Seq != out.Seq || len(rd.Elements) != 1 || rd.Elements[0]["id"] != "keep" {
		t.Fatalf("after restore = %+v", rd)
	}
	var plain PublishOut
	mustCall(t, os, "publish", PublishIn{Title: "P", Files: site("x")}, &plain)
	if msg := call(t, os, "live_history", IDIn{ID: plain.ID}, nil); !strings.Contains(msg, "not a live page") {
		t.Fatalf("plain page = %q", msg)
	}
}

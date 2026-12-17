package mcpserver

import (
	"strings"
	"testing"
)

func TestBoardCommentsThroughMCP(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	s := e.session(t, key)
	var pub PublishOut
	mustCall(t, s, "publish", PublishIn{Title: "B", Files: []FileIn{
		{Path: "index.html", Content: `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`},
	}}, &pub)
	cm := func(id string, data map[string]any) BoardOp {
		return BoardOp{Op: "set", Coll: "comments", ID: id, Data: data}
	}
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "set", Coll: "elements", ID: "e1", Data: map[string]any{"type": "shape", "x": 0, "y": 0}},
		cm("c1", map[string]any{"x": 0.5, "y": 0.5, "el": "e1", "text": "Đổi màu"}),
		cm("c2", map[string]any{"x": 10, "y": 20, "text": "Xong rồi"}),
		cm("r1", map[string]any{"parent": "c1", "text": "Ok"}),
	}}, nil)
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{{Op: "patch", Coll: "comments", ID: "c2", Fields: map[string]any{"resolved": 1}}}}, nil)
	var rd BoardReadOut
	mustCall(t, s, "board_read", BoardReadIn{ID: pub.ID}, &rd)
	if len(rd.Elements) != 1 || len(rd.Threads) != 1 {
		t.Fatalf("board_read = %+v", rd)
	}
	th := rd.Threads[0]
	if th.ID != "c1" || th.El != "e1" || th.Text != "Đổi màu" || th.By != "a@example.com" || len(th.Replies) != 1 || th.Replies[0].Text != "Ok" {
		t.Fatalf("thread = %+v", th)
	}
	if msg := call(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{{Op: "delete", Coll: "comments", ID: "c1"}}}, nil); !strings.Contains(msg, "gone") {
		t.Fatalf("hard delete = %q", msg)
	}
}

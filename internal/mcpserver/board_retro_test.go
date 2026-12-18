package mcpserver

import (
	"strconv"
	"strings"
	"testing"
)

func TestBoardReadVoteResults(t *testing.T) {
	e := newEnv(t)
	u, key := e.user(t, "a@example.com")
	s := e.session(t, key)
	var pub PublishOut
	mustCall(t, s, "publish", PublishIn{Title: "B", Files: []FileIn{
		{Path: "index.html", Content: `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`},
	}}, &pub)
	mine := "u" + strconv.FormatInt(u.ID, 10)
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "set", Coll: "elements", ID: "e1", Data: map[string]any{"type": "shape", "x": 0, "y": 0, "text": "Họp ngắn hơn"}},
		{Op: "set", Coll: "elements", ID: "e2", Data: map[string]any{"type": "shape", "x": 200, "y": 0, "text": "Ít bug hơn"}},
		{Op: "set", Coll: "retro", ID: "board", Data: map[string]any{"round": "r1", "votes": 3, "open": 1}},
	}}, nil)
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "set", Coll: "votes", ID: mine, Data: map[string]any{"round": "r1", "items": map[string]any{"e2": 2, "e1": 1}}},
	}}, nil)
	var open BoardReadOut
	mustCall(t, s, "board_read", BoardReadIn{ID: pub.ID}, &open)
	if open.Retro == nil || open.Retro.Round != "r1" || !open.Retro.Open || open.Retro.Voters != 1 || len(open.Retro.Results) != 0 {
		t.Fatalf("totals shown before reveal: %+v", open.Retro)
	}
	if mv := open.Retro.MyVotes; len(mv) != 2 || mv["e2"] != 2 || mv["e1"] != 1 {
		t.Fatalf("my votes = %+v", mv)
	}
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "patch", Coll: "retro", ID: "board", Fields: map[string]any{"open": nil, "revealed": 1}},
	}}, nil)
	var rd BoardReadOut
	mustCall(t, s, "board_read", BoardReadIn{ID: pub.ID}, &rd)
	if rd.Retro == nil || !rd.Retro.Revealed || rd.Retro.Voters != 1 || len(rd.Retro.Results) != 2 {
		t.Fatalf("retro after reveal = %+v", rd.Retro)
	}
	if r := rd.Retro.Results[0]; r.ID != "e2" || r.Votes != 2 || r.Text != "Ít bug hơn" {
		t.Fatalf("top result = %+v", r)
	}
	mustCall(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "patch", Coll: "retro", ID: "board", Fields: map[string]any{"open": 1, "revealed": nil}},
	}}, nil)
	if msg := call(t, s, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{
		{Op: "set", Coll: "votes", ID: "u999", Data: map[string]any{"round": "r1", "items": map[string]any{"e1": 1}}},
	}}, nil); !strings.Contains(msg, "chính mình") {
		t.Fatalf("vote as another = %q", msg)
	}
}

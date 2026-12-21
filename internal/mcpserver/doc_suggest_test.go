package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"teampages/internal/live"
)

func TestDocSuggestionsReadAcceptReject(t *testing.T) {
	e := newEnv(t)
	edKey, vKey, id := docPage(t, e, `{"markdown":"Xin chào"}`)
	es, vs := e.session(t, edKey), e.session(t, vKey)
	blk := docRead(t, es, id).Blocks[0].ID
	runs := `[{"t":"Xin "},{"t":"chào","s":"s2","k":"-","u":9,"n":"An","w":5},{"t":" bạn","s":"s1","k":"+","u":9,"n":"An","w":5}]`
	_, err := e.boards.EditAsSystem(context.Background(), id, "doc", 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "blocks", ID: blk, Fields: map[string]json.RawMessage{"runs": json.RawMessage(runs)}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rd := docRead(t, vs, id)
	if rd.Markdown != "Xin chào\n" || rd.Blocks[0].Text != "Xin chào" || len(rd.Suggestions) != 2 || rd.Suggestions[0].ID != "s2" || rd.Suggestions[1].Inserted != " bạn" {
		t.Fatalf("read = %+v", rd)
	}
	if err := call(t, vs, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Accept: "s1"}}}, nil); err == "" {
		t.Error("viewer accepted a suggestion")
	}
	if err := call(t, es, "doc_write", DocWriteIn{ID: id, Ops: []DocOp{{Accept: "nope"}}}, nil); err == "" {
		t.Error("unknown suggestion accepted")
	}
	docWrite(t, es, id, DocOp{Accept: "s1"})
	rd = docRead(t, es, id)
	if rd.Blocks[0].Text != "Xin chào bạn" || len(rd.Suggestions) != 1 {
		t.Fatalf("after accept = %+v", rd)
	}
	docWrite(t, es, id, DocOp{Reject: "all"})
	rd = docRead(t, es, id)
	if rd.Blocks[0].Text != "Xin chào bạn" || len(rd.Suggestions) != 0 {
		t.Fatalf("after reject all = %+v", rd)
	}
}

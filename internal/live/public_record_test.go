package live

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func redactSecret(r Record) Record {
	if !strings.Contains(string(r.Data), "secret") {
		return r
	}
	return Record{Coll: r.Coll, ID: r.ID, Seq: r.Seq, Data: json.RawMessage(`{"t":"public"}`)}
}

func TestPublicRecordTransformsEveryPublicPath(t *testing.T) {
	e := newHTTPEnv(t)
	board := Board
	board.Validate, board.Colls, board.PublicRecord = nil, nil, redactSecret
	board.Text = func(recs []Record) string {
		var b strings.Builder
		for _, r := range recs {
			b.Write(r.Data)
		}
		return b.String()
	}
	e.srv.Register(board)
	_, err := e.ps.EnablePublicLink(context.Background(), e.owner, e.page.ID)
	must(t, err)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"t":"secret"}}]`)

	leaks := func(where string, recs []Record) {
		t.Helper()
		if len(recs) == 0 {
			t.Fatalf("%s: no records", where)
		}
		for _, r := range recs {
			if strings.Contains(string(r.Data), "secret") {
				t.Errorf("%s leaked %s", where, r.Data)
			}
		}
	}
	p, ph := e.stream(t, e.pubTok(), 0)
	leaks("public hello", *ph.Snapshot)
	status, rc := e.openStream(t, e.renderTok(e.page.ID, e.owner.ID), 0)
	if status != 200 {
		t.Fatalf("render = %d", status)
	}
	var rh renderHello
	must(t, json.Unmarshal(rc.next(t, "hello"), &rh))
	leaks("render hello", *rh.Snapshot)

	m, mh := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	if !strings.Contains(string((*mh.Snapshot)[0].Data), "secret") {
		t.Errorf("member hello lost the record: %+v", *mh.Snapshot)
	}
	e.write(t, `[{"op":"set","coll":"el","id":"b","data":{"t":"secret 2"}}]`)
	var pb, mb batchMsg
	must(t, json.Unmarshal(p.next(t, "batch"), &pb))
	must(t, json.Unmarshal(m.next(t, "batch"), &mb))
	var pubRecs []Record
	for _, op := range pb.Ops {
		pubRecs = append(pubRecs, Record{Coll: op.Coll, ID: op.ID, Data: op.Data})
	}
	leaks("public batch", pubRecs)
	if !strings.Contains(string(mb.Ops[0].Data), "secret") {
		t.Errorf("member batch = %s", mb.Ops[0].Data)
	}
	if txt := board.PublicText([]Record{{Coll: "el", ID: "a", Data: json.RawMessage(`{"t":"secret"}`)}}); strings.Contains(txt, "secret") {
		t.Errorf("public text = %q", txt)
	}
	deleted := board.publicBatch([]Record{{Coll: "el", ID: "z", Deleted: true}})
	if len(deleted) != 1 || !deleted[0].Deleted || deleted[0].Data != nil {
		t.Errorf("deleted record = %+v", deleted)
	}
}

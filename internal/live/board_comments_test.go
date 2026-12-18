package live

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

func TestBoardCommentValidator(t *testing.T) {
	long := strings.Repeat("ư", MaxCommentRunes)
	stamp := `"by":"An","uid":3,"at":5`
	tests := []struct {
		data string
		ok   bool
	}{
		{`{"x":10,"y":-20,"text":"Hi",` + stamp + `}`, true},
		{`{"x":0.5,"y":0.25,"el":"e1","text":"Hi",` + stamp + `}`, true},
		{`{"x":1.5,"y":0,"el":"e1","text":"Hi",` + stamp + `}`, false},
		{`{"x":0,"y":0,"el":"bad id!","text":"Hi",` + stamp + `}`, false},
		{`{"x":"1","y":0,"text":"Hi",` + stamp + `}`, false},
		{`{"y":0,"text":"Hi",` + stamp + `}`, false},
		{`{"x":2e6,"y":0,"text":"Hi",` + stamp + `}`, false},
		{`{"x":0,"y":0,"text":"  ",` + stamp + `}`, false},
		{`{"x":0,"y":0,"text":"` + long + `",` + stamp + `}`, true},
		{`{"x":0,"y":0,"text":"` + long + `x",` + stamp + `}`, false},
		{`{"x":0,"y":0,"text":"Hi"}`, false},
		{`{"x":0,"y":0,"text":"Hi","resolved":1,"gone":1,` + stamp + `}`, true},
		{`{"x":0,"y":0,"text":"Hi","resolved":true,` + stamp + `}`, false},
		{`{"x":0,"y":0,"text":"Hi","color":"red",` + stamp + `}`, false},
		{`{"parent":"c1","text":"Re",` + stamp + `}`, true},
		{`{"parent":"c1","text":"Re","x":0,"y":0,` + stamp + `}`, false},
		{`{"parent":"c1","text":"Re","resolved":1,` + stamp + `}`, false},
		{`{"parent":"c9","text":"Re","el":"e1",` + stamp + `}`, false},
		{`{"parent":"c2","text":"Re",` + stamp + `}`, false},
	}
	for i, tc := range tests {
		var m map[string]json.RawMessage
		must(t, json.Unmarshal([]byte(tc.data), &m))
		err := BoardValidator("comments", "c2", m)
		if (err == nil) != tc.ok {
			t.Errorf("%d %.80s: err = %v, want ok %v", i, tc.data, err, tc.ok)
		}
	}
}

func commentOp(op, id, body string) Op {
	o := Op{Op: op, Coll: "comments", ID: id}
	if op == "set" {
		o.Data = json.RawMessage(body)
	} else if op == "patch" {
		_ = json.Unmarshal([]byte(body), &o.Fields)
	}
	return o
}

func boardRecord(t *testing.T, e *httpEnv, coll, id string) map[string]json.RawMessage {
	t.Helper()
	v, err := e.srv.View(context.Background(), e.owner.ID, e.page.ID, Board.Name)
	must(t, err)
	for _, r := range v.Records {
		if r.Coll == coll && r.ID == id && !r.Deleted {
			var m map[string]json.RawMessage
			must(t, json.Unmarshal(r.Data, &m))
			return m
		}
	}
	return nil
}

func TestBoardCommentAuthorship(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	write := func(uid int64, ops ...Op) error {
		e.clock.add(time.Second)
		_, err := e.srv.Write(ctx, uid, e.page.ID, ops)
		return err
	}
	must(t, write(e.editor.ID,
		Op{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"shape","x":0,"y":0}`)},
		commentOp("set", "c1", `{"x":0.5,"y":0.5,"el":"e1","text":"Xem lại","by":"Giả","uid":99,"at":1}`)))
	c := boardRecord(t, e, "comments", "c1")
	if string(c["by"]) != `"editor"` || string(c["uid"]) != itoa64(e.editor.ID) || string(c["at"]) == "1" {
		t.Fatalf("stamped = %s %s %s", c["by"], c["uid"], c["at"])
	}
	if err := write(e.owner.ID, commentOp("patch", "c1", `{"text":"Đổi"}`)); err == nil {
		t.Fatal("another member edited the text")
	}
	must(t, write(e.owner.ID, commentOp("patch", "c1", `{"resolved":1}`)))
	if err := write(e.editor.ID, Op{Op: "delete", Coll: "comments", ID: "c1"}); err == nil {
		t.Fatal("hard delete of a comment allowed")
	}
	must(t, write(e.editor.ID, commentOp("patch", "c1", `{"gone":1}`)))
	if c := boardRecord(t, e, "comments", "c1"); string(c["text"]) != `""` || string(c["gone"]) != "1" {
		t.Fatalf("gone comment keeps its text: %s", c["text"])
	}
	if err := write(e.editor.ID, commentOp("patch", "c1", `{"gone":null}`)); err == nil {
		t.Fatal("an emptied comment came back")
	}
	if err := write(e.editor.ID, commentOp("patch", "c1", `{"el":"gone"}`)); err == nil {
		t.Fatal("thread moved to another element")
	}
	if err := write(e.editor.ID, commentOp("patch", "c1", `{"parent":"c0"}`)); err == nil {
		t.Fatal("thread moved under another")
	}
	must(t, write(e.owner.ID, Op{Op: "patch", Coll: "elements", ID: "e1", Fields: map[string]json.RawMessage{"x": json.RawMessage("40")}}))
	if el := boardRecord(t, e, "elements", "e1"); string(el["x"]) != "40" || el["by"] != nil {
		t.Fatalf("element = %v", el)
	}
	must(t, write(e.owner.ID, Op{Op: "delete", Coll: "elements", ID: "e1"}))
}

func TestBoardCommentThreadRules(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	write := func(ops ...Op) error {
		e.clock.add(time.Second)
		_, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, ops)
		return err
	}
	must(t, write(commentOp("set", "c1", `{"x":1,"y":2,"text":"Gốc"}`)))
	must(t, write(commentOp("set", "r1", `{"parent":"c1","text":"Trả lời"}`)))
	var refused *RefusedError
	if err := write(commentOp("set", "r2", `{"parent":"nope","text":"x"}`)); !errors.As(err, &refused) {
		t.Fatalf("reply to a missing thread = %v", err)
	}
	if err := write(commentOp("set", "r3", `{"parent":"r1","text":"x"}`)); !errors.As(err, &refused) {
		t.Fatalf("reply to a reply = %v", err)
	}
	if err := write(commentOp("set", "e9", `{"x":0,"y":0,"el":"missing","text":"x"}`)); !errors.As(err, &refused) {
		t.Fatalf("pin on a missing element = %v", err)
	}
	var ops []Op
	for i := range MaxThreadReplies {
		ops = append(ops, commentOp("set", "m"+itoa64(int64(i)), `{"parent":"c1","text":"x"}`))
	}
	if err := writeBatches(e, ops); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "trả lời") {
		t.Fatalf("thread over %d replies = %v", MaxThreadReplies, err)
	}
}

func writeBatches(e *httpEnv, ops []Op) error {
	for i := 0; i < len(ops); i += MaxOps {
		e.clock.add(time.Second)
		if _, err := e.srv.Write(context.Background(), e.editor.ID, e.page.ID, ops[i:min(i+MaxOps, len(ops))]); err != nil {
			return err
		}
	}
	return nil
}

func TestBoardCommentTotal(t *testing.T) {
	e := newSeedEnv(t)
	var ops []Op
	for i := range MaxBoardComments + 1 {
		ops = append(ops, commentOp("set", "t"+itoa64(int64(i)), `{"x":0,"y":0,"text":"x"}`))
	}
	var refused *RefusedError
	if err := writeBatches(e, ops); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "bình luận") {
		t.Fatalf("over %d comments = %v", MaxBoardComments, err)
	}
}

func TestBoardCommentTotalCountsLiveOnly(t *testing.T) {
	e := newSeedEnv(t)
	var ops []Op
	for i := range MaxBoardComments {
		ops = append(ops, commentOp("set", "t"+itoa64(int64(i)), `{"x":0,"y":0,"text":"x"}`))
	}
	must(t, writeBatches(e, ops))
	must(t, writeBatches(e, []Op{commentOp("patch", "t0", `{"gone":1}`)}))
	if err := writeBatches(e, []Op{commentOp("set", "fresh", `{"x":0,"y":0,"text":"x"}`)}); err != nil {
		t.Fatalf("a comment after one was removed = %v", err)
	}
}

func TestBoardCommentsPrivate(t *testing.T) {
	ctx := context.Background()
	if !slices.Contains(Board.Private, "comments") {
		t.Fatal("board comments are not private")
	}
	e := newSeedEnv(t)
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	_, err = e.srv.Write(ctx, e.editor.ID, e.page.ID, []Op{
		{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"Hi"}`)},
		commentOp("set", "c1", `{"x":0,"y":0,"text":"bí mật"}`)})
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: e.page.CurrentVersion, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	for name, tok := range map[string]string{"public": pubTok, "render": e.renderTok(e.page.ID, e.owner.ID)} {
		_, h := e.stream(t, tok, 0)
		if h.Snapshot == nil {
			t.Fatalf("%s: no snapshot", name)
		}
		for _, r := range *h.Snapshot {
			if r.Coll == "comments" {
				t.Errorf("%s: comment leaked", name)
			}
		}
	}
	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	if !slices.ContainsFunc(*h.Snapshot, func(r Record) bool { return r.Coll == "comments" }) {
		t.Error("member does not see comments")
	}
	if strings.Contains(BoardText(mustView(t, e).Records), "bí mật") {
		t.Error("comment text indexed for search")
	}
}

func mustView(t *testing.T, e *httpEnv) View {
	v, err := e.srv.View(context.Background(), e.owner.ID, e.page.ID, Board.Name)
	must(t, err)
	return v
}

func TestBoardRestoreKeepsComments(t *testing.T) {
	c := context.Background()
	e := newSeedEnv(t)
	el := func(id, x string) Op {
		return Op{Op: "set", Coll: "elements", ID: id, Data: json.RawMessage(`{"type":"shape","x":` + x + `,"y":0}`)}
	}
	_, err := e.srv.Write(c, e.editor.ID, e.page.ID, []Op{el("e1", "1"), commentOp("set", "c1", `{"x":0,"y":0,"text":"cũ"}`)})
	must(t, err)
	e.clock.add(time.Minute)
	_, err = e.srv.Write(c, e.editor.ID, e.page.ID, []Op{el("e1", "2"), el("e2", "3"),
		commentOp("set", "c2", `{"x":1,"y":1,"text":"mới"}`), commentOp("patch", "c1", `{"resolved":1}`)})
	must(t, err)
	snaps := e.snapshots(t)
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	e.clock.add(time.Second)
	_, err = e.srv.Restore(c, e.editor.ID, e.page.ID, snaps[0].ID)
	must(t, err)
	if el := boardRecord(t, e, "elements", "e1"); string(el["x"]) != "1" || boardRecord(t, e, "elements", "e2") != nil {
		t.Fatalf("elements not restored: %v", el)
	}
	if boardRecord(t, e, "comments", "c2") == nil || string(boardRecord(t, e, "comments", "c1")["resolved"]) != "1" {
		t.Fatal("restore rolled comments back")
	}
}

func TestCompactBoardDropsOldGoneComments(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	write := func(ops ...Op) {
		t.Helper()
		e.clock.add(time.Second)
		_, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, ops)
		must(t, err)
	}
	write(commentOp("set", "c1", `{"x":1,"y":1,"text":"a"}`), commentOp("set", "c2", `{"x":1,"y":1,"text":"b"}`),
		commentOp("set", "c3", `{"x":1,"y":1,"text":"c"}`), commentOp("set", "c4", `{"x":1,"y":1,"text":"d"}`),
		commentOp("set", "c5", `{"x":1,"y":1,"text":"e"}`))
	write(commentOp("set", "r1", `{"parent":"c1","text":"x"}`), commentOp("set", "r2", `{"parent":"c2","text":"x"}`),
		commentOp("set", "r4", `{"parent":"c4","text":"x"}`))
	gone := `{"gone":1}`
	write(commentOp("patch", "c1", gone), commentOp("patch", "r1", gone), commentOp("patch", "c2", gone),
		commentOp("patch", "c3", gone), commentOp("patch", "r4", gone))
	e.clock.add(GoneCommentRetention + time.Hour)
	write(commentOp("patch", "c5", gone))
	if _, err := CompactBoard(ctx, e.srv, e.page.ID, e.clock.now()); err != nil {
		t.Fatal(err)
	}
	for id, kept := range map[string]bool{"c1": false, "r1": false, "c2": true, "r2": true, "c3": false, "c4": true, "r4": false, "c5": true} {
		if got := boardRecord(t, e, "comments", id) != nil; got != kept {
			t.Errorf("%s kept = %v, want %v", id, got, kept)
		}
	}
}

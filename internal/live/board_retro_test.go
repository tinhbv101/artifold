package live

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

func TestBoardRetroValidator(t *testing.T) {
	tests := []struct {
		coll, id, data string
		ok             bool
	}{
		{"retro", "board", `{"round":"r1","votes":5,"open":1,"dur":300000,"left":300000}`, true},
		{"retro", "board", `{"revealed":1,"hide":1,"run":1,"ends":1800000000000}`, true},
		{"retro", "other", `{}`, false},
		{"retro", "board", `{"votes":0}`, false},
		{"retro", "board", `{"votes":21}`, false},
		{"retro", "board", `{"round":"bad id!"}`, false},
		{"retro", "board", `{"open":true}`, false},
		{"retro", "board", `{"left":-1}`, false},
		{"retro", "board", `{"left":86400001}`, false},
		{"retro", "board", `{"color":"red"}`, false},
		{"votes", "u2", `{"round":"r1","items":{"e1":2,"e2":1},"uid":2}`, true},
		{"votes", "u2", `{"round":"r1","items":{"bad id!":1},"uid":2}`, false},
		{"votes", "u2", `{"round":"r1","items":{"e1":0},"uid":2}`, false},
		{"votes", "u2", `{"round":"r1","items":{"e1":1.5},"uid":2}`, false},
		{"votes", "u2", `{"items":{},"uid":2}`, false},
		{"votes", "u2", `{"round":"r1","items":{},"uid":2,"by":"x"}`, false},
		{"elements", "s1", `{"type":"shape","x":0,"y":0,"hidden":3}`, true},
		{"elements", "s1", `{"type":"shape","x":0,"y":0,"hidden":"me"}`, false},
		{"elements", "s1", `{"type":"shape","x":0,"y":0,"hidden":-1}`, false},
	}
	for i, tc := range tests {
		var m map[string]json.RawMessage
		must(t, json.Unmarshal([]byte(tc.data), &m))
		err := BoardValidator(tc.coll, tc.id, m)
		if (err == nil) != tc.ok {
			t.Errorf("%d %s %s: err = %v, want ok %v", i, tc.coll, tc.data, err, tc.ok)
		}
	}
}

func retroWriter(t *testing.T, e *httpEnv) func(uid int64, ops ...Op) error {
	return func(uid int64, ops ...Op) error {
		e.clock.add(time.Second)
		_, err := e.srv.Write(context.Background(), uid, e.page.ID, ops)
		return err
	}
}

func setOp(coll, id, data string) Op {
	return Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func patchOp(coll, id, fields string) Op {
	o := Op{Op: "patch", Coll: coll, ID: id}
	_ = json.Unmarshal([]byte(fields), &o.Fields)
	return o
}

func TestBoardVotesStampedPerUser(t *testing.T) {
	e := newSeedEnv(t)
	write := retroWriter(t, e)
	mine, theirs := "u"+itoa64(e.editor.ID), "u"+itoa64(e.owner.ID)
	vote := func(round string, items string) string {
		return `{"round":"` + round + `","items":` + items + `,"uid":99}`
	}
	if err := write(e.editor.ID, setOp("votes", mine, vote("r1", `{"e1":1}`))); err == nil {
		t.Fatal("vote without an open round")
	}
	must(t, write(e.owner.ID, setOp("retro", "board", `{"round":"r1","votes":3,"open":1}`)))
	must(t, write(e.editor.ID, setOp("votes", mine, vote("r1", `{"e1":2,"e2":1}`))))
	if v := boardRecord(t, e, "votes", mine); string(v["uid"]) != itoa64(e.editor.ID) {
		t.Fatalf("vote uid = %s", v["uid"])
	}
	if err := write(e.editor.ID, setOp("votes", theirs, vote("r1", `{"e1":1}`))); err == nil {
		t.Fatal("voted as someone else")
	}
	if err := write(e.owner.ID, Op{Op: "delete", Coll: "votes", ID: mine}); err == nil {
		t.Fatal("deleted another member's votes")
	}
	if err := write(e.owner.ID, patchOp("votes", mine, `{"items":{"e3":1}}`)); err == nil {
		t.Fatal("changed another member's votes")
	}
	if err := write(e.editor.ID, setOp("votes", mine, vote("r1", `{"e1":3,"e2":1}`))); err == nil {
		t.Fatal("more votes than the round allows")
	}
	if err := write(e.editor.ID, setOp("votes", mine, vote("r0", `{"e1":1}`))); err == nil {
		t.Fatal("vote for an old round")
	}
	must(t, write(e.owner.ID, patchOp("retro", "board", `{"open":null,"revealed":1}`)))
	if err := write(e.editor.ID, setOp("votes", mine, vote("r1", `{"e1":1}`))); err == nil {
		t.Fatal("vote after the round closed")
	}
	must(t, write(e.editor.ID, Op{Op: "delete", Coll: "votes", ID: mine}))
}

func TestBoardRetroTimerStamped(t *testing.T) {
	e := newSeedEnv(t)
	write := retroWriter(t, e)
	must(t, write(e.owner.ID, setOp("retro", "board", `{"dur":60000,"left":60000,"run":1,"ends":5}`)))
	want := e.clock.now().UnixMilli() + 60000
	if r := boardRecord(t, e, "retro", "board"); string(r["ends"]) != itoa64(want) {
		t.Fatalf("ends = %s, want %d", r["ends"], want)
	}
	must(t, write(e.editor.ID, patchOp("retro", "board", `{"votes":2,"ends":7}`)))
	if r := boardRecord(t, e, "retro", "board"); string(r["ends"]) != itoa64(want) {
		t.Fatalf("ends moved on an unrelated patch: %s", r["ends"])
	}
	must(t, write(e.editor.ID, patchOp("retro", "board", `{"run":null,"left":30000}`)))
	if r := boardRecord(t, e, "retro", "board"); r["ends"] != nil || string(r["left"]) != "30000" {
		t.Fatalf("paused = %v", r)
	}
	must(t, write(e.editor.ID, patchOp("retro", "board", `{"run":1}`)))
	if r := boardRecord(t, e, "retro", "board"); string(r["ends"]) != itoa64(e.clock.now().UnixMilli()+30000) {
		t.Fatalf("resumed ends = %s", r["ends"])
	}
}

func TestBoardHiddenStickyStamped(t *testing.T) {
	e := newSeedEnv(t)
	write := retroWriter(t, e)
	must(t, write(e.editor.ID, setOp("elements", "s1", `{"type":"shape","x":0,"y":0,"text":"Bí mật","hidden":1}`)))
	if el := boardRecord(t, e, "elements", "s1"); string(el["hidden"]) != itoa64(e.editor.ID) {
		t.Fatalf("hidden = %s", el["hidden"])
	}
	must(t, write(e.owner.ID, patchOp("elements", "s1", `{"x":40,"hidden":1}`)))
	if el := boardRecord(t, e, "elements", "s1"); string(el["hidden"]) != itoa64(e.editor.ID) || string(el["x"]) != "40" {
		t.Fatalf("hidden after move = %s", el["hidden"])
	}
	must(t, write(e.editor.ID, setOp("elements", "s2", `{"type":"shape","x":0,"y":0,"text":"Lộ"}`)))
	must(t, write(e.editor.ID, patchOp("elements", "s2", `{"hidden":1,"x":5}`)))
	if el := boardRecord(t, e, "elements", "s2"); el["hidden"] != nil || string(el["x"]) != "5" {
		t.Fatalf("a shown sticky was hidden again: %v", el)
	}
	must(t, write(e.owner.ID, patchOp("elements", "s1", `{"hidden":null}`)))
	if el := boardRecord(t, e, "elements", "s1"); el["hidden"] != nil {
		t.Fatalf("revealed still hidden: %s", el["hidden"])
	}
	must(t, write(e.owner.ID, setOp("elements", "s1", `{"type":"shape","x":0,"y":0,"text":"Bí mật","hidden":2}`)))
	if el := boardRecord(t, e, "elements", "s1"); el["hidden"] != nil || string(el["text"]) != `"Bí mật"` {
		t.Fatalf("a restore-shaped set hid a revealed sticky: %v", el)
	}
}

func TestBoardRetroPrivateFromPublic(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	write := retroWriter(t, e)
	must(t, write(e.editor.ID, setOp("elements", "h1", `{"type":"shape","x":0,"y":0,"text":"Ẩn đi","hidden":1}`)))
	must(t, write(e.owner.ID, setOp("retro", "board", `{"round":"r1","votes":3,"open":1}`)))
	must(t, write(e.editor.ID, setOp("votes", "u"+itoa64(e.editor.ID), `{"round":"r1","items":{"h1":1}}`)))
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	p, ph := e.stream(t, pubTok, 0)
	snap, _ := json.Marshal(ph.Snapshot)
	if strings.Contains(string(snap), "Ẩn đi") || strings.Contains(string(snap), `"votes"`) || strings.Contains(string(snap), `"retro"`) {
		t.Fatalf("public snapshot leaks: %s", snap)
	}
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"set","coll":"elements","id":"h2","data":{"type":"shape","x":0,"y":0,"text":"Viết ẩn","hidden":1}}]}`); status != 200 {
		t.Fatalf("hidden create = %d %s", status, body)
	}
	raw := p.next(t, "batch")
	if strings.Contains(string(raw), "Viết ẩn") {
		t.Fatalf("public batch leaks a hidden sticky: %s", raw)
	}
	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"patch","coll":"elements","id":"h2","fields":{"hidden":null}}]}`); status != 200 {
		t.Fatalf("reveal = %d %s", status, body)
	}
	var b batchMsg
	must(t, json.Unmarshal(p.next(t, "batch"), &b))
	if len(b.Ops) != 1 || b.Ops[0].Op != "set" || !strings.Contains(string(b.Ops[0].Data), "Viết ẩn") {
		t.Fatalf("public reveal batch = %+v", b.Ops)
	}
	if text := BoardText([]Record{{Coll: "elements", ID: "h1", Data: json.RawMessage(`{"type":"shape","text":"Ẩn đi","hidden":2}`)}}); strings.Contains(text, "Ẩn đi") {
		t.Fatalf("search indexes a hidden sticky: %q", text)
	}
}

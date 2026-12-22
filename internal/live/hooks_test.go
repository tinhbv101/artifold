package live

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

// A kind may raise the record-size cap; a zero MaxRecordBytes keeps the 200 KB default.
func TestRecordSizePerKind(t *testing.T) {
	e := newEnv(t)
	design := Limits{MaxRecords: 1000, MaxBytes: 8 << 20, MaxRecordBytes: 1 << 20}
	big := `{"s":"` + strings.Repeat("x", 900<<10) + `"}`
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("artboards", "a", big)}, nil, design); err != nil {
		t.Fatalf("900 KB record = %v", err)
	}
	over := `{"s":"` + strings.Repeat("x", 1<<20) + `"}`
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("artboards", "b", over)}, nil, design); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "1024 KB") {
		t.Fatalf("over 1 MB = %v", err)
	}
	board := `{"s":"` + strings.Repeat("x", 201<<10) + `"}`
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, []Op{set("elements", "c", board)}, nil, Board.Limits); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "200 KB") {
		t.Fatalf("board 201 KB = %v", err)
	}
}

// stampKind stamps uid on create and lets only that uid (or the system) change or delete the record.
func stampKind(calls *[]string) Kind {
	k := Board
	k.Validate, k.Colls = nil, nil
	k.Stamp = func(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
		*calls = append(*calls, op.Op)
		if op.Op == "delete" && merged != nil {
			return nil, errors.New("merged on delete")
		}
		if old == nil {
			merged["uid"] = json.RawMessage(itoa64(a.ID))
			merged["at"] = json.RawMessage(itoa64(now.Unix()))
			return merged, nil
		}
		if a.ID != 0 && string(old["uid"]) != itoa64(a.ID) {
			return nil, errors.New("chỉ tác giả được sửa")
		}
		if op.Op == "patch" && merged["text"] == nil {
			return nil, errors.New("merged lacks old fields")
		}
		return merged, nil
	}
	return k
}

func itoa64(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestStampSeesAuthor(t *testing.T) {
	c := context.Background()
	e := newHTTPEnv(t)
	var calls []string
	e.srv.Register(stampKind(&calls))
	owner, editor := Author{ID: e.owner.ID, Name: "o"}, Author{ID: e.editor.ID, Name: "e"}
	write := func(a Author, ops ...Op) error {
		_, err := e.srv.write(c, e.page.ID, "board", a, ops)
		return err
	}
	must(t, write(owner, set("comments", "c1", `{"text":"hi","uid":999}`)))
	_, recs, err := e.srv.store.Snapshot(c, e.page.ID)
	must(t, err)
	var got map[string]json.RawMessage
	must(t, json.Unmarshal(recs[0].Data, &got))
	if string(got["uid"]) != itoa64(e.owner.ID) || string(got["at"]) != itoa64(e.clock.now().Unix()) {
		t.Fatalf("stamped = %s", recs[0].Data)
	}

	edit := Op{Op: "patch", Coll: "comments", ID: "c1", Fields: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}
	var refused *RefusedError
	if err := write(editor, edit); !errors.As(err, &refused) || refused.Reason != "chỉ tác giả được sửa" || refused.IDs[0] != "c1" {
		t.Fatalf("patch by another uid = %v", err)
	}
	if err := write(editor, Op{Op: "delete", Coll: "comments", ID: "c1"}); !errors.As(err, &refused) {
		t.Fatalf("delete by another uid = %v", err)
	}
	must(t, write(owner, edit))
	if _, err := e.srv.EditAsSystem(c, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) {
		return []Op{edit, {Op: "delete", Coll: "comments", ID: "c1"}}, nil
	}); err != nil {
		t.Fatalf("system edit = %v", err)
	}
	if strings.Join(calls, ",") != "set,patch,delete,patch,patch,delete" {
		t.Fatalf("stamp calls = %v", calls)
	}
}

func TestPrivateCollsHiddenFromPublic(t *testing.T) {
	c := context.Background()
	e := newHTTPEnv(t)
	k := Board
	k.Validate, k.Stamp, k.Check, k.Colls = nil, nil, nil, nil
	k.Private = []string{"comments"}
	e.srv.Register(k)
	_, err := e.ps.EnablePublicLink(c, e.owner, e.page.ID)
	must(t, err)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{}},{"op":"set","coll":"comments","id":"c1","data":{"text":"x"}}]`)
	e.write(t, `[{"op":"delete","coll":"comments","id":"c1"},{"op":"set","coll":"el","id":"b","data":{}}]`)
	e.write(t, `[{"op":"set","coll":"comments","id":"c2","data":{"text":"y"}}]`)

	pubTok := func() string {
		return content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	}
	colls := func(recs *[]Record) string {
		if recs == nil {
			return "<nil>"
		}
		var out []string
		for _, r := range *recs {
			out = append(out, r.Coll+"/"+r.ID)
		}
		return strings.Join(out, ",")
	}
	p, ph := e.stream(t, pubTok(), 0)
	if ph.Seq != 3 || colls(ph.Snapshot) != "el/a,el/b" {
		t.Fatalf("public snapshot = seq %d %s", ph.Seq, colls(ph.Snapshot))
	}
	if _, rh := e.stream(t, pubTok(), 1); rh.Seq != 3 || colls(rh.Changes) != "el/b" {
		t.Fatalf("public since = seq %d %s", rh.Seq, colls(rh.Changes))
	}
	m, mh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	if colls(mh.Snapshot) != "el/a,el/b,comments/c2" {
		t.Fatalf("member snapshot = %s", colls(mh.Snapshot))
	}
	if _, mr := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 1); colls(mr.Changes) != "comments/c1,el/b,comments/c2" {
		t.Fatalf("member since = %s", colls(mr.Changes))
	}

	e.write(t, `[{"op":"set","coll":"comments","id":"c3","data":{}},{"op":"set","coll":"el","id":"d","data":{}}]`)
	e.write(t, `[{"op":"set","coll":"comments","id":"c4","data":{}}]`)
	var b batchMsg
	must(t, json.Unmarshal(p.next(t, "batch"), &b))
	if b.Seq != 4 || len(b.Ops) != 1 || b.Ops[0].ID != "d" {
		t.Fatalf("public batch = %+v", b)
	}
	must(t, json.Unmarshal(p.next(t, "batch"), &b))
	if b.Seq != 5 || len(b.Ops) != 0 {
		t.Fatalf("public all-private batch = %+v", b)
	}
	must(t, json.Unmarshal(m.next(t, "batch"), &b))
	if b.Seq != 4 || len(b.Ops) != 2 {
		t.Fatalf("member batch = %+v", b)
	}
}

// A corrupt stored record must not block a system delete (Compact, reclaim) of a stamped kind.
func TestStampedDeleteOfCorruptRecord(t *testing.T) {
	e := newEnv(t)
	var calls []string
	k := stampKind(&calls)
	inner := k.Stamp
	// Like design: only the system deletes, and a delete needs nothing from the old record.
	k.Stamp = func(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
		if op.Op == "delete" {
			if a.ID != 0 {
				return nil, errors.New("system only")
			}
			return nil, nil
		}
		return inner(a, op, old, merged, now)
	}
	sys := Author{}
	if _, err := e.s.apply(ctx, "p1", me, []Op{set("comments", "c1", `{"text":"hi"}`), set("comments", "c2", `{"text":"hi"}`)}, k, MaxOps); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE live_records SET data = '{bad' WHERE page_id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var refused *RefusedError
	patch := Op{Op: "patch", Coll: "comments", ID: "c2", Fields: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}
	if _, err := e.s.apply(ctx, "p1", sys, []Op{patch}, k, MaxOps); !errors.As(err, &refused) {
		t.Fatalf("patch of corrupt record = %v", err)
	}
	if _, err := e.s.apply(ctx, "p1", sys, []Op{{Op: "delete", Coll: "comments", ID: "c1"}}, k, MaxOps); err != nil {
		t.Fatalf("system delete of corrupt record = %v", err)
	}
}

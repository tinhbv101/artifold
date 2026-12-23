package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

func appendMerge(field string, base, ours, cur json.RawMessage, budget *int) (json.RawMessage, error) {
	*budget--
	var b, o, c string
	if err := errors.Join(json.Unmarshal(base, &b), json.Unmarshal(cur, &c)); err != nil {
		return nil, errors.New("bản gốc không hợp lệ")
	}
	if ours == nil {
		if rest := strings.Replace(c, b, "", 1); rest != "" {
			return json.Marshal(rest)
		}
		return json.RawMessage("[]"), nil
	}
	if err := json.Unmarshal(ours, &o); err != nil {
		return nil, err
	}
	return json.Marshal(c + strings.TrimPrefix(o, b))
}

func mergeKind() Kind {
	k := Board
	k.Validate, k.Colls, k.Merge = nil, nil, appendMerge
	return k
}

func (e *env) applyKind(t *testing.T, by Author, ops string) (Result, error) {
	t.Helper()
	return e.s.apply(ctx, "p1", by, draftOps(t, ops), mergeKind(), MaxOps)
}

func (e *env) textOf(t *testing.T, id string) string {
	t.Helper()
	_, recs, err := e.s.Snapshot(ctx, "p1")
	must(t, err)
	for _, r := range recs {
		if r.ID == id {
			return string(r.Data)
		}
	}
	return ""
}

const typed = `[{"op":"patch","coll":"el","id":"a","fields":{"t":"oneX"},"base":{"t":"one"},"op_id":"op-1"}]`

func TestAnOpWithABaseIsMergedAndAppliedOnce(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}},{"op":"patch","coll":"el","id":"a","fields":{"t":"one two"}}]`)
	must(t, err)
	res, err := e.applyKind(t, me, typed)
	must(t, err)
	if res.Seq != 2 || len(res.Repeated) != 0 || len(res.OpIDs) != 1 || e.textOf(t, "a") != `{"t":"one twoX"}` {
		t.Fatalf("first = %+v %s", res, e.textOf(t, "a"))
	}
	res, err = e.applyKind(t, me, strings.Replace(typed, "]", `,{"op":"patch","coll":"el","id":"a","fields":{"n":1}}]`, 1))
	must(t, err)
	if res.Seq != 3 || res.Repeated["op-1"] != 2 || len(res.OpIDs) != 0 || e.textOf(t, "a") != `{"n":1,"t":"one twoX"}` {
		t.Fatalf("resent = %+v %s", res, e.textOf(t, "a"))
	}
	res, err = e.applyKind(t, me, typed)
	must(t, err)
	if res.Seq != 3 || len(res.Applied) != 0 || res.Repeated["op-1"] != 2 {
		t.Fatalf("resent alone = %+v", res)
	}
	twice := strings.ReplaceAll(strings.Replace(typed, "]", ","+typed[1:], 1), "op-1", "op-2")
	if _, err = e.applyKind(t, me, twice); err != nil || strings.Count(e.textOf(t, "a"), "X") != 2 {
		t.Fatalf("one id twice in a batch: %v %s", err, e.textOf(t, "a"))
	}
}

func TestARefusedBatchRemembersNoOpID(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	must(t, err)
	if _, err := e.applyKind(t, me, strings.Replace(typed, "]", `,{"op":"nope","coll":"el","id":"b"}]`, 1)); err == nil {
		t.Fatal("bad batch accepted")
	}
	res, err := e.applyKind(t, me, typed)
	if err != nil || len(res.Applied) != 1 {
		t.Fatalf("after a refusal = %+v %v", res, err)
	}
	res, err = e.applyKind(t, me, `[{"op":"patch","coll":"el","id":"gone","fields":{"t":"x"},"base":{"t":""},"op_id":"op-9"}]`)
	if err != nil || len(res.Skipped) != 1 || len(res.OpIDs) != 0 {
		t.Fatalf("skipped = %+v %v", res, err)
	}
}

func TestOpIDsBelongToOneAuthorAndPage(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.Exec(`INSERT INTO users (id, email, name, created_at) VALUES (2, 'b@example.com', 'B', 0)`); err != nil {
		t.Fatal(err)
	}
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	must(t, err)
	_, err = e.applyKind(t, me, typed)
	must(t, err)
	res, err := e.applyKind(t, Author{ID: 2, Name: "B"}, typed)
	if err != nil || len(res.Applied) != 1 || len(res.Repeated) != 0 {
		t.Fatalf("another author's same id = %+v %v", res, err)
	}
	mine, err := appliedOf(ctx, e.db, "p1", 2, "op-1,op-2")
	if err != nil || fmt.Sprint(mine) != "[op-1]" {
		t.Fatalf("applied = %v %v", mine, err)
	}
	if other, err := appliedOf(ctx, e.db, "p1", 3, "op-1"); err != nil || other != nil {
		t.Fatalf("a stranger learns %v %v", other, err)
	}
}

func TestDeleteWithABaseKeepsTextTheDeleterNeverSaw(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"k":1,"t":"one NEW"}},{"op":"set","coll":"el","id":"b","data":{"t":"two"}}]`)
	must(t, err)
	res, err := e.applyKind(t, me, `[{"op":"delete","coll":"el","id":"a","base":{"t":"one"},"op_id":"d1"},{"op":"delete","coll":"el","id":"b","base":{"t":"two"},"op_id":"d2"}]`)
	must(t, err)
	if e.textOf(t, "a") != `{"k":1,"t":" NEW"}` || e.textOf(t, "b") != "" || len(res.Applied) != 2 || res.Applied[0].Deleted || !res.Applied[1].Deleted {
		t.Fatalf("a = %s b = %s res = %+v", e.textOf(t, "a"), e.textOf(t, "b"), res)
	}
}

func TestBaseIsRefusedWhereItMakesNoSense(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	must(t, err)
	for name, op := range map[string]string{
		"no id":            `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"base":{"t":"one"}}`,
		"bad id":           `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"base":{"t":"one"},"op_id":"a b"}`,
		"long id":          `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"base":{"t":"one"},"op_id":"` + strings.Repeat("a", 41) + `"}`,
		"base not patched": `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"base":{"u":"one"},"op_id":"o"}`,
		"base on a set":    `{"op":"set","coll":"el","id":"a","data":{"t":"x"},"base":{"t":"one"},"op_id":"o"}`,
		"split":            `{"op":"split","coll":"el","id":"a","to":"b","data":{},"base":{"t":"one"},"op_id":"o"}`,
		"join":             `{"op":"join","coll":"el","id":"a","to":"b","op_id":"o"}`,
		"settle":           `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"settles":"s1","op_id":"o"}`,
		"base malformed":   `{"op":"patch","coll":"el","id":"a","fields":{"t":"x"},"base":{"t":5},"op_id":"o"}`,
	} {
		if _, err := e.applyKind(t, me, "["+op+"]"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var refused *RefusedError
	if _, err := e.s.Apply(ctx, "p1", Board.Name, me, draftOps(t, typed), nil, Board.Limits); !errors.As(err, &refused) {
		t.Errorf("a kind without a merge took a base: %v", err)
	}
	if e.textOf(t, "a") != `{"t":"one"}` {
		t.Errorf("a = %s", e.textOf(t, "a"))
	}
}

func TestPurgeOpIDs(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"},"op_id":"old"}]`)
	must(t, err)
	e.clock = e.clock.Add(OpIDTTL)
	_, err = e.applyKind(t, me, typed)
	must(t, err)
	if n, err := e.s.PurgeOpIDs(ctx, e.clock.Add(-OpIDTTL)); err != nil || n != 0 {
		t.Fatalf("purged %d %v inside the promise", n, err)
	}
	if n, err := e.s.PurgeOpIDs(ctx, e.clock.Add(time.Second-OpIDTTL)); err != nil || n != 1 {
		t.Fatalf("purged %d %v", n, err)
	}
}

func TestOpIDsTravelToTheAuthorsOwnStreams(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(mergeKind())
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	_, err := e.ps.EnablePublicLink(context.Background(), e.owner, e.page.ID)
	must(t, err)
	_, pub := e.openStream(t, e.pubTok(), 0)
	pub.next(t, "hello")
	_, own := e.openStream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	own.next(t, "hello")
	tok := e.liveTok(e.page.ID, e.editor.ID)
	if status, body := e.post(t, tok, "ops", `{"ops":`+typed+`}`); status != 200 || strings.Contains(string(body), "repeated") {
		t.Fatalf("post = %d %s", status, body)
	}
	if b := string(own.next(t, "batch")); !strings.Contains(b, `"op_ids":["op-1"]`) {
		t.Errorf("own batch = %s", b)
	}
	if b := string(pub.next(t, "batch")); strings.Contains(b, "op-1") {
		t.Errorf("public batch = %s", b)
	}
	if status, body := e.post(t, tok, "ops", `{"ops":`+typed+`}`); status != 200 || !strings.Contains(string(body), `"repeated":{"op-1":2}`) {
		t.Errorf("resend = %d %s", status, body)
	}
	_, again := e.openRoute(t, "stream?since=1&sent=op-1,op-7", e.memberTok(e.page.ID, e.editor.ID))
	if b := string(again.next(t, "hello")); !strings.Contains(b, `"applied":["op-1"]`) {
		t.Errorf("own hello = %s", b)
	}
	_, other := e.openRoute(t, "stream?since=1&sent=op-1", e.memberTok(e.page.ID, e.owner.ID))
	if b := string(other.next(t, "hello")); strings.Contains(b, "applied") {
		t.Errorf("another member's hello = %s", b)
	}
	_, anon := e.openRoute(t, "stream?since=1&sent=op-1", e.pubTok())
	if b := string(anon.next(t, "hello")); strings.Contains(b, "applied") {
		t.Errorf("public hello = %s", b)
	}
}

func (e *env) countIDs(t *testing.T) (n int) {
	t.Helper()
	must(t, e.db.QueryRow(`SELECT count(*) FROM live_op_ids`).Scan(&n))
	return n
}

func TestAnEditPastTheDailyBoundIsMergedButNotRemembered(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	must(t, err)
	for range opIDsPerDay - 1 {
		e.s.opIDs.Allow(opIDKey("p1", me.ID))
	}
	for i := range 3 {
		res, err := e.applyKind(t, me, strings.Replace(typed, "op-1", fmt.Sprint("op-", i), 1))
		if err != nil || len(res.Applied) != 1 || len(res.OpIDs) != 1 {
			t.Fatalf("edit %d = %+v %v", i, res, err)
		}
	}
	if e.textOf(t, "a") != `{"t":"oneXXX"}` || e.countIDs(t) != 1 {
		t.Fatalf("a = %s, %d ids", e.textOf(t, "a"), e.countIDs(t))
	}
	e.clock = e.clock.Add(24 * time.Hour)
	_, err = e.applyKind(t, me, typed)
	must(t, err)
	if e.countIDs(t) != 2 {
		t.Errorf("%d ids the next day", e.countIDs(t))
	}
}

func TestOnlyStoredOpIDsCount(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(mergeKind())
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"}}]`)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	var junk []string
	for i := range opIDsPerDay + MaxOps {
		junk = append(junk, fmt.Sprintf(`{"op_id":"%d"}`, i))
	}
	if status, _ := e.post(t, tok, "ops", `{"ops":[`+strings.Join(junk, ",")+`]}`); status != 413 {
		t.Fatalf("junk = %d", status)
	}
	if e.srv.store.opIDs.Spent(opIDKey(e.page.ID, e.editor.ID)) {
		t.Error("junk ids use up the allowance")
	}
	if status, body := e.post(t, tok, "ops", `{"ops":`+typed+`}`); status != 200 {
		t.Fatalf("typing after junk = %d %s", status, body)
	}
}

func TestAPageWithItsOwnScriptWritesAsBeforeMerging(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(mergeKind())
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"t":"one two"}}]`)
	scripted := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: e.editor.ID})
	for tok, want := range map[string]bool{scripted: false, e.memberTok(e.page.ID, e.editor.ID): true} {
		_, c := e.openStream(t, tok, 0)
		if b := string(c.next(t, "hello")); strings.Contains(b, `"merge":true`) != want {
			t.Errorf("merge announced = %v: %s", !want, b)
		}
	}
	tok := content.SignLive(e.key, content.LiveToken{PageID: e.page.ID, UserID: e.editor.ID, Exp: e.clock.now().Add(time.Minute)})
	for range 2 {
		if status, body := e.post(t, tok, "ops", `{"ops":`+typed+`}`); status != 200 || strings.Contains(body, "repeated") {
			t.Fatalf("post = %d %s", status, body)
		}
	}
	_, recs, err := e.srv.store.Snapshot(context.Background(), e.page.ID)
	must(t, err)
	var n int
	must(t, e.srv.store.db.QueryRow(`SELECT count(*) FROM live_op_ids`).Scan(&n))
	if string(recs[0].Data) != `{"t":"oneX"}` || n != 0 {
		t.Errorf("record = %s, %d ids stored", recs[0].Data, n)
	}
}

func TestPurgeOfOpIDsUsesAnIndex(t *testing.T) {
	e := newEnv(t)
	var id, parent, unused int
	var plan string
	must(t, e.db.QueryRow(`EXPLAIN QUERY PLAN DELETE FROM live_op_ids WHERE applied_at < 5`).Scan(&id, &parent, &unused, &plan))
	if !strings.Contains(plan, "INDEX") {
		t.Errorf("plan = %s", plan)
	}
}

func TestADraftAppliesAnOpOnce(t *testing.T) {
	e, _ := newDraftEnv(t)
	k := e.srv.kinds["board"]
	k.Merge = appendMerge
	e.srv.Register(k)
	ctx := context.Background()
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	op := draftOps(t, `[{"op":"patch","coll":"el","id":"a","fields":{"v":"mộtX"},"base":{"v":"một"},"op_id":"op-1"}]`)
	for range 2 {
		res, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, op)
		if err != nil || len(res.Skipped) != 0 {
			t.Fatalf("write = %v %v", res.Skipped, err)
		}
	}
	_, c := e.openRoute(t, "draft/stream?sent=op-1,op-2", e.memberTok(e.page.ID, e.editor.ID))
	if b := string(c.next(t, "hello")); !strings.Contains(b, `"applied":["op-1"]`) || !strings.Contains(b, `"mộtX"`) {
		t.Errorf("draft hello = %s", b)
	}
}

func TestOneBatchCannotMergeWithoutEnd(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"`+strings.Repeat("x", 190<<10)+`"}}]`)
	must(t, err)
	var ops []string
	for i := range MaxOps {
		ops = append(ops, fmt.Sprintf(`{"op":"patch","coll":"el","id":"a","fields":{"t":"y"},"base":{"t":""},"op_id":"o%d"}`, i))
	}
	if _, err := e.applyKind(t, me, "["+strings.Join(ops, ",")+"]"); err == nil {
		t.Error("a hundred merges of one large record are accepted")
	}
	if _, err := e.applyKind(t, me, "["+strings.Join(ops[:10], ",")+"]"); err != nil {
		t.Errorf("ten merges are refused: %v", err)
	}
	plain := make([]string, MaxOps)
	for i := range plain {
		plain[i] = `{"op":"patch","coll":"el","id":"a","fields":{"n":1}}`
	}
	if _, err := e.applyKind(t, me, "["+strings.Join(plain, ",")+"]"); err == nil {
		t.Error("a hundred small patches rewrite one large record")
	}
	if _, err := e.applyKind(t, me, "["+strings.Join(plain[:40], ",")+"]"); err != nil {
		t.Errorf("forty patches are refused: %v", err)
	}
}

func TestABatchThatWritesEachRecordOnceIsNeverTooMuch(t *testing.T) {
	e := newEnv(t)
	k := mergeKind()
	k.MaxBytes, k.MaxRecords = 16<<20, 200
	var ops []Op
	for i := range 80 {
		ops = append(ops, Op{Op: "set", Coll: "el", ID: fmt.Sprint("r", i), Data: json.RawMessage(`{"t":"` + strings.Repeat("x", 190<<10) + `"}`)})
	}
	for range 2 {
		if _, err := e.s.apply(ctx, "p1", me, ops, k, len(ops)); err != nil {
			t.Fatal(err)
		}
	}
}

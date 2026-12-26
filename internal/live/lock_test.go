package live

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func locked(t *testing.T, name string, err error) {
	t.Helper()
	var refused *RefusedError
	if !errors.Is(err, pages.ErrLocked) || !errors.As(err, &refused) || errors.Is(err, pages.ErrForbidden) {
		t.Errorf("%s = %v, want a refusal that says the page is locked", name, err)
	}
}

func (e *env) lockPage(t *testing.T, on bool) {
	t.Helper()
	var at any
	if on {
		at = 5
	}
	_, err := e.db.Exec(`UPDATE pages SET locked_at = ? WHERE id = 'p1'`, at)
	must(t, err)
}

func TestTheStoreReadsTheLockInTheWritesTransaction(t *testing.T) {
	e := newEnv(t)
	_, err := e.applyKind(t, me, `[{"op":"set","coll":"el","id":"a","data":{"t":"one"},"op_id":"op-1"}]`)
	must(t, err)
	tx, err := e.db.Begin()
	must(t, err)
	_, err = tx.Exec(`UPDATE pages SET locked_at = 5 WHERE id = 'p1'`)
	must(t, err)
	_, _, err = e.s.applyIn(ctx, tx, "p1", me, draftOps(t, `[{"op":"set","coll":"el","id":"b","data":{}}]`), mergeKind(), Board.Name)
	locked(t, "a write in the transaction that locks", err)
	must(t, tx.Rollback())
	_, err = e.applyKind(t, me, `[{"op":"set","coll":"el","id":"b","data":{}}]`)
	must(t, err)
}

func TestALockedPageAcknowledgesWhatItAlreadyHolds(t *testing.T) {
	e := newEnv(t)
	first := `{"op":"set","coll":"el","id":"a","data":{"t":"one"},"op_id":"op-1"}`
	_, err := e.applyKind(t, me, "["+first+"]")
	must(t, err)
	e.lockPage(t, true)
	res, err := e.applyKind(t, me, "["+first+"]")
	if err != nil || res.Repeated["op-1"] != 1 {
		t.Errorf("an op the page holds, sent again = %+v %v", res, err)
	}
	_, err = e.applyKind(t, me, "["+first+`,{"op":"delete","coll":"el","id":"a","op_id":"op-2"}]`)
	locked(t, "a new op beside it", err)
	if e.textOf(t, "a") != `{"t":"one"}` {
		t.Errorf("content = %s", e.textOf(t, "a"))
	}
}

func TestWhoWritesWhatOnALockedPage(t *testing.T) {
	system, bot, guest := Author{}, Author{Name: "AI"}, Author{Name: "Khách", Guest: true}
	viewer := me
	viewer.ViewOnly = true
	const content, comment = `[{"op":"set","coll":"el","id":"x","data":{}}]`, `[{"op":"set","coll":"comments","id":"c","data":{"text":"x"}}]`
	for _, c := range []struct {
		name   string
		by     Author
		ops    string
		viewer bool
		ok     bool
	}{
		{"a member's content", me, content, true, false},
		{"the server's content", system, content, true, false},
		{"a bot's content", bot, content, true, false},
		{"maintenance", Author{Upkeep: true}, content, true, true},
		{"a viewer's comment where viewers write", viewer, comment, true, true},
		{"a viewer's comment where only editors write", viewer, comment, false, false},
		{"an editor's comment where only editors write", me, comment, false, true},
		{"a comment before content", me, strings.Replace(comment, "]", ","+content[1:], 1), false, false},
		{"a comment after content", me, strings.Replace(content, "]", ","+comment[1:], 1), false, false},
		{"a split of a comment", me, `[{"op":"split","coll":"comments","id":"c","to":"d","offset":1}]`, true, false},
		{"a comment that settles", me, `[{"op":"patch","coll":"comments","id":"c","fields":{"text":"x"},"settles":"s1"}]`, true, false},
		{"a guest's comment", guest, comment, false, true},
		{"a bot's comment", bot, comment, false, true},
		{"a comment with content", guest, strings.Replace(content, "]", ","+comment[1:], 1), true, false},
	} {
		e := newEnv(t)
		e.lockPage(t, true)
		k := mergeKind()
		k.ViewerWrites = c.viewer
		var seen Author
		k.Stamp = func(a Author, _ Op, _, merged map[string]json.RawMessage, _ time.Time) (map[string]json.RawMessage, error) {
			seen = a
			return merged, nil
		}
		_, err := e.s.apply(ctx, "p1", c.by, draftOps(t, c.ops), k, MaxOps)
		if c.ok && err != nil {
			t.Errorf("%s = %v", c.name, err)
		} else if !c.ok {
			locked(t, c.name, err)
		}
		if c.ok && seen.ViewOnly != c.by.ViewOnly {
			t.Errorf("%s is stamped with view only = %v", c.name, seen.ViewOnly)
		}
	}
}

func TestWhatACommentTakesOnALockedPage(t *testing.T) {
	e := newEnv(t)
	other := Author{ID: me.ID + 1, Name: "Bình"}
	apply := func(by Author, op string) error {
		_, err := e.s.apply(ctx, "p1", by, draftOps(t, "["+op+"]"), Board, MaxOps)
		return err
	}
	must(t, apply(me, `{"op":"set","coll":"comments","id":"c","data":{"x":1,"y":1,"text":"góp ý"}}`))
	must(t, apply(me, `{"op":"set","coll":"meta","id":"board","data":{"order":[]}}`))
	e.lockPage(t, true)
	for _, c := range []struct {
		name string
		by   Author
		op   string
		ok   bool
	}{
		{"add", other, `{"op":"set","coll":"comments","id":"d","data":{"x":1,"y":1,"text":"mới"}}`, true},
		{"reply", other, `{"op":"set","coll":"comments","id":"r","data":{"parent":"c","text":"đúng"}}`, true},
		{"react", other, `{"op":"patch","coll":"comments","id":"c","fields":{"re":{"👍":[` + strconv.FormatInt(other.ID, 10) + `]}}}`, true},
		{"resolve", other, `{"op":"patch","coll":"comments","id":"c","fields":{"resolved":1}}`, true},
		{"reopen", other, `{"op":"patch","coll":"comments","id":"c","fields":{"resolved":null}}`, true},
		{"rewrite", me, `{"op":"patch","coll":"comments","id":"c","fields":{"text":"khác"}}`, false},
		{"rewrite by a set", me, `{"op":"set","coll":"comments","id":"c","data":{"x":1,"y":1,"text":"khác"}}`, false},
		{"move the pin", me, `{"op":"patch","coll":"comments","id":"c","fields":{"x":5}}`, false},
		{"carry content", me, `{"op":"patch","coll":"comments","id":"c","fields":{"order":["a"]}}`, false},
		{"add with content", me, `{"op":"set","coll":"comments","id":"f","data":{"x":1,"y":1,"text":"mới","type":"note"}}`, false},
		{"delete another's", other, `{"op":"patch","coll":"comments","id":"c","fields":{"gone":1}}`, false},
		{"remove the record", me, `{"op":"delete","coll":"comments","id":"c"}`, false},
		{"delete own", me, `{"op":"patch","coll":"comments","id":"c","fields":{"gone":1,"text":""}}`, true},
		{"vote", me, `{"op":"set","coll":"votes","id":"1.n1","data":{"n":1}}`, false},
		{"retro", me, `{"op":"set","coll":"retro","id":"board","data":{"open":1}}`, false},
	} {
		if err := apply(c.by, c.op); (err == nil) != c.ok {
			t.Errorf("%s = %v", c.name, err)
		} else if strings.HasPrefix(c.name, "rewrite") && errors.Is(err, pages.ErrLocked) {
			t.Errorf("%s says that comments are locked, so the tab would send it again", c.name)
		} else if c.name == "vote" || c.name == "retro" {
			locked(t, c.name, err)
		}
	}
}

func TestAWriteMayNeedASecondPageUnlocked(t *testing.T) {
	e := newEnv(t)
	e.page(t, "p2")
	write := func() error {
		_, err := e.s.apply(WithUnlocked(ctx, "p2"), "p1", Author{}, draftOps(t, `[{"op":"set","coll":"el","id":"x","data":{}}]`), mergeKind(), MaxOps)
		return err
	}
	must(t, write())
	_, err := e.db.Exec(`UPDATE pages SET locked_at = 5 WHERE id = 'p2'`)
	must(t, err)
	locked(t, "a write for a locked form", write())
}

type lockHello struct {
	Me struct{ CanEdit, CanSuggest, CanComment, CanDraft, Locked bool }
}

func (e *httpEnv) lockHello(t *testing.T, uid int64) (*sseConn, lockHello) {
	t.Helper()
	status, c := e.openStream(t, e.memberTok(e.page.ID, uid), 0)
	if status != 200 {
		t.Fatalf("stream = %d", status)
	}
	var h lockHello
	must(t, json.Unmarshal(c.next(t, "hello"), &h))
	return c, h
}

func TestOpenTabsFollowTheLock(t *testing.T) {
	ctx := context.Background()
	e, _ := newDraftEnv(t)
	k := e.srv.kinds["board"]
	k.ViewerWrites = true
	e.srv.kinds["board"] = k

	c, h := e.lockHello(t, e.editor.ID)
	if !h.Me.CanEdit || h.Me.Locked || !h.Me.CanDraft {
		t.Fatalf("open page: %+v", h.Me)
	}
	must(t, e.ps.Lock(ctx, e.owner, e.page.ID))
	c.waitClosed(t)
	c, h = e.lockHello(t, e.editor.ID)
	if h.Me.CanEdit || h.Me.CanSuggest || !h.Me.CanComment || !h.Me.Locked || !h.Me.CanDraft {
		t.Errorf("an editor on a locked page: %+v", h.Me)
	}
	if _, v := e.lockHello(t, e.viewer.ID); v.Me.CanSuggest || !v.Me.CanComment || !v.Me.Locked {
		t.Errorf("a viewer on a locked page: %+v", v.Me)
	}
	if n := len(e.srv.Editors(e.page.ID)); n != 0 {
		t.Errorf("%d editors on a locked page", n)
	}
	tok := e.liveTok(e.page.ID, e.editor.ID)
	status, body := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`)
	if status != 409 || !strings.Contains(body, `"locked":true`) || !strings.Contains(body, "chốt") {
		t.Errorf("a late op = %d %s", status, body)
	}
	must(t, e.ps.Unlock(ctx, e.owner, e.page.ID))
	c.waitClosed(t)
	if _, h = e.lockHello(t, e.editor.ID); !h.Me.CanEdit || h.Me.CanComment || h.Me.Locked {
		t.Errorf("after unlocking: %+v", h.Me)
	}
}

func TestEditorsMayCommentOnALockedPageOfAKindOnlyTheyWrite(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.Register(Board)
	must(t, e.ps.Lock(context.Background(), e.owner, e.page.ID))
	if _, h := e.lockHello(t, e.editor.ID); h.Me.CanEdit || !h.Me.CanComment {
		t.Errorf("an editor: %+v", h.Me)
	}
	if _, h := e.lockHello(t, e.viewer.ID); h.Me.CanComment {
		t.Errorf("a viewer: %+v", h.Me)
	}
	const op = `{"ops":[{"op":"set","coll":"comments","id":"c","data":{"x":1,"y":1,"text":"góp ý"}}]}`
	if status, body := e.post(t, e.liveTok(e.page.ID, e.viewer.ID), "ops", op); status != 403 {
		t.Errorf("a viewer's comment = %d %s", status, body)
	}
	if status, body := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "ops", op); status != 200 {
		t.Errorf("an editor's comment = %d %s", status, body)
	}
	k := Board
	k.Private = nil
	e.srv.Register(k)
	if _, h := e.lockHello(t, e.editor.ID); h.Me.CanComment {
		t.Errorf("a kind without comments: %+v", h.Me)
	}
}

func TestAStreamThatMissedTheLockEndsAtTheNextPing(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.ping = 20 * time.Millisecond
	c, _ := e.lockHello(t, e.viewer.ID)
	_, err := e.srv.store.db.Exec(`UPDATE pages SET locked_at = 5`)
	must(t, err)
	c.waitClosed(t)
}

func TestAnUnseededLockedPageStillOpens(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	k := e.srv.kinds["board"]
	k.ParseSeed = func([]byte) ([]Op, error) { return []Op{set("el", "a", `{}`)}, nil }
	e.srv.kinds["board"] = k
	must(t, e.ps.Lock(ctx, e.owner, e.page.ID))
	if _, h := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0); h.Seq != 1 {
		t.Errorf("seq = %d", h.Seq)
	}
}

func TestADraftOutlivesTheLock(t *testing.T) {
	ctx := context.Background()
	e, committed := newDraftEnv(t)
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	must(t, e.ps.Lock(ctx, e.owner, e.page.ID))
	_, err = e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"nháp"}}]`))
	must(t, err)
	before := len(e.snapshots(t))
	_, _, err = e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil)
	locked(t, "publishing", err)
	if len(*committed) != 0 || len(e.snapshots(t)) != before {
		t.Errorf("a refused publish wrote %v", *committed)
	}
	e.clock.add(DraftTTL + time.Hour)
	purge := func(want int) {
		t.Helper()
		if n, err := e.srv.store.PurgeDrafts(ctx, e.clock.now().Add(-DraftTTL)); err != nil || n != want {
			t.Errorf("purged %d %v, want %d", n, err, want)
		}
	}
	purge(0)
	must(t, e.ps.Unlock(ctx, e.owner, e.page.ID))
	purge(0)
	if _, _, err = e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil); err != nil || len(*committed) != 1 {
		t.Errorf("after unlocking: %v %v", err, *committed)
	}
}

func TestHandoverClosesPublicDataOfALockedPage(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	k := switchKind(e)
	e.srv.Register(k)
	_, err := e.srv.Update(ctx, e.owner.ID, e.page.ID, k.Name, MaxOps, func(int64, []Record) ([]Op, error) { return setPublic("1"), nil })
	must(t, err)
	must(t, e.ps.Lock(ctx, e.owner, e.page.ID))
	e.ps.SetLive(e.srv)
	req := pages.HandoverRequest{IDs: []string{e.page.ID}, To: e.editor.Email, Keep: pages.RoleView}
	h, err := e.ps.PlanHandover(ctx, e.owner, req)
	must(t, err)
	req.Confirm = h.Hash
	_, err = e.ps.HandOver(ctx, e.owner, req)
	must(t, err)
	if v := e.public(t); v != `{}` {
		t.Errorf("the page is still public after changing hands: %s", v)
	}
}

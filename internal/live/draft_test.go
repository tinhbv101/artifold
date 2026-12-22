package live

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func testDraftMerge(base, ours, theirs []Record, picks map[string]DraftPick) (DraftMerge, error) {
	index := func(recs []Record) map[string]string {
		m := map[string]string{}
		for _, r := range recs {
			m[r.ID] = string(r.Data)
		}
		return m
	}
	b, o, t := index(base), index(ours), index(theirs)
	var m DraftMerge
	for _, r := range ours {
		switch {
		case o[r.ID] == b[r.ID] || o[r.ID] == t[r.ID]:
		case t[r.ID] != b[r.ID] && picks[r.ID].Pick != "ours":
			m.Conflicts = append(m.Conflicts, DraftConflict{ID: r.ID, Kind: "edit", Base: b[r.ID], Ours: o[r.ID], Theirs: t[r.ID]})
		default:
			m.Ops = append(m.Ops, Op{Op: "set", Coll: "el", ID: r.ID, Data: r.Data})
		}
	}
	for id := range b {
		if _, kept := o[id]; !kept {
			m.Ops = append(m.Ops, Op{Op: "delete", Coll: "el", ID: id})
		}
	}
	return m, nil
}

func newDraftEnv(t *testing.T) (*httpEnv, *[]string) {
	t.Helper()
	e := newHTTPEnv(t)
	k := Board
	k.Validate, k.Colls = nil, nil
	k.Draft = &DraftRules{Coll: "el", Clean: func(r Record) Record { return r }, Merge: testDraftMerge,
		Check: func(d map[string]json.RawMessage) error {
			if d["bad"] != nil {
				return errors.New("không nhận bad")
			}
			return nil
		}}
	e.srv.Register(k)
	var committed []string
	e.srv.onCommit = func(pageID, kind string, a Author, res Result) {
		for _, r := range res.Applied {
			committed = append(committed, string(r.Data))
		}
	}
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"một"}},{"op":"set","coll":"el","id":"b","data":{"v":"hai"}}]`)
	committed = nil
	return e, &committed
}

func draftOps(t *testing.T, s string) []Op {
	t.Helper()
	var o []Op
	must(t, json.Unmarshal([]byte(s), &o))
	return o
}

func liveText(t *testing.T, e *httpEnv) string {
	t.Helper()
	_, recs, err := e.srv.store.Snapshot(context.Background(), e.page.ID)
	must(t, err)
	b, _ := json.Marshal(recs)
	return string(b)
}

func TestDraftStaysPrivateUntilPublished(t *testing.T) {
	e, committed := newDraftEnv(t)
	ctx := context.Background()
	d, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	if d.BaseSeq != 1 || len(d.Records) != 2 {
		t.Fatalf("draft = %+v", d)
	}
	seq, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"BÍ-MẬT"}},{"op":"delete","coll":"el","id":"b"},{"op":"set","coll":"el","id":"c","data":{"v":"mới"}}]`))
	must(t, err)
	if seq != 1 {
		t.Fatalf("draft seq = %d", seq)
	}
	if strings.Contains(liveText(t, e), "BÍ-MẬT") || len(*committed) != 0 {
		t.Fatalf("draft leaked into the live page: %s %v", liveText(t, e), *committed)
	}
	if _, err := e.srv.DraftRead(ctx, e.owner.ID, e.page.ID); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("owner read the editor's draft: %v", err)
	}
	_, h := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	if b, _ := json.Marshal(h.Snapshot); strings.Contains(string(b), "BÍ-MẬT") {
		t.Fatal("owner stream shows the draft")
	}
	_, err = e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	_, ph := e.stream(t, e.pubTok(), 0)
	if b, _ := json.Marshal(ph.Snapshot); strings.Contains(string(b), "BÍ-MẬT") {
		t.Fatal("public stream shows the draft")
	}
	if _, raw := e.streamRaw(t, "stream", e.renderTok(e.page.ID, e.owner.ID)); strings.Contains(string(raw), "BÍ-MẬT") {
		t.Fatal("thumbnail render shows the draft")
	}
	if _, raw := e.streamRaw(t, "draft/stream", e.renderTok(e.page.ID, e.editor.ID)); raw != nil {
		t.Fatal("render token opened a draft stream")
	}
	got, err := e.srv.DraftRead(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	if b, _ := json.Marshal(got.Records); got.Seq != 1 || !strings.Contains(string(b), "BÍ-MẬT") || len(got.Records) != 2 {
		t.Fatalf("own draft = %+v", got)
	}

	e.clock.add(time.Minute)
	pub, dropped, err := e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil)
	must(t, err)
	if pub != 2 || len(dropped) != 0 {
		t.Fatalf("publish seq = %d dropped = %v", pub, dropped)
	}
	txt := liveText(t, e)
	if !strings.Contains(txt, "BÍ-MẬT") || !strings.Contains(txt, "mới") || strings.Contains(txt, "hai") {
		t.Fatalf("after publish: %s", txt)
	}
	snaps := e.snapshots(t)
	if len(snaps) == 0 || snaps[0].Reason != "draft" || snaps[0].Seq != 1 {
		t.Fatalf("snapshot before publish = %+v", snaps)
	}
	if _, err := e.srv.DraftRead(ctx, e.editor.ID, e.page.ID); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("draft kept after publish: %v", err)
	}
}

func TestDraftNeedsEditRole(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	if _, err := e.srv.DraftStart(ctx, e.viewer.ID, e.page.ID); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("viewer start: %v", err)
	}
	if st, body := e.post(t, e.liveTok(e.page.ID, e.viewer.ID), "draft/start", `{}`); st != 403 {
		t.Fatalf("viewer POST start = %d %s", st, body)
	}
	if st, _ := e.openStream(t, e.memberTok(e.page.ID, e.viewer.ID), 0); st != 200 {
		t.Fatalf("viewer main stream = %d", st)
	}
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	must(t, e.ps.SetShare(ctx, e.owner, e.page.ID, e.editor.Email, pages.RoleView))
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":1}}]`)); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("demoted editor wrote: %v", err)
	}
	if _, _, err := e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("demoted editor published: %v", err)
	}
	must(t, e.srv.DraftDiscard(ctx, e.editor.ID, e.page.ID))
}

func TestDraftConflictNeedsPick(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	_, _, err = e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"nháp"}}]`))
	must(t, err)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"chung"}}]`)
	e.clock.add(time.Minute)
	before := len(e.snapshots(t))
	_, _, err = e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil)
	if n := len(e.snapshots(t)); n != before {
		t.Fatalf("a refused publish took a snapshot: %d -> %d", before, n)
	}
	var ce *DraftConflictError
	if !errors.As(err, &ce) || len(ce.Conflicts) != 1 || ce.Conflicts[0].ID != "a" {
		t.Fatalf("publish err = %v", err)
	}
	if !strings.Contains(liveText(t, e), "chung") {
		t.Fatal("refused publish changed the page")
	}
	st, body := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "draft/publish", `{}`)
	if st != 409 || !strings.Contains(body, `"conflicts"`) {
		t.Fatalf("HTTP publish = %d %s", st, body)
	}
	e.clock.add(time.Second)
	st, body = e.post(t, e.liveTok(e.page.ID, e.editor.ID), "draft/publish", `{"picks":{"a":{"pick":"ours"}}}`)
	if st != 200 || !strings.Contains(liveText(t, e), "nháp") {
		t.Fatalf("publish with pick = %d %s; live %s", st, body, liveText(t, e))
	}
}

func TestDraftOnePerUserAndDiscard(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	_, _, err = e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"giữ"}}]`))
	must(t, err)
	again, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	if b, _ := json.Marshal(again.Records); !strings.Contains(string(b), "giữ") || again.Seq != 1 {
		t.Fatalf("second start replaced the draft: %+v", again)
	}
	_, err = e.srv.DraftStart(ctx, e.owner.ID, e.page.ID)
	must(t, err)
	must(t, e.srv.DraftDiscard(ctx, e.editor.ID, e.page.ID))
	if _, err := e.srv.DraftRead(ctx, e.editor.ID, e.page.ID); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("discarded draft read: %v", err)
	}
	if _, err := e.srv.DraftRead(ctx, e.owner.ID, e.page.ID); err != nil {
		t.Fatalf("discard removed another user's draft: %v", err)
	}
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":1}}]`)); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("write without a draft: %v", err)
	}
}

func TestDraftWriteRules(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	var refused *RefusedError
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"bad":1}}]`)); !errors.As(err, &refused) {
		t.Fatalf("Check not applied: %v", err)
	}
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"comments","id":"c1","data":{"t":1}}]`)); !errors.As(err, &refused) {
		t.Fatalf("other collection accepted: %v", err)
	}
	_, skipped, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"patch","coll":"el","id":"zz","fields":{"v":1}},{"op":"patch","coll":"el","id":"a","fields":{"w":2}}]`))
	must(t, err)
	if !slices.Equal(skipped, []string{"zz"}) {
		t.Fatalf("skipped = %v", skipped)
	}
	d, err := e.srv.DraftRead(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	if b, _ := json.Marshal(d.Records); !strings.Contains(string(b), `"w":2`) {
		t.Fatalf("patch lost: %s", b)
	}
}

func TestDraftPurge(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	e.clock.add(20 * 24 * time.Hour)
	_, err = e.srv.DraftStart(ctx, e.owner.ID, e.page.ID)
	must(t, err)
	e.clock.add(15 * 24 * time.Hour)
	n, err := e.srv.store.PurgeDrafts(ctx, e.clock.now().Add(-DraftTTL))
	must(t, err)
	if n != 1 {
		t.Fatalf("purged %d", n)
	}
	if _, err := e.srv.DraftRead(ctx, e.editor.ID, e.page.ID); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("stale draft kept: %v", err)
	}
	if _, err := e.srv.DraftRead(ctx, e.owner.ID, e.page.ID); err != nil {
		t.Fatalf("fresh draft purged: %v", err)
	}
}

func TestDraftHTTP(t *testing.T) {
	e, _ := newDraftEnv(t)
	lt := e.liveTok(e.page.ID, e.editor.ID)
	if st, body := e.post(t, lt, "draft/ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{"v":1}}]}`); st != 404 || !strings.Contains(body, "nodraft") {
		t.Fatalf("ops without draft = %d %s", st, body)
	}
	if st, body := e.post(t, lt, "draft/start", `{}`); st != 200 {
		t.Fatalf("start = %d %s", st, body)
	}
	_, h := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	var flag struct{ Draft bool }
	_, raw := e.streamRaw(t, "stream", e.memberTok(e.page.ID, e.editor.ID))
	must(t, json.Unmarshal(raw, &flag))
	if !flag.Draft || h.Seq != 1 {
		t.Fatalf("main hello does not offer the draft: %s", raw)
	}
	_, raw = e.streamRaw(t, "stream", e.memberTok(e.page.ID, e.owner.ID))
	if strings.Contains(string(raw), `"draft"`) {
		t.Fatalf("owner hello mentions a draft: %s", raw)
	}
	st, body := e.post(t, lt, "draft/ops", `{"ops":[{"op":"set","coll":"el","id":"n","data":{"v":"nháp"}}],"client_batch_id":"x:1"}`)
	if st != 200 || !strings.Contains(body, `"seq":1`) {
		t.Fatalf("ops = %d %s", st, body)
	}
	_, raw = e.streamRaw(t, "draft/stream", e.memberTok(e.page.ID, e.editor.ID))
	var dh helloMsg
	must(t, json.Unmarshal(raw, &dh))
	if dh.Seq != 1 || dh.Snapshot == nil || len(*dh.Snapshot) != 3 || !dh.Me.CanEdit || dh.LiveToken == "" {
		t.Fatalf("draft hello = %s", raw)
	}
	if st, _ := e.streamRaw(t, "draft/stream", e.memberTok(e.page.ID, e.owner.ID)); st != 404 {
		t.Fatalf("owner opened the editor's draft: %d", st)
	}
	if st, _ := e.streamRaw(t, "draft/stream", e.pubTok()); st != 403 {
		t.Fatalf("public token opened a draft stream: %d", st)
	}
	if st, _ := e.post(t, lt, "draft/discard", `{}`); st != 204 {
		t.Fatalf("discard = %d", st)
	}
}

func (e *httpEnv) streamRaw(t *testing.T, route, tok string) (int, []byte) {
	t.Helper()
	status, c := e.openRoute(t, route, tok)
	if status != 200 {
		return status, nil
	}
	defer c.cancel()
	return 200, c.next(t, "hello")
}

func TestDraftsRespectTheOwnersQuotaAndStartRate(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	must(t, e.ps.SetQuota(ctx, admin, e.owner.ID, 1))
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"x"}}]`)); !errors.Is(err, ErrLimit) {
		t.Errorf("draft write over quota = %v", err)
	}
	if _, _, err := e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"delete","coll":"el","id":"a"}]`)); err != nil {
		t.Errorf("deleting over quota = %v", err)
	}
	if _, err := e.srv.DraftStart(ctx, e.owner.ID, e.page.ID); !errors.Is(err, ErrLimit) {
		t.Errorf("draft start over quota = %v", err)
	}
	must(t, e.ps.SetQuota(ctx, admin, e.owner.ID, 0))
	e.clock.add(time.Minute)
	limited := false
	for range 10 {
		must(t, e.srv.DraftDiscard(ctx, e.editor.ID, e.page.ID))
		_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
		limited = limited || errors.Is(err, ErrRate)
	}
	if !limited {
		t.Error("starting drafts in a loop is never limited")
	}
	e.clock.add(time.Minute)
	if _, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID); err != nil {
		t.Errorf("start after the wait = %v", err)
	}
}

func TestDraftPublishIsAudited(t *testing.T) {
	e, _ := newDraftEnv(t)
	ctx := context.Background()
	var got []string
	e.srv.OnAudit(func(_ context.Context, uid int64, action, page string, _ map[string]any) {
		if uid == e.editor.ID && page == e.page.ID {
			got = append(got, action)
		}
	})
	_, err := e.srv.DraftStart(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	_, _, err = e.srv.DraftWrite(ctx, e.editor.ID, e.page.ID, draftOps(t, `[{"op":"set","coll":"el","id":"a","data":{"v":"x"}}]`))
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("private work was audited: %v", got)
	}
	_, _, err = e.srv.DraftPublish(ctx, e.editor.ID, e.page.ID, nil)
	must(t, err)
	if !slices.Equal(got, []string{"draft_publish"}) {
		t.Errorf("audit = %v", got)
	}
}

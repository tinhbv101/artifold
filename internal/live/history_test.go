package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func (e *httpEnv) snapshots(t *testing.T) []Snapshot {
	t.Helper()
	got, err := e.srv.History(context.Background(), e.viewer.ID, e.page.ID)
	must(t, err)
	return got
}

func (e *httpEnv) browserWrite(t *testing.T, a Author, ops ...Op) {
	t.Helper()
	_, err := e.srv.write(context.Background(), e.page.ID, "board", a, ops)
	must(t, err)
}

func elOps(n int, text string) []Op {
	ops := make([]Op, n)
	for i := range ops {
		ops[i] = set("elements", fmt.Sprintf("e%d", i), `{"type":"text","x":0,"y":0,"text":"`+text+`"}`)
	}
	return ops
}

func TestSnapshotCadence(t *testing.T) {
	e := newHTTPEnv(t)
	ed := Author{ID: e.editor.ID, Name: "editor"}
	e.browserWrite(t, ed, set("elements", "a", `{"v":1}`))
	if n := len(e.snapshots(t)); n != 0 {
		t.Fatalf("empty store before the first batch: %d snapshots", n)
	}
	e.clock.add(time.Minute)
	e.browserWrite(t, ed, set("elements", "a", `{"v":2}`))
	got := e.snapshots(t)
	if len(got) != 1 || got[0].Seq != 1 || got[0].Reason != "auto" || got[0].AuthorID != e.editor.ID || got[0].Author != "editor" {
		t.Fatalf("first auto snapshot = %+v", got)
	}
	for range 5 {
		e.clock.add(time.Minute)
		e.browserWrite(t, ed, set("elements", "a", `{"v":3}`), set("elements", "b", `{"v":3}`))
	}
	if n := len(e.snapshots(t)); n != 1 {
		t.Fatalf("within 10 minutes: %d snapshots", n)
	}
	e.clock.add(5 * time.Minute)
	e.browserWrite(t, ed, set("elements", "c", `{"v":1}`))
	if got := e.snapshots(t); len(got) != 2 || got[0].Seq <= got[1].Seq {
		t.Fatalf("after 10 minutes = %+v", got)
	}
	e.browserWrite(t, ed, elOps(30, "drag")...)
	if n := len(e.snapshots(t)); n != 2 {
		t.Fatalf("a large browser batch is not an MCP batch: %d snapshots", n)
	}
}

func TestCommentsAloneTakeNoSnapshot(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	ed, other := Author{ID: e.editor.ID, Name: "editor"}, Author{ID: e.owner.ID, Name: "owner"}
	note := func(id string) Op { return set("comments", id, `{"x":1,"y":1,"text":"`+id+`"}`) }
	e.browserWrite(t, ed, set("elements", "a", `{"v":1}`))
	e.clock.add(time.Hour)
	e.browserWrite(t, ed, set("elements", "a", `{"v":2}`))
	for _, locked := range []bool{true, false} {
		if locked {
			must(t, e.ps.Lock(ctx, e.owner, e.page.ID))
		}
		for n := range 25 {
			e.clock.add(24 * time.Hour)
			e.browserWrite(t, other, note(fmt.Sprintf("c%v%d", locked, n)))
		}
		if locked {
			must(t, e.ps.Unlock(ctx, e.owner, e.page.ID))
		}
	}
	first := e.snapshots(t)
	if len(first) != 1 || first[0].Seq != 1 {
		t.Fatalf("after comments only: %+v", first)
	}

	e.browserWrite(t, ed, note("cmixed"), set("elements", "a", `{"v":3}`))
	got := e.snapshots(t)
	if len(got) != 2 || got[0].Author != "editor" {
		t.Fatalf("before the next change: %+v, want one snapshot named after who made the content", got)
	}
	e.clock.add(time.Hour)
	_, err := e.srv.Restore(ctx, e.editor.ID, e.page.ID, got[0].ID)
	must(t, err)
	_, recs, err := e.srv.store.Snapshot(ctx, e.page.ID)
	must(t, err)
	notes, a := 0, ""
	for _, r := range recs {
		if r.Coll == "comments" {
			notes++
		} else if r.ID == "a" {
			a = string(r.Data)
		}
	}
	if notes != 51 || a != `{"v":2}` {
		t.Errorf("restored to %s with %d comments", a, notes)
	}
}

func TestSnapshotBeforeBigAPIBatch(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"seed","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"seed","data":{"v":2}}]`)
	base := len(e.snapshots(t))
	_, err := e.srv.Write(c, e.editor.ID, e.page.ID, elOps(BigBatch, "x"))
	must(t, err)
	if n := len(e.snapshots(t)); n != base {
		t.Fatalf("%d ops took a snapshot", BigBatch)
	}
	e.clock.add(BatchGap)
	_, err = e.srv.Write(c, e.editor.ID, e.page.ID, elOps(BigBatch+1, "y"))
	must(t, err)
	got := e.snapshots(t)
	if len(got) != base+1 || got[0].Reason != "batch" {
		t.Fatalf("after %d ops = %+v", BigBatch+1, got)
	}
	e.clock.add(time.Second)
	_, err = e.srv.Write(c, e.editor.ID, e.page.ID, elOps(BigBatch+1, "w"))
	must(t, err)
	if n := len(e.snapshots(t)); n != base+1 {
		t.Fatalf("a second big batch within %v took a snapshot: %d", BatchGap, n)
	}
	e.clock.add(BatchGap)
	_, err = e.srv.Update(c, e.editor.ID, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) {
		return elOps(BigBatch+1, "z"), nil
	})
	must(t, err)
	if got := e.snapshots(t); len(got) != base+2 || got[0].Reason != "batch" {
		t.Fatalf("after Update = %+v", got)
	}
}

func TestThinSnapshots(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, historyZone)
	var rows []snapRow
	id := int64(0)
	add := func(at time.Time) {
		id++
		rows = append(rows, snapRow{id, at.Unix()})
	}
	add(now.Add(-72 * time.Hour))
	add(now.Add(-71 * time.Hour))
	add(now.Add(-48 * time.Hour))
	add(now.Add(-25 * time.Hour))
	add(now.Add(-23 * time.Hour))
	add(now.Add(-time.Hour))
	add(now.Add(-time.Minute))
	drop := thin(rows, now, 50, 20)
	slices.Sort(drop)
	if !slices.Equal(drop, []int64{1, 4}) {
		t.Fatalf("drop = %v, want the older of day -3 and the day-old one sharing a recent day", drop)
	}
	rows = nil
	id = 0
	for i := range 60 {
		add(now.Add(-time.Duration(60-i) * time.Minute))
	}
	drop = thin(rows, now, 50, 20)
	slices.Sort(drop)
	if len(drop) != 10 || drop[0] != 1 || drop[9] != 10 {
		t.Fatalf("cap drop = %v", drop)
	}
}

func TestRestoreOps(t *testing.T) {
	k := Kind{Private: []string{"comments"}, SoftDelete: []string{"artboards"}}
	rec := func(coll, id, data string) Record { return Record{Coll: coll, ID: id, Data: json.RawMessage(data)} }
	cur := []Record{
		rec("elements", "same", `{"a":1}`),
		rec("elements", "changed", `{"a":2}`),
		rec("elements", "new", `{"a":3}`),
		rec("artboards", "fresh", `{"name":"x"}`),
		rec("artboards", "gone", `{"name":"y","gone":1}`),
		rec("comments", "c1", `{"text":"later"}`),
	}
	target := []Record{
		rec("elements", "same", `{"a":1}`),
		rec("elements", "changed", `{"a":1}`),
		rec("elements", "removed", `{"a":4}`),
		rec("comments", "c0", `{"text":"old"}`),
	}
	got, _ := json.Marshal(restoreOps(k, cur, target))
	want := `[{"op":"patch","coll":"artboards","id":"fresh","fields":{"gone":1}},` +
		`{"op":"set","coll":"elements","id":"changed","data":{"a":1}},` +
		`{"op":"delete","coll":"elements","id":"new"},` +
		`{"op":"set","coll":"elements","id":"removed","data":{"a":4}}]`
	if string(got) != want {
		t.Fatalf("ops =\n%s\nwant\n%s", got, want)
	}
}

func TestRestore(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}},{"op":"set","coll":"elements","id":"b","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}},{"op":"delete","coll":"elements","id":"b"},{"op":"set","coll":"elements","id":"n","data":{"v":1}}]`)
	snaps := e.snapshots(t)
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	if _, err := e.srv.Restore(c, e.viewer.ID, e.page.ID, snaps[0].ID); !errors.Is(err, pages.ErrForbidden) {
		t.Fatalf("viewer restore = %v", err)
	}
	other, err := e.ps.Create(c, e.owner, "b2", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	if _, err := e.srv.Restore(c, e.owner.ID, other.ID, snaps[0].ID); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("snapshot of another page = %v", err)
	}

	watch, _ := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	done, err := e.srv.Restore(c, e.editor.ID, e.page.ID, snaps[0].ID)
	must(t, err)
	seq := done.Seq
	var b batchMsg
	must(t, json.Unmarshal(watch.next(t, "batch"), &b))
	if b.Seq != seq || b.By.ID != e.editor.ID || len(b.Ops) != 3 {
		t.Fatalf("broadcast = %+v", b)
	}
	_, recs, err := e.srv.store.Snapshot(c, e.page.ID)
	must(t, err)
	state := map[string]string{}
	for _, r := range recs {
		state[r.ID] = string(r.Data)
	}
	if len(state) != 2 || state["a"] != `{"v":1}` || state["b"] != `{"v":1}` {
		t.Fatalf("restored state = %v", state)
	}
	after := e.snapshots(t)
	if len(after) != 2 || after[0].Reason != "restore" || after[0].Seq != seq-1 {
		t.Fatalf("undo snapshot = %+v", after)
	}
	_, err = e.srv.Restore(c, e.owner.ID, e.page.ID, after[0].ID)
	must(t, err)
	_, recs, err = e.srv.store.Snapshot(c, e.page.ID)
	must(t, err)
	if len(recs) != 2 || !slices.ContainsFunc(recs, func(r Record) bool { return r.ID == "n" }) {
		t.Fatalf("undo by restore = %+v", recs)
	}
}

func TestHistoryNeedsAccess(t *testing.T) {
	e := newHTTPEnv(t)
	stranger := e.user(t, "stranger@example.com")
	if _, err := e.srv.History(context.Background(), stranger.ID, e.page.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("stranger = %v", err)
	}
}

func TestCheckpointRoute(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	if st, body := e.post(t, e.liveTok(e.page.ID, e.viewer.ID), "checkpoint", "{}"); st != 403 {
		t.Fatalf("viewer = %d %s", st, body)
	}
	if st, body := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "checkpoint", "{}"); st != 204 {
		t.Fatalf("editor = %d %s", st, body)
	}
	got := e.snapshots(t)
	if len(got) != 1 || got[0].Reason != "checkpoint" {
		t.Fatalf("snapshots = %+v", got)
	}
	if st, _ := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "checkpoint", "{}"); st != 429 {
		t.Fatalf("repeat = %d", st)
	}
	e.clock.add(time.Minute)
	if st, _ := e.post(t, e.liveTok(e.page.ID, e.editor.ID), "checkpoint", "{}"); st != 204 {
		t.Fatalf("unchanged later = %d", st)
	}
	if n := len(e.snapshots(t)); n != 1 {
		t.Fatalf("unchanged seq took another snapshot: %d", n)
	}
}

func TestSnapshotPreviewStream(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snap := e.snapshots(t)[0]
	tok := func(page string, uid, id int64) string {
		return content.Sign(e.key, content.Token{PageID: page, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: uid, Snapshot: id})
	}
	c, h := e.stream(t, tok(e.page.ID, e.viewer.ID, snap.ID), 0)
	if h.Snapshot == nil || len(*h.Snapshot) != 1 || string((*h.Snapshot)[0].Data) != `{"v":1}` || h.Me.CanEdit || h.LiveToken != "" {
		t.Fatalf("hello = %+v", h)
	}
	c.waitClosed(t)
	stranger := e.user(t, "stranger@example.com")
	if st, _ := e.openStream(t, tok(e.page.ID, stranger.ID, snap.ID), 0); st != 403 {
		t.Fatalf("stranger = %d", st)
	}
	other, err := e.ps.Create(context.Background(), e.owner, "b2", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	if st, _ := e.openStream(t, tok(other.ID, e.owner.ID, snap.ID), 0); st != 404 {
		t.Fatalf("another page's snapshot = %d", st)
	}
	if h.Seq != snap.Seq {
		t.Fatalf("seq = %d, want %d", h.Seq, snap.Seq)
	}
}

func TestRapidRestoresKeepDailySnapshots(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":0}}]`)
	for i := 1; i <= 5; i++ {
		e.clock.add(SnapshotEvery + time.Minute)
		e.write(t, fmt.Sprintf(`[{"op":"set","coll":"elements","id":"a","data":{"v":%d}}]`, i))
	}
	old := e.snapshots(t)
	if len(old) != 5 {
		t.Fatalf("setup snapshots = %d", len(old))
	}
	for i, sn := range old {
		_, err := e.srv.store.db.Exec(`UPDATE live_snapshots SET created_at = created_at - ? WHERE id = ?`, int64(i+2)*86400, sn.ID)
		must(t, err)
	}
	if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, old[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, old[1].ID); !errors.Is(err, ErrRate) {
		t.Fatalf("restore within %v = %v", restoreGap, err)
	}
	for i := range 60 {
		e.clock.add(restoreGap)
		if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, old[i%2].ID); err != nil {
			t.Fatalf("restore %d: %v", i, err)
		}
	}
	after := e.snapshots(t)
	if len(after) > KeepSnapshots {
		t.Fatalf("%d snapshots kept, cap %d", len(after), KeepSnapshots)
	}
	for _, sn := range old {
		if !slices.ContainsFunc(after, func(a Snapshot) bool { return a.ID == sn.ID }) {
			t.Errorf("daily snapshot %d (%v) was pushed out", sn.ID, sn.At)
		}
	}
}

func TestRestoreRefusesAnotherKind(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snap := e.snapshots(t)[0]
	var kind string
	must(t, e.srv.store.db.QueryRow(`SELECT kind FROM live_snapshots WHERE id = ?`, snap.ID).Scan(&kind))
	if kind != "board" {
		t.Fatalf("stored kind = %q", kind)
	}
	_, err := e.srv.store.db.Exec(`UPDATE live_snapshots SET kind = 'sheet' WHERE id = ?`, snap.ID)
	must(t, err)
	if _, err := e.srv.Restore(context.Background(), e.editor.ID, e.page.ID, snap.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("restore of a sheet snapshot on a board = %v", err)
	}
	tok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: e.viewer.ID, Snapshot: snap.ID})
	if st, _ := e.openStream(t, tok, 0); st != 404 {
		t.Fatalf("preview of another kind = %d", st)
	}
}

func TestSnapshotTokenGivesNoMoreThanMemberToken(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snap := e.snapshots(t)[0]
	tok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: e.viewer.ID, Snapshot: snap.ID})
	if st, body := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"elements","id":"x","data":{"v":1}}]}`); st != 403 {
		t.Fatalf("write with a snapshot token = %d %s", st, body)
	}
	if st, _ := e.libGet(t, tok); st != 403 {
		t.Fatalf("library with a snapshot token = %d", st)
	}
	must(t, e.users.RemoveAllowed(context.Background(), e.viewer.Email))
	if st, _ := e.openStream(t, tok, 0); st != 403 {
		t.Fatalf("snapshot token after the member lost access = %d", st)
	}
}

func TestSnapshotPreviewRateLimited(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snap := e.snapshots(t)[0]
	tok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: e.viewer.ID, Snapshot: snap.ID})
	last := 0
	for range previewPerSecond + 1 {
		last, _ = e.openStream(t, tok, 0)
	}
	if last != 429 {
		t.Fatalf("burst of previews = %d", last)
	}
	for range previewPerSecond {
		if !e.srv.AllowPreview(e.viewer.ID) {
			t.Fatal("preview endpoint refused within budget")
		}
	}
	if e.srv.AllowPreview(e.viewer.ID) {
		t.Fatal("preview endpoint allowed over budget")
	}
}

type namesBase = Access

type hookedNames struct {
	namesBase
	hook func(id int64) error
}

func (h hookedNames) UserName(ctx context.Context, id int64) (string, error) {
	if err := h.hook(id); err != nil {
		return "", err
	}
	return h.namesBase.UserName(ctx, id)
}

func TestSlowSnapshotDoesNotBlockOtherPages(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	other, err := e.ps.Create(c, e.owner, "b2", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	owner, ed := Author{ID: e.owner.ID, Name: "owner"}, Author{ID: e.editor.ID, Name: "editor"}
	writeTo := func(page string, a Author, v int) error {
		_, err := e.srv.write(c, page, "board", a, []Op{set("elements", "a", fmt.Sprintf(`{"v":%d}`, v))})
		return err
	}
	must(t, writeTo(e.page.ID, owner, 1))
	must(t, writeTo(other.ID, ed, 1))
	e.clock.add(time.Minute)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e.srv.pages = hookedNames{e.srv.pages, func(id int64) error {
		if id == e.owner.ID {
			once.Do(func() { close(entered) })
			<-release
		}
		return nil
	}}
	slow := make(chan error, 1)
	go func() { slow <- writeTo(e.page.ID, owner, 2) }()
	<-entered
	done := make(chan error, 2)
	go func() {
		done <- writeTo(other.ID, ed, 2)
		done <- writeTo(e.page.ID, ed, 3)
	}()
	for range 2 {
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("a slow snapshot blocked writes")
		}
	}
	close(release)
	must(t, <-slow)
	got, err := e.srv.History(c, e.owner.ID, other.ID)
	must(t, err)
	if len(got) != 1 {
		t.Fatalf("other page snapshots = %+v", got)
	}
	if n := len(e.snapshots(t)); n != 1 {
		t.Fatalf("slow page snapshots = %d", n)
	}
}

func TestHistoryListsOnlyThePageKind(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	_, err := e.srv.store.db.Exec(`UPDATE live_snapshots SET kind = 'sheet'`)
	must(t, err)
	if got := e.snapshots(t); len(got) != 0 {
		t.Fatalf("snapshots of another kind listed: %+v", got)
	}
}

func TestFailedRestoreKeepsTheGapOpen(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snap := e.snapshots(t)[0]
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":3}}]`)
	broken := errors.New("names down")
	fail := true
	e.srv.pages = hookedNames{e.srv.pages, func(id int64) error {
		if fail && id == e.owner.ID {
			return broken
		}
		return nil
	}}
	if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, snap.ID); !errors.Is(err, broken) {
		t.Fatalf("restore with a failing snapshot = %v", err)
	}
	fail = false
	if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, snap.ID); err != nil {
		t.Fatalf("restore after a failed one = %v", err)
	}
	if _, err := e.srv.Restore(c, e.editor.ID, e.page.ID, snap.ID); !errors.Is(err, ErrRate) {
		t.Fatalf("restore right after a successful one = %v", err)
	}
}

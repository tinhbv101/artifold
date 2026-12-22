package live

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/pages"
)

const boardShell = `<!DOCTYPE html><script src="/_rt/whiteboard@1.js"></script>`

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type httpEnv struct {
	key                   []byte
	clock                 *testClock
	users                 *auth.Store
	ps                    *pages.Service
	hub                   *Hub
	srv                   *Server
	url                   string
	owner, editor, viewer auth.User
	page                  pages.Page
}

func newHTTPEnv(t *testing.T) *httpEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &httpEnv{key: []byte("test-key"), clock: &testClock{t: time.Unix(1_800_000_000, 0)}}
	e.users = auth.NewStore(d, "admin@example.com", time.Hour, e.clock.now)
	e.ps = pages.NewService(d, e.users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, Markers(testKinds), e.clock.now)
	e.hub = NewHub()
	e.ps.OnAccessChange(e.hub.CloseAll)
	board := Board
	board.Validate, board.Colls = nil, nil
	e.srv = NewServer(NewStore(d, e.clock.now), e.hub, testAccess{e.ps, e.users}, e.key, []Kind{board}, e.clock.now)
	e.owner, e.editor, e.viewer = e.user(t, "owner@example.com"), e.user(t, "editor@example.com"), e.user(t, "viewer@example.com")
	ctx := context.Background()
	e.page, err = e.ps.Create(ctx, e.owner, "board", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	must(t, e.ps.SetShare(ctx, e.owner, e.page.ID, e.editor.Email, pages.RoleEdit))
	must(t, e.ps.SetShare(ctx, e.owner, e.page.ID, e.viewer.Email, pages.RoleView))

	// Short server timeouts prove streams clear their deadlines.
	ts := httptest.NewUnstartedServer(content.NewHandler(e.key, e.ps.FileOnDisk, nil, nil, e.srv, e.ps.PublicGenValid, e.clock.now))
	ts.Config.ReadTimeout, ts.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	ts.Start()
	t.Cleanup(func() { e.hub.Shutdown(); ts.Close() })
	e.url = ts.URL
	return e
}

type testAccess struct {
	*pages.Service
	users *auth.Store
}

func (a testAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *httpEnv) user(t *testing.T, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	must(t, e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
	must(t, err)
	return u
}

func (e *httpEnv) memberTok(pageID string, uid int64) string {
	return content.Sign(e.key, content.Token{PageID: pageID, Version: 1, Exp: e.clock.now().Add(15 * time.Minute), UserID: uid, Shell: true})
}

func (e *httpEnv) liveTok(pageID string, uid int64) string {
	return content.SignLive(e.key, content.LiveToken{PageID: pageID, UserID: uid, Exp: e.clock.now().Add(LiveTokenTTL), Shell: true})
}

type sseEvent struct {
	name string
	data []byte
}

type sseConn struct {
	events chan sseEvent
	cancel func()
}

type helloMsg struct {
	Seq int64
	Me  struct {
		ID                  int64
		Name, Color, Client string
		CanEdit, Owner      bool
	}
	LiveToken string
	Title     string
	Snapshot  *[]Record
	Changes   *[]Record
}

type batchMsg struct {
	Seq int64
	By  struct {
		ID   int64
		Name string
	}
	Ops []Op
}

type presenceMsg struct {
	Client string
	Gone   bool
	By     struct {
		ID          int64
		Name, Color string
	}
	Cursor    *cursor
	Selection []string
	Laser     []cursor
}

// openStream returns the status and, on 200, a live event reader.
func (e *httpEnv) openStream(t *testing.T, tok string, since int64) (int, *sseConn) {
	t.Helper()
	return e.openRoute(t, fmt.Sprintf("stream?since=%d", since), tok)
}

func (e *httpEnv) openRoute(t *testing.T, route, tok string) (int, *sseConn) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/t/%s/_live/%s", e.url, tok, route), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		cancel()
		return resp.StatusCode, nil
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", resp.Header)
	}
	c := &sseConn{events: make(chan sseEvent, 100), cancel: cancel}
	t.Cleanup(cancel)
	go func() {
		defer close(c.events)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 4<<20)
		var ev sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.data = []byte(line[6:])
			case line == "" && ev.name != "":
				c.events <- ev
				ev = sseEvent{}
			}
		}
	}()
	return 200, c
}

func (e *httpEnv) stream(t *testing.T, tok string, since int64) (*sseConn, helloMsg) {
	t.Helper()
	status, c := e.openStream(t, tok, since)
	if status != 200 {
		t.Fatalf("stream status %d", status)
	}
	var h helloMsg
	must(t, json.Unmarshal(c.next(t, "hello"), &h))
	return c, h
}

func (c *sseConn) next(t *testing.T, name string) []byte {
	t.Helper()
	select {
	case ev, ok := <-c.events:
		if !ok {
			t.Fatalf("stream closed waiting for %s", name)
		}
		if ev.name != name {
			t.Fatalf("got event %s %s, want %s", ev.name, ev.data, name)
		}
		return ev.data
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", name)
	}
	return nil
}

func (c *sseConn) waitClosed(t *testing.T) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, ok := <-c.events:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("stream still open")
		}
	}
}

func (e *httpEnv) post(t *testing.T, tok, route, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(e.url+"/t/"+tok+"/_live/"+route, "text/plain", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" || resp.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("CORS headers %v", resp.Header)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *httpEnv) write(t *testing.T, ops string) {
	t.Helper()
	var o []Op
	must(t, json.Unmarshal([]byte(ops), &o))
	_, err := e.srv.write(context.Background(), e.page.ID, "board", Author{ID: e.owner.ID, Name: "owner"}, o)
	must(t, err)
}

func TestStreamHelloSnapshot(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"x":1}},{"op":"set","coll":"el","id":"b","data":{"x":2}}]`)

	_, h := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	if h.Seq != 1 || h.Snapshot == nil || len(*h.Snapshot) != 2 || h.Changes != nil {
		t.Fatalf("hello = %+v", h)
	}
	if !h.Me.CanEdit || h.Me.Owner || h.Me.ID != e.editor.ID || h.Me.Name != "editor" || h.Me.Client == "" || h.Me.Color != colorFor(e.editor.ID) {
		t.Errorf("me = %+v", h.Me)
	}
	if h.Title != "board" {
		t.Errorf("title = %q, want the page title", h.Title)
	}
	lt, err := content.VerifyLive(e.key, h.LiveToken, e.clock.now())
	if err != nil || lt.UserID != e.editor.ID || lt.PageID != e.page.ID || !lt.Exp.Equal(e.clock.now().Add(LiveTokenTTL)) {
		t.Errorf("liveToken = %+v, %v", lt, err)
	}

	if _, oh := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0); !oh.Me.Owner {
		t.Errorf("owner hello lacks the owner bit: %+v", oh.Me)
	}
	// Viewers get a live token to reconnect with, but cannot edit.
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	if vh.Me.CanEdit || vh.LiveToken == "" {
		t.Errorf("viewer hello = %+v", vh)
	}
	// An empty store still sends an empty snapshot, not none.
	e2 := newHTTPEnv(t)
	_, h2 := e2.stream(t, e2.memberTok(e2.page.ID, e2.owner.ID), 0)
	if h2.Snapshot == nil || len(*h2.Snapshot) != 0 {
		t.Errorf("empty hello = %+v", h2)
	}
}

func TestStreamSinceReplaysChanges(t *testing.T) {
	e := newHTTPEnv(t)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{"x":1}},{"op":"set","coll":"el","id":"b","data":{"x":2}}]`)
	e.write(t, `[{"op":"delete","coll":"el","id":"a"}]`)
	tok := e.memberTok(e.page.ID, e.viewer.ID)

	_, h := e.stream(t, tok, 1)
	if h.Seq != 2 || h.Snapshot != nil || h.Changes == nil || len(*h.Changes) != 1 || !(*h.Changes)[0].Deleted {
		t.Fatalf("since=1 hello = %+v", h)
	}
	// A seq from the future (e.g. a store that was reset) gets a full snapshot.
	_, h = e.stream(t, tok, 99)
	if h.Snapshot == nil || len(*h.Snapshot) != 1 || h.Changes != nil {
		t.Errorf("since=99 hello = %+v", h)
	}
}

func TestOpsBroadcastToOtherStreams(t *testing.T) {
	e := newHTTPEnv(t)
	v, _ := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	time.Sleep(500 * time.Millisecond) // past the server's read/write timeouts

	status, body := e.post(t, eh.LiveToken, "ops", `{"client_batch_id":"c1","ops":[
		{"op":"set","coll":"el","id":"a","data":{"x":1,"y":2}},
		{"op":"patch","coll":"el","id":"a","fields":{"y":null}},
		{"op":"patch","coll":"el","id":"ghost","fields":{"x":1}}]}`)
	if status != 200 {
		t.Fatalf("ops = %d %s", status, body)
	}
	var reply struct {
		Seq     int64
		Skipped []string
	}
	must(t, json.Unmarshal([]byte(body), &reply))
	if reply.Seq != 1 || len(reply.Skipped) != 1 || reply.Skipped[0] != "ghost" {
		t.Errorf("reply = %s", body)
	}
	var b batchMsg
	must(t, json.Unmarshal(v.next(t, "batch"), &b))
	if b.Seq != 1 || b.By.ID != e.editor.ID || b.By.Name != "editor" || len(b.Ops) != 1 {
		t.Fatalf("batch = %+v", b)
	}
	if o := b.Ops[0]; o.Op != "set" || o.ID != "a" || string(o.Data) != `{"x":1}` {
		t.Errorf("op = %+v %s", o, o.Data)
	}

	// Refusals: shape, limits, body size.
	status, body = e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"..","data":{}}]}`)
	if status != 409 || !strings.Contains(body, `"refused":[".."]`) {
		t.Errorf("bad id = %d %s", status, body)
	}
	status, body = e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"patch","coll":"el","id":"a","fields":{"x":2},"if_seq":0}]}`)
	if status != 409 || !strings.Contains(body, `"refused":["a"]`) || !strings.Contains(body, `"conflict":true`) {
		t.Errorf("conflict = %d %s", status, body)
	}
	status, body = e.post(t, eh.LiveToken, "ops", `{"ops":[]}`)
	if status != 409 || !strings.Contains(body, `"refused":[]`) {
		t.Errorf("empty = %d %s", status, body)
	}
	big := `{"ops":[{"op":"set","coll":"el","id":"big","data":{"s":"` + strings.Repeat("x", maxBody) + `"}}]}`
	if status, _ = e.post(t, eh.LiveToken, "ops", big); status != 413 {
		t.Errorf("big body = %d", status)
	}
	rec := `{"ops":[{"op":"set","coll":"el","id":"r","data":{"s":"` + strings.Repeat("x", MaxRecordBytes) + `"}}]}`
	if status, _ = e.post(t, eh.LiveToken, "ops", rec); status != 413 {
		t.Errorf("big record = %d", status)
	}
}

func TestOpsRefusedForViewer(t *testing.T) {
	e := newHTTPEnv(t)
	v, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	op := `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`
	if status, body := e.post(t, vh.LiveToken, "ops", op); status != 403 {
		t.Errorf("viewer ops = %d %s", status, body)
	}
	// A content token never writes, even an editor's.
	if status, _ := e.post(t, e.memberTok(e.page.ID, e.editor.ID), "ops", op); status != 403 {
		t.Errorf("content-token ops = %d", status)
	}
	if status, _ := e.post(t, "garbage", "ops", op); status != 403 {
		t.Errorf("bad token ops = %d", status)
	}
	seq, recs, err := e.srv.store.Snapshot(context.Background(), e.page.ID)
	if err != nil || seq != 0 || len(recs) != 0 {
		t.Errorf("store = %d %v %v", seq, recs, err)
	}
	select {
	case ev := <-v.events:
		t.Errorf("unexpected event %s", ev.name)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestOpsRefusedAfterUnshare(t *testing.T) {
	e := newHTTPEnv(t)
	c, h := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	must(t, e.ps.RemoveShare(context.Background(), e.owner, e.page.ID, e.editor.Email))
	c.waitClosed(t)
	if status, _ := e.post(t, h.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 403 {
		t.Errorf("ops after unshare = %d", status)
	}
	if status, _ := e.openStream(t, h.LiveToken, 0); status != 403 {
		t.Errorf("reconnect after unshare = %d", status)
	}
}

func TestStreamClosesWhenWhitelistRemoved(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.ping = 20 * time.Millisecond
	c, h := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	o, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	must(t, e.users.RemoveAllowed(context.Background(), e.editor.Email))
	c.waitClosed(t)
	var p presenceMsg
	must(t, json.Unmarshal(o.next(t, "presence"), &p))
	if !p.Gone || p.Client != h.Me.Client {
		t.Errorf("gone = %+v", p)
	}
}

func TestPublicStreamNoToken(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	p, ph := e.stream(t, pubTok, 0)
	if ph.Me.CanEdit || ph.LiveToken != "" || ph.Me.Name != publicName || ph.Me.ID != 0 || ph.Me.Color != colorForClient(ph.Me.Client) {
		t.Errorf("public hello = %+v", ph)
	}
	if ph.Title != "" {
		t.Errorf("public title = %q, want none", ph.Title)
	}

	_, eh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	if status, body := e.post(t, eh.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 200 {
		t.Fatalf("ops = %d %s", status, body)
	}
	var b batchMsg
	must(t, json.Unmarshal(p.next(t, "batch"), &b))
	if b.By.Name != publicName || b.By.ID != 0 {
		t.Errorf("public batch by = %+v", b.By)
	}
	if status, _ := e.post(t, eh.LiveToken, "presence", `{"client":"`+eh.Me.Client+`","cursor":{"x":1,"y":2}}`); status != 204 {
		t.Fatalf("presence = %d", status)
	}
	var pr presenceMsg
	must(t, json.Unmarshal(p.next(t, "presence"), &pr))
	if pr.By.Name != publicName || pr.By.ID != 0 || pr.By.Color != colorForClient(eh.Me.Client) {
		t.Errorf("public presence by = %+v", pr.By)
	}

	// A member token without a user carries no identity.
	if status, _ := e.openStream(t, e.memberTok(e.page.ID, 0), 0); status != 403 {
		t.Errorf("uid 0 stream = %d", status)
	}
	must(t, e.ps.DisablePublicLink(ctx, e.owner, e.page.ID))
	p.waitClosed(t)
	if status, _ := e.openStream(t, pubTok, 0); status != 403 {
		t.Errorf("public reconnect after link off = %d", status)
	}
}

func TestPublicStreamEndsAtTokenExpiry(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.ping = 20 * time.Millisecond
	_, err := e.ps.EnablePublicLink(context.Background(), e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	p, _ := e.stream(t, pubTok, 0)
	m, mh := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	// Past both content tokens: members hold a live token, so only the public stream ends.
	e.clock.add(20 * time.Minute)
	p.waitClosed(t)
	time.Sleep(60 * time.Millisecond) // a few more pings
	if status, body := e.post(t, mh.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 200 {
		t.Fatalf("ops = %d %s", status, body)
	}
	m.next(t, "batch")
}

func TestOpsWithLiveTokenAfterContentTokenExpiry(t *testing.T) {
	e := newHTTPEnv(t)
	ctok := e.memberTok(e.page.ID, e.editor.ID)
	_, h := e.stream(t, ctok, 0)
	e.clock.add(time.Hour)
	if status, _ := e.openStream(t, ctok, 0); status != 403 {
		t.Errorf("expired content token stream = %d", status)
	}
	if status, body := e.post(t, h.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 200 {
		t.Errorf("ops = %d %s", status, body)
	}
	_, h2 := e.stream(t, h.LiveToken, 0)
	if !h2.Me.CanEdit || len(*h2.Snapshot) != 1 {
		t.Errorf("reconnect hello = %+v", h2)
	}
	e.clock.add(LiveTokenTTL)
	if status, _ := e.post(t, h.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"b","data":{}}]}`); status != 403 {
		t.Errorf("expired live token ops = %d", status)
	}
}

func TestNotLivePage404(t *testing.T) {
	e := newHTTPEnv(t)
	plain, err := e.ps.Create(context.Background(), e.owner, "plain", []pages.File{{Path: "index.html", Data: []byte("hi")}})
	must(t, err)
	if status, _ := e.openStream(t, e.memberTok(plain.ID, e.owner.ID), 0); status != 404 {
		t.Errorf("stream = %d", status)
	}
	if status, _ := e.post(t, e.liveTok(plain.ID, e.owner.ID), "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 404 {
		t.Errorf("ops = %d", status)
	}
	if status, _ := e.openStream(t, e.memberTok("missing", e.owner.ID), 0); status != 403 {
		t.Errorf("missing page stream = %d", status)
	}
}

func TestRateLimit429(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	op := `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`
	for i := range batchesPerSecond {
		if status, body := e.post(t, tok, "ops", op); status != 200 {
			t.Fatalf("post %d = %d %s", i, status, body)
		}
	}
	if status, _ := e.post(t, tok, "ops", op); status != 429 {
		t.Errorf("over limit = %d", status)
	}
	// Per user: another editor is not throttled.
	if status, _ := e.post(t, e.liveTok(e.page.ID, e.owner.ID), "ops", op); status != 200 {
		t.Errorf("owner = %d", status)
	}
	e.clock.add(time.Second)
	if status, _ := e.post(t, tok, "ops", op); status != 200 {
		t.Errorf("next window = %d", status)
	}
}

func TestPresenceFanOutNotStored(t *testing.T) {
	e := newHTTPEnv(t)
	a, ah := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	b, bh := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	_, ah2 := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)

	// Viewers' presence is accepted but never fanned out.
	if status, _ := e.post(t, vh.LiveToken, "presence", `{"client":"`+vh.Me.Client+`","cursor":{"x":9,"y":9}}`); status != 204 {
		t.Errorf("viewer presence = %d", status)
	}
	body := `{"client":"` + ah.Me.Client + `","cursor":{"x":1.5,"y":2},"selection":["a","b"],"laser":[{"x":3,"y":4,"c":"<script>"}],"extra":"<script>"}`
	for i := range presencePerSecond {
		if status, _ := e.post(t, ah.LiveToken, "presence", body); status != 204 {
			t.Fatalf("presence %d = %d", i, status)
		}
	}
	if status, _ := e.post(t, ah.LiveToken, "presence", body); status != 429 {
		t.Errorf("throttle = %d", status)
	}
	// The budget is per user and page, not per stream.
	if status, _ := e.post(t, ah.LiveToken, "presence", `{"client":"`+ah2.Me.Client+`"}`); status != 429 {
		t.Errorf("second stream throttle = %d", status)
	}
	raw := b.next(t, "presence")
	var p presenceMsg
	must(t, json.Unmarshal(raw, &p))
	if p.Client != ah.Me.Client || p.By.Name != "editor" || p.Cursor == nil || p.Cursor.X != 1.5 || len(p.Selection) != 2 || len(p.Laser) != 1 || p.Laser[0].Y != 4 || strings.Contains(string(raw), "script") {
		t.Errorf("presence = %s", raw)
	}
	// Someone else's client id, or an unknown one, is refused.
	if status, _ := e.post(t, e.liveTok(e.page.ID, e.owner.ID), "presence", `{"client":"`+ah.Me.Client+`"}`); status != 404 {
		t.Errorf("foreign client = %d", status)
	}
	if status, _ := e.post(t, bh.LiveToken, "presence", `{"client":"`+bh.Me.Client+`","selection":["x y"]}`); status != 400 {
		t.Errorf("bad selection = %d", status)
	}
	laser := `{"client":"` + bh.Me.Client + `","laser":[` + strings.TrimSuffix(strings.Repeat(`{"x":1,"y":1},`, 65), ",") + `]}`
	if status, _ := e.post(t, bh.LiveToken, "presence", laser); status != 400 {
		t.Errorf("long laser = %d", status)
	}
	var n int
	must(t, e.srv.store.db.QueryRow(`SELECT COUNT(*) FROM live_records`).Scan(&n))
	if n != 0 {
		t.Errorf("presence stored %d records", n)
	}
	// Closing a stream tells the others it is gone.
	a.cancel()
	for i := 0; ; i++ {
		must(t, json.Unmarshal(b.next(t, "presence"), &p))
		if p.Gone {
			break
		}
		if i > presencePerSecond {
			t.Fatal("no gone event")
		}
	}
	if p.Client != ah.Me.Client {
		t.Errorf("gone = %+v", p)
	}
}

func TestOptionsAndMethods(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.liveTok(e.page.ID, e.editor.ID)
	req, _ := http.NewRequest("OPTIONS", e.url+"/t/"+tok+"/_live/ops", nil)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Methods") != "GET, POST" {
		t.Errorf("OPTIONS = %d %v", resp.StatusCode, resp.Header)
	}
	if status, _ := e.post(t, tok, "stream", ""); status != 405 {
		t.Errorf("POST stream = %d", status)
	}
	if status, _ := e.post(t, tok, "nope", ""); status != 404 {
		t.Errorf("unknown route = %d", status)
	}
}

func TestHubDropsSlowClientAndCloseAll(t *testing.T) {
	h := NewHub()
	slow, fast := NewClient(Author{ID: 1}, true, false), NewClient(Author{ID: 2}, true, false)
	h.Subscribe("p", slow)
	unsub := h.Subscribe("p", fast)
	for i := 0; i <= clientBuffer; i++ {
		h.Publish("p", Event{Name: "batch", Data: []byte("{}"), Skip: fast})
	}
	select {
	case <-slow.Done():
	default:
		t.Fatal("slow client not dropped")
	}
	if got := h.Online("p"); len(got) != 1 || got[0].ID != 2 {
		t.Errorf("Online = %v", got)
	}
	h.CloseAll("p")
	select {
	case <-fast.Done():
	default:
		t.Fatal("CloseAll left a client open")
	}
	unsub() // safe after CloseAll
	if got := h.Online("p"); len(got) != 0 {
		t.Errorf("Online after CloseAll = %v", got)
	}
}

func TestStuckWriterReleased(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.writeWait = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.url+"/t/"+e.memberTok(e.page.ID, e.editor.ID)+"/_live/stream", nil)
	resp, err := http.DefaultClient.Do(req) // body never read
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || e.srv.openStreams(e.page.ID) != 1 {
		t.Fatalf("status %d, open %d", resp.StatusCode, e.srv.openStreams(e.page.ID))
	}
	big := []byte(`"` + strings.Repeat("x", 1<<20) + `"`)
	// Fill the socket buffers first so the handler is blocked in a write when the hub drops it.
	for range 32 {
		e.hub.Publish(e.page.ID, Event{Name: "batch", Data: big})
	}
	time.Sleep(100 * time.Millisecond)
	for range clientBuffer + 64 {
		e.hub.Publish(e.page.ID, Event{Name: "batch", Data: big})
	}
	if len(e.hub.Online(e.page.ID)) != 0 {
		t.Fatal("hub kept the stuck client")
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.srv.openStreams(e.page.ID) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("stuck stream handler never returned")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStreamCaps(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})

	// Per member per page.
	tok := e.memberTok(e.page.ID, e.editor.ID)
	var conns []*sseConn
	for range maxStreamsPerUser {
		c, _ := e.stream(t, tok, 0)
		conns = append(conns, c)
	}
	if status, _ := e.openStream(t, tok, 0); status != 429 {
		t.Errorf("member over cap = %d", status)
	}
	if status, c := e.openStream(t, e.memberTok(e.page.ID, e.viewer.ID), 0); status != 200 {
		t.Errorf("other member = %d", status)
	} else {
		c.cancel()
	}
	for _, c := range conns {
		c.cancel()
	}

	// Public per page, counted from slots already held.
	var releases []func()
	hold := func(n int, uid func(i int) int64, public bool) {
		for i := range n {
			r, ok := e.srv.acquireStream(e.page.ID, uid(i), public)
			if !ok {
				t.Fatalf("acquire %d refused", i)
			}
			releases = append(releases, r)
		}
	}
	freeAll := func() {
		for _, r := range releases {
			r()
		}
		releases = nil
	}
	drained := func() {
		deadline := time.Now().Add(5 * time.Second)
		for e.srv.openStreams(e.page.ID) != 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
	}
	drained()
	hold(maxPublicStreams, func(int) int64 { return 0 }, true)
	if status, _ := e.openStream(t, pubTok, 0); status != 429 {
		t.Errorf("public over cap = %d", status)
	}
	if status, c := e.openStream(t, tok, 0); status != 200 {
		t.Errorf("member with public full = %d", status)
	} else {
		c.cancel()
	}
	freeAll()
	drained()

	// Total per page.
	hold(maxStreamsPerPage, func(i int) int64 { return int64(1000 + i) }, false)
	if status, _ := e.openStream(t, tok, 0); status != 429 {
		t.Errorf("page over cap = %d", status)
	}
	freeAll()
	if status, c := e.openStream(t, tok, 0); status != 200 {
		t.Errorf("after release = %d", status)
	} else {
		c.cancel()
	}
}

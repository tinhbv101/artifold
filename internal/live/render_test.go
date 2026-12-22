package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func (e *httpEnv) renderTok(pageID string, owner int64) string {
	return content.Sign(e.key, content.Token{PageID: pageID, Version: 1, Exp: e.clock.now().Add(2 * time.Minute), Render: true, RenderFor: owner, Shell: true})
}

type renderHello struct {
	helloMsg
	Final bool
}

func TestRenderStreamIsFinalPublicSnapshot(t *testing.T) {
	e := newHTTPEnv(t)
	board := Board
	board.Validate, board.Colls, board.Private = nil, nil, []string{"comments"}
	e.srv.Register(board)
	e.write(t, `[{"op":"set","coll":"el","id":"a","data":{}}]`)
	e.write(t, `[{"op":"set","coll":"el","id":"b","data":{}},{"op":"set","coll":"comments","id":"c","data":{"t":"secret"}}]`)
	e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	online := len(e.hub.Online(e.page.ID))

	for _, since := range []int64{0, 1} {
		status, c := e.openStream(t, e.renderTok(e.page.ID, e.owner.ID), since)
		if status != 200 {
			t.Fatalf("since=%d: status %d", since, status)
		}
		var h renderHello
		must(t, json.Unmarshal(c.next(t, "hello"), &h))
		recs := h.Snapshot
		if recs == nil {
			recs = h.Changes
		}
		if !h.Final || h.LiveToken != "" || h.Me.CanEdit || h.Me.ID != 0 || h.Me.Name != publicName || recs == nil {
			t.Fatalf("since=%d: hello = %+v", since, h)
		}
		for _, r := range *recs {
			if r.Coll == "comments" {
				t.Errorf("since=%d: private record leaked: %+v", since, r)
			}
		}
		if len(*recs) != 2-int(since) {
			t.Errorf("snapshot = %+v", *recs)
		}
		// The server ends the stream right after hello.
		c.waitClosed(t)
	}
	if n := len(e.hub.Online(e.page.ID)); n != online {
		t.Errorf("online = %d, want %d", n, online)
	}
	if n := e.srv.openStreams(e.page.ID); n != 1 {
		t.Errorf("open streams = %d, want only the watcher", n)
	}
}

func TestRenderTokenRefusedForWritesAndPresence(t *testing.T) {
	e := newHTTPEnv(t)
	tok := e.renderTok(e.page.ID, e.owner.ID)
	if status, _ := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != 403 {
		t.Errorf("ops = %d", status)
	}
	if status, _ := e.post(t, tok, "presence", `{"client":"x","cursor":{"x":1,"y":2}}`); status != 403 {
		t.Errorf("presence = %d", status)
	}
}

func TestRenderStreamRechecksOwnerAccess(t *testing.T) {
	ctx := context.Background()
	t.Run("plain page", func(t *testing.T) {
		e := newHTTPEnv(t)
		plain, err := e.ps.Create(ctx, e.owner, "plain", []pages.File{{Path: "index.html", Data: []byte("hi")}})
		must(t, err)
		if status, _ := e.openStream(t, e.renderTok(plain.ID, e.owner.ID), 0); status != 404 {
			t.Errorf("status %d", status)
		}
	})
	t.Run("trashed", func(t *testing.T) {
		e := newHTTPEnv(t)
		must(t, e.ps.Delete(ctx, e.owner, e.page.ID))
		if status, _ := e.openStream(t, e.renderTok(e.page.ID, e.owner.ID), 0); status != 403 {
			t.Errorf("status %d", status)
		}
	})
	t.Run("owner removed from whitelist", func(t *testing.T) {
		e := newHTTPEnv(t)
		must(t, e.users.RemoveAllowed(ctx, e.owner.Email))
		if status, _ := e.openStream(t, e.renderTok(e.page.ID, e.owner.ID), 0); status != 403 {
			t.Errorf("status %d", status)
		}
	})
	t.Run("no access for named user", func(t *testing.T) {
		e := newHTTPEnv(t)
		stranger := e.user(t, "stranger@example.com")
		if status, _ := e.openStream(t, e.renderTok(e.page.ID, stranger.ID), 0); status != 403 {
			t.Errorf("status %d", status)
		}
	})
}

// A render stream is never refused for stream caps, so Chrome never captures a 429 page.
func TestRenderStreamIgnoresStreamCaps(t *testing.T) {
	e := newHTTPEnv(t)
	for i := range maxStreamsPerPage {
		release, ok := e.srv.acquireStream(e.page.ID, int64(1000+i), false)
		if !ok {
			t.Fatalf("acquire %d refused", i)
		}
		defer release()
	}
	status, c := e.openStream(t, e.renderTok(e.page.ID, e.owner.ID), 0)
	if status != 200 {
		t.Fatalf("render stream at the page cap = %d", status)
	}
	var h renderHello
	must(t, json.Unmarshal(c.next(t, "hello"), &h))
	if !h.Final {
		t.Fatalf("hello = %+v", h)
	}
	c.waitClosed(t)
	if n := e.srv.openStreams(e.page.ID); n != maxStreamsPerPage {
		t.Errorf("open streams = %d, want %d", n, maxStreamsPerPage)
	}
}

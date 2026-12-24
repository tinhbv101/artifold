package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestEndingASessionClosesItsStreamsAndNoOthers(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, first := e.user(t, "ann@example.com")
	second, err := e.a.store.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := e.page(t, u, "Bảng", pages.File{Path: "index.html", Data: []byte(`<script src="/_rt/whiteboard@1.js"></script>`)})
	open := func(sess string) (string, *http.Response) {
		t.Helper()
		tok := e.frameToken(t, sess, p.ID)
		req, _ := http.NewRequest("GET", e.srv.URL+"/t/"+tok+"/_live/stream?since=0", nil)
		req.Host = contentHost
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("stream = %v %v", res, err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return tok, res
	}
	closed := func(res *http.Response) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			buf := make([]byte, 4096)
			for {
				if _, err := res.Body.Read(buf); err != nil {
					return
				}
			}
		}()
		return done
	}
	goneTok, goneRes := open(first)
	_, keptRes := open(second)
	gone, kept := closed(goneRes), closed(keptRes)
	me, err := e.a.store.SessionUser(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.store.EndOtherSessions(ctx, me); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the ended session's stream is still open")
	}
	select {
	case <-kept:
		t.Fatal("the other session's stream was closed")
	case <-time.After(200 * time.Millisecond):
	}
	if status, _ := e.call(t, contentHost, "GET", "/t/"+goneTok+"/_live/stream?since=0", "", ""); status != http.StatusForbidden {
		t.Errorf("reopening = %d", status)
	}
}

package live

import (
	"context"
	"net/http"
	"testing"
	"time"

	"teampages/internal/content"
)

func TestATabOpenForDaysKeepsWriting(t *testing.T) {
	e := newHTTPEnv(t)
	alive := true
	e.srv.SetSessions(func(_ context.Context, id int64) (bool, error) { return alive && id == 7, nil })
	tok := func(session int64, shell bool, age time.Duration) string {
		return content.SignLive(e.key, content.LiveToken{PageID: e.page.ID, UserID: e.editor.ID, Session: session, Shell: shell, Exp: e.clock.now().Add(LiveTokenTTL - age)})
	}
	const op = `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`
	old := tok(7, true, 2*LiveTokenTTL)
	if status, _ := e.post(t, old, "ops", op); status != http.StatusForbidden {
		t.Errorf("a write with an expired token = %d", status)
	}
	_, h := e.stream(t, old, 0)
	if lt, err := content.VerifyLive(e.key, h.LiveToken, e.clock.now()); err != nil || !lt.Exp.Equal(e.clock.now().Add(LiveTokenTTL)) || !h.Me.CanEdit {
		t.Fatalf("hello after a night = %+v %v", lt, err)
	}
	if status, body := e.post(t, h.LiveToken, "ops", op); status != http.StatusOK {
		t.Errorf("a write with the new token = %d %s", status, body)
	}
	for name, bad := range map[string]string{
		"no session": tok(0, true, 2*LiveTokenTTL), "own script": tok(7, false, 2*LiveTokenTTL), "other session": tok(8, true, 2*LiveTokenTTL),
		"too old": tok(7, true, LiveTokenTTL+lateStream+time.Minute),
	} {
		if status, _ := e.openStream(t, bad, 0); status != http.StatusForbidden {
			t.Errorf("%s = %d", name, status)
		}
	}
	alive = false
	if status, _ := e.openStream(t, old, 0); status != http.StatusForbidden {
		t.Errorf("after sign-out = %d", status)
	}
	alive = true
	must(t, e.ps.RemoveShare(context.Background(), e.owner, e.page.ID, e.editor.Email))
	if status, _ := e.openStream(t, old, 0); status != http.StatusForbidden {
		t.Errorf("after losing access = %d", status)
	}
}

func TestALongStreamEndsSoTheTabGetsANewToken(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.ping = 5 * time.Millisecond
	e.srv.SetSessions(func(context.Context, int64) (bool, error) { return true, nil })
	u := e.editor
	u.Session = 7
	c, _ := e.stream(t, e.sessionTok(u, false), 0)
	bare, _ := e.stream(t, e.liveTok(e.page.ID, e.editor.ID), 0)
	e.clock.add(LiveTokenTTL/2 + time.Minute)
	c.waitClosed(t)
	select {
	case _, open := <-bare.events:
		if !open {
			t.Error("a stream whose token cannot be renewed was closed")
		}
	case <-time.After(50 * time.Millisecond):
	}
}

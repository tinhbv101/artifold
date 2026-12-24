package live

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
)

func (e *httpEnv) signIn(t *testing.T, u auth.User) (string, auth.User) {
	t.Helper()
	token, err := e.users.CreateSession(context.Background(), u.ID)
	must(t, err)
	u, err = e.users.SessionUser(context.Background(), token)
	must(t, err)
	return token, u
}

func newSessionEnv(t *testing.T) *httpEnv {
	t.Helper()
	e := newHTTPEnv(t)
	e.srv.SetSessions(e.users.SessionAlive)
	e.users.OnSessionEnd(func() { e.srv.CloseEnded(context.Background()) })
	return e
}

func (e *httpEnv) sessionTok(u auth.User, view bool) string {
	return content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(15 * time.Minute), UserID: u.ID, Session: u.Session, Shell: true, View: view})
}

func TestAnEndedSessionLosesItsStreamsAndLiveToken(t *testing.T) {
	e := newSessionEnv(t)
	k := Board
	k.Validate, k.Colls = nil, nil
	k.Draft = &DraftRules{Coll: "el", Clean: func(r Record) Record { return r }, Merge: testDraftMerge, Check: func(map[string]json.RawMessage) error { return nil }}
	e.srv.Register(k)
	token, gone := e.signIn(t, e.owner)
	_, stays := e.signIn(t, e.owner)

	page, viewed := e.sessionTok(gone, false), e.sessionTok(gone, true)
	c, h := e.stream(t, page, 0)
	view, _ := e.stream(t, viewed, 0)
	other, otherHello := e.stream(t, e.sessionTok(stays, false), 0)
	if status, body := e.post(t, h.LiveToken, "draft/start", `{}`); status != http.StatusOK {
		t.Fatalf("start a draft = %d %s", status, body)
	}
	status, draft := e.openRoute(t, "draft/stream", h.LiveToken)
	if status != http.StatusOK {
		t.Fatalf("draft stream = %d", status)
	}
	draft.next(t, "hello")

	must(t, e.users.DeleteSession(context.Background(), token))
	c.waitClosed(t)
	view.waitClosed(t)
	draft.waitClosed(t)
	for _, tok := range []string{h.LiveToken, page, viewed} {
		for _, route := range []string{"stream", "draft/stream"} {
			if status, _ := e.openRoute(t, route, tok); status != http.StatusForbidden {
				t.Errorf("%s after the end = %d", route, status)
			}
		}
	}
	const op = `{"ops":[{"op":"set","coll":"shapes","id":"s1","data":{"x":1}}]}`
	for _, route := range []string{"ops", "presence", "checkpoint", "draft/ops", "library", "forge", "computed", "refs", "import", "form-submit"} {
		if status, _ := e.post(t, h.LiveToken, route, op); status != http.StatusForbidden {
			t.Errorf("%s after the end = %d", route, status)
		}
	}
	if status, body := e.post(t, otherHello.LiveToken, "ops", op); status != http.StatusOK {
		t.Fatalf("ops of the other session = %d %s", status, body)
	}
	for ev := range other.events {
		if ev.name == "batch" {
			return
		}
	}
	t.Error("the other session's stream was closed")
}

func TestAnExpiredSessionIsRefused(t *testing.T) {
	e := newSessionEnv(t)
	_, u := e.signIn(t, e.owner)
	c, h := e.stream(t, e.sessionTok(u, false), 0)
	e.clock.add(time.Hour)
	if status, _ := e.post(t, h.LiveToken, "ops", `{"ops":[]}`); status != http.StatusForbidden {
		t.Errorf("ops = %d", status)
	}
	_, err := e.users.PurgeExpiredSessions(context.Background())
	must(t, err)
	c.waitClosed(t)
}

func TestSessionLookupFailureIsNotARefusal(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.SetSessions(func(context.Context, int64) (bool, error) { return false, errors.New("disk") })
	u := e.owner
	u.Session = 5
	if status, _ := e.openRoute(t, "stream", e.sessionTok(u, false)); status != http.StatusInternalServerError {
		t.Errorf("stream = %d", status)
	}
}

func TestALiveTokenWithoutASessionIsNotRenewed(t *testing.T) {
	e := newSessionEnv(t)
	old := e.liveTok(e.page.ID, e.owner.ID)
	e.clock.add(LiveTokenTTL - time.Hour)
	_, h := e.stream(t, old, 0)
	e.clock.add(2 * time.Hour)
	if status, _ := e.openRoute(t, "stream", h.LiveToken); status != http.StatusForbidden {
		t.Errorf("stream = %d", status)
	}
	_, u := e.signIn(t, e.owner)
	_, h = e.stream(t, e.sessionTok(u, false), 0)
	if lt, err := content.VerifyLive(e.key, h.LiveToken, e.clock.now()); err != nil || lt.Session != u.Session || strings.Contains(h.LiveToken, "/") {
		t.Errorf("live token = %+v %v", lt, err)
	}
}

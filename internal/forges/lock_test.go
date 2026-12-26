package forges

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAMergedPullLeavesALockedBoardAloneAndKeepsTheHook(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.board(t, owner, "https://github.com/acme/app/pull/12")
	_, tok, secret, err := e.svc.CreateHook(ctx, owner, p.ID, "Xong")
	if err != nil {
		t.Fatal(err)
	}
	merged := func() (int, string) {
		w := e.deliver(tok, ghMerged, map[string]string{"X-Hub-Signature-256": ghSign(secret, ghMerged), "X-GitHub-Event": "pull_request"})
		return w.Code, w.Body.String()
	}
	if err := e.ps.Lock(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := merged(); code != http.StatusOK || !strings.Contains(body, "đã chốt") || !strings.Contains(body, `"moved":0`) {
		t.Errorf("locked board = %d %s", code, body)
	}
	if done := e.cards(t, owner, p.ID, "col3"); len(done) != 0 {
		t.Errorf("a locked board changed: %+v", done)
	}
	if err := e.ps.Unlock(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := merged(); code != http.StatusOK {
		t.Errorf("after unlocking = %d %s", code, body)
	}
	if done := e.cards(t, owner, p.ID, "col3"); len(done) != 1 {
		t.Errorf("done = %+v", done)
	}
}

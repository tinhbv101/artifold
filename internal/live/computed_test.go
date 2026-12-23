package live

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

type computeCall struct {
	page, kind string
	uid        int64
	public     bool
}

func (e *httpEnv) getComputed(t *testing.T, tok string) (int, map[string]any) {
	t.Helper()
	res, err := http.Get(e.url + "/t/" + tok + "/_live/computed")
	must(t, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	must(t, err)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func TestComputedReadsWithTheReadersAccess(t *testing.T) {
	e := newHTTPEnv(t)
	if status, _ := e.getComputed(t, e.memberTok(e.page.ID, e.viewer.ID)); status != http.StatusNotFound {
		t.Fatalf("without a compute func = %d", status)
	}
	var calls []computeCall
	e.srv.OnCompute(func(_ context.Context, page, kind string, uid int64, public bool) (any, error) {
		calls = append(calls, computeCall{page, kind, uid, public})
		return map[string]any{"ok": true}, nil
	})
	ctx := context.Background()
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	stranger := e.user(t, "stranger@example.com")
	cases := []struct {
		name   string
		tok    string
		status int
		call   *computeCall
	}{
		{"member", e.memberTok(e.page.ID, e.viewer.ID), 200, &computeCall{e.page.ID, "board", e.viewer.ID, false}},
		{"live", e.liveTok(e.page.ID, e.editor.ID), 200, &computeCall{e.page.ID, "board", e.editor.ID, false}},
		{"public", e.pubTok(), 200, &computeCall{e.page.ID, "board", e.owner.ID, true}},
		{"render", e.renderTok(e.page.ID, e.owner.ID), 200, &computeCall{e.page.ID, "board", e.owner.ID, true}},
		{"stranger", e.memberTok(e.page.ID, stranger.ID), 403, nil},
		{"bad", "bad", 403, nil},
	}
	for _, c := range cases {
		calls = nil
		status, body := e.getComputed(t, c.tok)
		if status != c.status {
			t.Errorf("%s: status %d", c.name, status)
		}
		switch {
		case c.call == nil && len(calls) != 0:
			t.Errorf("%s: computed %+v", c.name, calls)
		case c.call != nil && (len(calls) != 1 || calls[0] != *c.call || body["ok"] != true):
			t.Errorf("%s: calls %+v body %v", c.name, calls, body)
		}
	}
	pub := e.pubTok()
	must(t, e.ps.DisablePublicLink(ctx, e.owner, e.page.ID))
	calls = nil
	if status, _ := e.getComputed(t, pub); status != 403 || len(calls) != 0 {
		t.Errorf("public after link off: %d %v", status, calls)
	}
	e.srv.OnCompute(func(context.Context, string, string, int64, bool) (any, error) {
		return nil, &NotLiveError{Kind: "board"}
	})
	if status, _ := e.getComputed(t, e.memberTok(e.page.ID, e.viewer.ID)); status != http.StatusNotFound {
		t.Errorf("not a computed kind = %d", status)
	}
	e.srv.OnCompute(func(context.Context, string, string, int64, bool) (any, error) { return nil, ErrRate })
	if status, _ := e.getComputed(t, e.memberTok(e.page.ID, e.viewer.ID)); status != http.StatusTooManyRequests {
		t.Errorf("a kind's own limit = %d", status)
	}
	res, err := http.Post(e.url+"/t/"+e.memberTok(e.page.ID, e.viewer.ID)+"/_live/computed", "text/plain", nil)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d", res.StatusCode)
	}
}

func TestComputedIsLimitedPerReader(t *testing.T) {
	e := newHTTPEnv(t)
	e.srv.OnCompute(func(context.Context, string, string, int64, bool) (any, error) { return map[string]any{}, nil })
	burst := func(tok string) (limited bool) {
		for range computedPerSecond + 1 {
			status, _ := e.getComputed(t, tok)
			limited = status == http.StatusTooManyRequests
		}
		return limited
	}
	if !burst(e.memberTok(e.page.ID, e.viewer.ID)) {
		t.Error("a member is never limited")
	}
	if status, _ := e.getComputed(t, e.memberTok(e.page.ID, e.editor.ID)); status != http.StatusOK {
		t.Errorf("another member = %d", status)
	}
	_, err := e.ps.EnablePublicLink(context.Background(), e.owner, e.page.ID)
	must(t, err)
	if !burst(e.pubTok()) {
		t.Error("a public visitor is never limited")
	}
	if status, _ := e.getComputed(t, e.memberTok(e.page.ID, e.owner.ID)); status != http.StatusOK {
		t.Errorf("the owner after a public burst = %d", status)
	}
}

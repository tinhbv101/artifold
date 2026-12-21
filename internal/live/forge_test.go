package live

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

func TestForgeRoutePassesViewerToHook(t *testing.T) {
	e := newHTTPEnv(t)
	type call struct {
		uid    int64
		page   string
		method string
		body   string
	}
	var calls []call
	e.srv.OnForge(func(_ context.Context, uid int64, pageID string, r *http.Request) (int, any) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, call{uid, pageID, r.Method, string(b)})
		return http.StatusOK, map[string]any{"statuses": map[string]any{}}
	})
	do := func(method, tok, body string) int {
		req, _ := http.NewRequest(method, e.url+"/t/"+tok+"/_live/forge", strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		return res.StatusCode
	}
	member := e.memberTok(e.page.ID, e.viewer.ID)
	if got := do(http.MethodGet, member, ""); got != 200 {
		t.Fatalf("member get: %d", got)
	}
	if got := do(http.MethodPost, member, `{"card":"k1"}`); got != 200 {
		t.Fatalf("member post: %d", got)
	}
	stranger := e.user(t, "stranger@example.com")
	pub := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	for name, tok := range map[string]string{"stranger": e.memberTok(e.page.ID, stranger.ID), "public": pub, "bad": "bad"} {
		if got := do(http.MethodGet, tok, ""); got != http.StatusForbidden {
			t.Errorf("%s: %d", name, got)
		}
	}
	if got := do(http.MethodDelete, member, ""); got != http.StatusMethodNotAllowed {
		t.Errorf("delete: %d", got)
	}
	if len(calls) != 2 || calls[0].uid != e.viewer.ID || calls[0].page != e.page.ID || calls[1].method != http.MethodPost || calls[1].body != `{"card":"k1"}` {
		t.Fatalf("calls = %+v", calls)
	}
}

package live

import (
	"context"
	"net/http"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestLiveRoutesOfAWaitingLink(t *testing.T) {
	e := guestEnv(t)
	ctx := context.Background()
	e.srv.OnCompute(func(context.Context, string, string, int64, bool) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	old := e.pubTok()
	open, _ := e.stream(t, old, 0)
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true, OpensAt: e.clock.now().Add(10 * time.Minute)}))
	open.waitClosed(t)
	waiting := e.pubTok()
	embeds := func(tok string) int {
		t.Helper()
		res, err := http.Get(e.url + "/t/" + tok + "/_live/embeds")
		must(t, err)
		defer res.Body.Close()
		return res.StatusCode
	}
	routes := map[string]func(tok string) int{
		"stream":     func(tok string) int { s, _ := e.openStream(t, tok, 0); return s },
		"guest list": func(tok string) int { s, _ := e.guest(t, "GET", tok, "198.51.100.1", ""); return s },
		"guest comment": func(tok string) int {
			s, _ := e.guest(t, "POST", tok, "198.51.100.1", `{"name":"An","text":"x","x":1,"y":1}`)
			return s
		},
		"computed": func(tok string) int { s, _ := e.getComputed(t, tok); return s },
		"embeds":   embeds,
	}
	for name, ask := range routes {
		for _, tok := range []string{old, waiting} {
			if s := ask(tok); s != http.StatusForbidden {
				t.Errorf("%s before the time = %d", name, s)
			}
		}
	}
	e.clock.add(10 * time.Minute)
	for name, ask := range routes {
		if s := ask(waiting); s != http.StatusOK && s != http.StatusCreated {
			t.Errorf("%s at the time = %d", name, s)
		}
		if s := ask(old); s != http.StatusForbidden {
			t.Errorf("%s with a token from before the change = %d", name, s)
		}
	}
}

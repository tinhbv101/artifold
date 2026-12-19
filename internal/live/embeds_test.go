package live

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func (e *httpEnv) getEmbeds(t *testing.T, tok string) (int, map[string]string) {
	t.Helper()
	res, err := http.Get(e.url + "/t/" + tok + "/_live/embeds")
	must(t, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	must(t, err)
	var out struct{ Titles map[string]string }
	_ = json.Unmarshal(b, &out)
	return res.StatusCode, out.Titles
}

func TestEmbedTitlesOnlyPublicTargets(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	open, err := e.ps.Create(ctx, e.owner, "Công khai", []pages.File{{Path: "index.html", Data: []byte("x")}})
	must(t, err)
	closed, err := e.ps.Create(ctx, e.owner, "Kín", []pages.File{{Path: "index.html", Data: []byte("x")}})
	must(t, err)
	_, err = e.ps.EnablePublicLink(ctx, e.owner, open.ID)
	must(t, err)
	must(t, e.ps.SetRefs(ctx, e.page.ID, []string{open.ID, closed.ID}))
	_, err = e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	renderTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Render: true, RenderFor: e.owner.ID})
	for name, tok := range map[string]string{"public": pubTok, "render": renderTok, "member": e.memberTok(e.page.ID, e.viewer.ID)} {
		status, titles := e.getEmbeds(t, tok)
		if status != 200 || len(titles) != 1 || titles[open.ID] != "Công khai" {
			t.Errorf("%s: %d %v", name, status, titles)
		}
	}
	stranger := e.user(t, "stranger@example.com")
	if status, titles := e.getEmbeds(t, e.memberTok(e.page.ID, stranger.ID)); status != 403 || titles != nil {
		t.Errorf("stranger: %d %v", status, titles)
	}
	must(t, e.ps.DisablePublicLink(ctx, e.owner, e.page.ID))
	if status, _ := e.getEmbeds(t, pubTok); status != 403 {
		t.Errorf("public after link off: %d", status)
	}
	if status, _ := e.getEmbeds(t, "bad"); status != 403 {
		t.Errorf("bad token: %d", status)
	}
}

func TestViewTokenStreamIsReadOnly(t *testing.T) {
	e := newHTTPEnv(t)
	tok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), UserID: e.editor.ID, View: true})
	_, h := e.stream(t, tok, 0)
	if h.Me.CanEdit || h.LiveToken != "" || h.Me.ID != e.editor.ID {
		t.Fatalf("view hello = %+v", h)
	}
	if status, _ := e.post(t, tok, "ops", `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`); status != http.StatusForbidden {
		t.Fatalf("ops with a view token = %d", status)
	}
}

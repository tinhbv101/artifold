package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/content"
)

func TestHelloNamesThePageForMembersOnly(t *testing.T) {
	e := newHTTPEnv(t)
	pageOf := func(tok string) string {
		status, c := e.openStream(t, tok, 0)
		if status != 200 {
			t.Fatalf("stream status %d", status)
		}
		var h struct {
			Page, Build string
		}
		must(t, json.Unmarshal(c.next(t, "hello"), &h))
		if (h.Build != "") != (h.Page != "") {
			t.Errorf("build %q with page %q", h.Build, h.Page)
		}
		return h.Page
	}
	if got := pageOf(e.memberTok(e.page.ID, e.viewer.ID)); got != e.page.ID {
		t.Errorf("member hello page = %q", got)
	}
	_, err := e.ps.EnablePublicLink(context.Background(), e.owner, e.page.ID)
	must(t, err)
	pub := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	if got := pageOf(pub); got != "" {
		t.Errorf("public hello names the page: %q", got)
	}
}

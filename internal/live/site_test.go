package live

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func TestSiteTokenStreamsPublicViewAndRevokes(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	write := retroWriter(t, e)
	must(t, write(e.editor.ID, setOp("elements", "h1", `{"type":"shape","x":0,"y":0,"text":"Ẩn đi","hidden":1}`)))
	must(t, write(e.owner.ID, setOp("retro", "board", `{"round":"r1","votes":3,"open":1}`)))
	must(t, write(e.editor.ID, setOp("votes", "u"+itoa64(e.editor.ID), `{"round":"r1","items":{"h1":1}}`)))
	must(t, write(e.owner.ID, setOp("comments", "c1", `{"text":"bình luận riêng","x":1,"y":1}`)))
	on, off := true, false
	slug, title := "retro-site", "Retro"
	nav := []pages.SiteNav{{PageID: e.page.ID}}
	st, err := e.ps.WriteSite(ctx, e.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &on})
	must(t, err)
	tok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: st.Gen})

	p, ph := e.stream(t, tok, 0)
	snap, _ := json.Marshal(ph.Snapshot)
	for _, leak := range []string{"Ẩn đi", `"votes"`, `"retro"`, "bình luận riêng"} {
		if strings.Contains(string(snap), leak) {
			t.Fatalf("site snapshot leaks %q: %s", leak, snap)
		}
	}
	if ph.Me.CanEdit || ph.LiveToken != "" {
		t.Fatalf("site viewer got edit rights: %+v", ph.Me)
	}
	if status, _ := e.guest(t, "GET", tok, "198.51.100.7", ""); status != http.StatusForbidden {
		t.Errorf("guest comments through a site token = %d", status)
	}

	_, err = e.ps.WriteSite(ctx, e.owner, st.ID, pages.SitePatch{Published: &off})
	must(t, err)
	p.waitClosed(t)
	if status, _ := e.openStream(t, tok, 0); status != http.StatusForbidden {
		t.Errorf("stream after unpublish = %d", status)
	}
}

func TestKindPublicText(t *testing.T) {
	recs := []Record{
		{Coll: "elements", ID: "a", Data: json.RawMessage(`{"type":"shape","text":"công khai"}`)},
		{Coll: "elements", ID: "h", Data: json.RawMessage(`{"type":"shape","text":"đang ẩn","hidden":2}`)},
		{Coll: "comments", ID: "c", Data: json.RawMessage(`{"text":"bình luận"}`)},
	}
	got := Board.PublicText(recs)
	if !strings.Contains(got, "công khai") || strings.Contains(got, "đang ẩn") || strings.Contains(got, "bình luận") {
		t.Fatalf("PublicText = %q", got)
	}
	if (Kind{}).PublicText(recs) != "" {
		t.Error("a kind without Text gave text")
	}
}

package web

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

func TestViewBacklinksOnlyViewable(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	target, open, hidden := owner.create("Trang đích"), owner.create("Ghi chú chung"), owner.create("Ghi chú riêng tư")
	for _, p := range []pages.Page{target, open} {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []pages.Page{open, hidden} {
		if err := e.ps.SetRefs(ctx, from.ID, []string{target.ID}); err != nil {
			t.Fatal(err)
		}
	}
	body := viewer.get("/a/" + target.ID).Body.String()
	if !strings.Contains(body, "Được nhắc đến ở") || !strings.Contains(body, `href="/a/`+open.ID+`"`) || !strings.Contains(body, "Ghi chú chung") {
		t.Fatalf("viewer misses the backlink:\n%s", body)
	}
	if strings.Contains(body, hidden.ID) || strings.Contains(body, "Ghi chú riêng tư") {
		t.Fatal("viewer sees a backlink from a page they cannot view")
	}
	if !strings.Contains(owner.get("/a/"+target.ID).Body.String(), "Ghi chú riêng tư") {
		t.Fatal("owner misses their own backlink")
	}
	if strings.Contains(owner.get("/a/"+open.ID).Body.String(), "Được nhắc đến ở") {
		t.Fatal("a page nobody links to shows the backlinks panel")
	}
}

func TestEmbedFrameURLIsViewOnly(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "s@x.com")
	p := owner.create("Đích")
	frameTok := func(c client, path string) (int, content.Token) {
		t.Helper()
		w := c.get(path, "X-Requested-With", "fetch")
		if w.Code != http.StatusOK {
			return w.Code, content.Token{}
		}
		var out struct{ URL string }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		raw := strings.SplitN(strings.SplitN(out.URL, "/t/", 2)[1], "/", 2)[0]
		tok, err := content.Verify(testCfg.SigningKey, raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return w.Code, tok
	}
	if _, tok := frameTok(owner, "/a/"+p.ID+"/frame-url?embed=1"); !tok.View || tok.UserID != owner.user.ID {
		t.Fatalf("embed token = %+v", tok)
	}
	if _, tok := frameTok(owner, "/a/"+p.ID+"/frame-url"); tok.View {
		t.Fatal("the page's own frame is view-only")
	}
	if code, _ := frameTok(stranger, "/a/"+p.ID+"/frame-url?embed=1"); code != http.StatusNotFound {
		t.Fatalf("stranger = %d", code)
	}
	if err := e.ps.Delete(ctx, owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := frameTok(owner, "/a/"+p.ID+"/frame-url?embed=1"); code != http.StatusNotFound {
		t.Fatalf("trashed embed = %d", code)
	}
}

func TestPageSearchBridgeOnlyForEditors(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	b := owner.createBoard("Bảng")
	if err := e.ps.SetShare(context.Background(), owner.user, b.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(owner.get("/a/"+b.ID).Body.String(), "data-page-search") {
		t.Fatal("editor frame lacks the page search bridge")
	}
	if strings.Contains(viewer.get("/a/"+b.ID).Body.String(), "data-page-search") {
		t.Fatal("viewer frame gets the page search bridge")
	}
	if strings.Contains(owner.get("/a/"+owner.create("Trang").ID).Body.String(), "data-page-search") {
		t.Fatal("plain page frame gets the page search bridge")
	}
}

func TestEmbedFrameURLOnlyForTheAppShell(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	path := "/a/" + owner.create("Đích").ID + "/frame-url?embed=1"
	if w := owner.get(path, "X-Requested-With", "fetch"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"title":"Đích"`) {
		t.Fatalf("app shell fetch = %d %s", w.Code, w.Body.String())
	}
	for name, hdr := range map[string][]string{
		"no fetch marker": nil,
		"cross-site":      {"X-Requested-With", "fetch", "Sec-Fetch-Site", "cross-site"},
		"opaque origin":   {"X-Requested-With", "fetch", "Origin", "null"},
		"content origin":  {"X-Requested-With", "fetch", "Origin", testCfg.ContentOrigin},
	} {
		w := owner.get(path, hdr...)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "/t/") {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
}

func TestEmbedBridgeOnlyOnDocsAndBoards(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	if !strings.Contains(owner.get("/a/"+owner.createBoard("Bảng").ID).Body.String(), "data-embeds") {
		t.Fatal("board view lacks the embed bridge")
	}
	if strings.Contains(owner.get("/a/"+owner.create("Trang").ID).Body.String(), "data-embeds") {
		t.Fatal("a plain HTML page gets the embed bridge")
	}
	tainted, err := e.ps.Create(context.Background(), owner.user, "Bảng tự viết", []pages.File{{Path: "index.html", Data: []byte(boardShell + `<script>parent.postMessage({k:'page-search',n:1,q:''},'*')</script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	body := owner.get("/a/" + tainted.ID).Body.String()
	if !strings.Contains(body, "data-live") {
		t.Fatal("the tainted board is still a live page")
	}
	for _, attr := range []string{"data-embeds", "data-page-search", "data-ai-frame", `id="ai-ask"`} {
		if strings.Contains(body, attr) {
			t.Errorf("a live page with its own script gets %s", attr)
		}
	}
	body = owner.get("/a/" + owner.createBoard("Bảng sạch").ID).Body.String()
	for _, attr := range []string{"data-embeds", "data-page-search", "data-ai-frame", `id="ai-ask"`} {
		if !strings.Contains(body, attr) {
			t.Errorf("a pure runtime board lacks %s", attr)
		}
	}
}

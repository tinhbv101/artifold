package web

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const boardShell = `<!DOCTYPE html><link rel="stylesheet" href="_rt/whiteboard@1.css"><div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`

func (c client) createBoard(title string) pages.Page {
	c.t.Helper()
	p, err := c.ps.Create(context.Background(), c.user, title, []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func TestListMarksBoards(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	owner.createBoard("Sơ đồ")
	owner.create("Báo cáo")
	for _, hdr := range [][]string{nil, {"HX-Request", "true"}} {
		body := owner.get("/", hdr...).Body.String()
		if n := strings.Count(body, "Bảng trắng"); n != 1 {
			t.Errorf("hx=%v: badge count = %d, want 1", hdr != nil, n)
		}
		// No live render yet: the board shows the blank placeholder.
		if strings.Count(body, "peek-blank") != 1 {
			t.Errorf("hx=%v: board thumbnail not blank", hdr != nil)
		}
	}
}

func TestListShowsLiveThumb(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	b := owner.createBoard("Sơ đồ")
	e.thumb.has, e.thumb.live = false, true
	for _, hdr := range [][]string{nil, {"HX-Request", "true"}} {
		body := owner.get("/", hdr...).Body.String()
		m := thumbSrc.FindStringSubmatch(body)
		if m == nil || strings.Contains(body, "peek-blank") || strings.Count(body, "Bảng trắng") != 1 {
			t.Fatalf("hx=%v: want live <img> and the kind badge:\n%s", hdr != nil, body)
		}
		tok, err := content.Verify(testCfg.SigningKey, m[1], time.Now())
		if err != nil || tok.PageID != b.ID || tok.UserID != owner.user.ID {
			t.Errorf("hx=%v: token = %+v, %v", hdr != nil, tok, err)
		}
	}
}

func TestViewBoardOnlineAndViewport(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	board, plain := owner.createBoard("Sơ đồ"), owner.create("Báo cáo")
	unsub := e.hub.Subscribe(board.ID, live.NewClient(live.Author{ID: 99, Name: "Bình"}, true, false))
	defer unsub()
	e.hub.Subscribe(board.ID, live.NewClient(live.Author{ID: 0, Name: "Thành viên"}, false, true))

	body := owner.get("/a/" + board.ID).Body.String()
	for _, want := range []string{"Bình", "Bảng trắng", "viewport-fit=cover", "interactive-widget=resizes-content", "maximum-scale=1", `allow="fullscreen *"`, "board-frame", "board-full", `x-on:click="toggleBoard"`, "data-live"} {
		if !strings.Contains(body, want) {
			t.Errorf("board view lacks %q", want)
		}
	}
	if i, j := strings.Index(body, "đang xem"), strings.Index(body, "/share"); i < 0 || j < i {
		t.Error("online slot is not just before Share")
	}
	if strings.Contains(body, "Thành viên") {
		t.Error("board view lists a public viewer")
	}

	body = owner.get("/a/" + plain.ID).Body.String()
	for _, bad := range []string{"Bảng trắng", "viewport-fit", "interactive-widget", "maximum-scale", "board-frame", "data-live"} {
		if strings.Contains(body, bad) {
			t.Errorf("plain view has %q", bad)
		}
	}

	m := publicURL.FindStringSubmatch(owner.form("/a/"+board.ID+"/public", url.Values{"on": {"1"}}).Body.String())
	if m == nil {
		t.Fatal("enable: no link")
	}
	body = anon(e.srv, "/p/"+m[1]).Body.String()
	for _, want := range []string{"viewport-fit=cover", "interactive-widget=resizes-content", "board-frame", `allow="fullscreen *"`} {
		if !strings.Contains(body, want) {
			t.Errorf("public board lacks %q", want)
		}
	}
	if strings.Contains(body, "Bình") {
		t.Error("public board shows who is online")
	}
	// Public viewers have no live token, so their frame keeps the timed reload.
	if strings.Contains(body, "data-live") {
		t.Error("public board skips the timed reload")
	}
}

// An old version or a trashed board keeps the normal layout so its banners stay reachable on phones.
func TestBoardFrameOnlyForCurrentVersion(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	board := owner.createBoard("Sơ đồ")
	if _, err := e.ps.NewVersion(context.Background(), owner.user, board.ID, 1, []pages.File{{Path: "index.html", Data: []byte(boardShell + " ")}}, nil); err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/a/" + board.ID + "?v=1").Body.String(); strings.Contains(body, "board-frame") {
		t.Error("old version uses the board frame")
	}
	if err := e.ps.Delete(context.Background(), owner.user, board.ID); err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/a/" + board.ID).Body.String(); strings.Contains(body, "board-frame") {
		t.Error("trashed board uses the board frame")
	}
}

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
)

// tokenUser verifies a content URL's token and returns the user it is bound to.
func tokenUser(t *testing.T, u string) int64 {
	t.Helper()
	seg := strings.SplitN(strings.TrimPrefix(u, testCfg.ContentOrigin+"/t/"), "/", 2)[0]
	tok, err := content.Verify(testCfg.SigningKey, seg, time.Now())
	if err != nil || tok.Public {
		t.Fatalf("token %+v err %v", tok, err)
	}
	return tok.UserID
}

func TestFrameURLCarriesUser(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	p := alice.createPage("Board")
	if p.ThumbURL == nil || tokenUser(t, *p.ThumbURL) != alice.id {
		t.Fatalf("thumb url %v", p.ThumbURL)
	}
	detail := decode[pageBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil), http.StatusOK)
	if got := tokenUser(t, detail.FrameURL); got != alice.id {
		t.Errorf("detail frame url user = %d, want %d", got, alice.id)
	}
	fu := decode[struct{ URL string }](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/frame-url", nil), http.StatusOK)
	if got := tokenUser(t, fu.URL); got != alice.id {
		t.Errorf("frame-url user = %d, want %d", got, alice.id)
	}
	vs := decode[struct {
		Versions []struct {
			FrameURL string `json:"frame_url"`
		}
	}](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/versions", nil), http.StatusOK)
	if len(vs.Versions) == 0 || tokenUser(t, vs.Versions[0].FrameURL) != alice.id {
		t.Errorf("versions = %+v", vs)
	}
}

// A board has no thumbnail until its live render exists.
func TestBoardHasNoThumbBeforeLiveRender(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	board := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Sơ đồ"}, "files",
		map[string]string{"index.html": `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`}), http.StatusCreated)
	if board.ThumbURL != nil {
		t.Fatalf("create thumb = %v", *board.ThumbURL)
	}
	list := decode[struct{ Pages []pageBody }](t, alice.do(http.MethodGet, "/api/v1/pages", nil), http.StatusOK)
	if len(list.Pages) != 1 || list.Pages[0].ThumbURL != nil {
		t.Fatalf("list = %+v", list.Pages)
	}
}

func TestThumbURLOnlyWhenRendered(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	p := alice.createPage("Doc")
	board := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "B"}, "files",
		map[string]string{"index.html": `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`}), http.StatusCreated)
	get := func(id string) pageBody {
		return decode[pageBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+id, nil), http.StatusOK)
	}

	e.thumb.has = false
	if got := get(p.ID).ThumbURL; got != nil {
		t.Errorf("unrendered thumb = %v", *got)
	}
	e.thumb.has = true
	got := get(p.ID).ThumbURL
	if got == nil || !strings.HasPrefix(*got, testCfg.ContentOrigin+"/t/") || !strings.HasSuffix(*got, "/_thumb.jpg") {
		t.Fatalf("rendered thumb = %v", got)
	}
	if tokenUser(t, *got) != alice.id {
		t.Errorf("thumb token not bound to caller")
	}
	if got := get(board.ID).ThumbURL; got != nil {
		t.Errorf("live page thumb = %v", *got)
	}
	if rev := get(p.ID).ThumbRev; rev == nil || *rev != 1_800_000_041 {
		t.Errorf("plain thumb_rev = %v", rev)
	}

	// Once live.jpg exists the live page gets a caller-bound URL and the file's revision.
	e.thumb.live = true
	b := get(board.ID)
	if b.ThumbURL == nil || !strings.HasSuffix(*b.ThumbURL, "/_thumb.jpg") || tokenUser(t, *b.ThumbURL) != alice.id {
		t.Fatalf("live thumb = %v", b.ThumbURL)
	}
	if b.ThumbRev == nil || *b.ThumbRev != 1_800_000_042 {
		t.Errorf("live thumb_rev = %v", b.ThumbRev)
	}
	e.thumb.has = false
	if pb := get(p.ID); pb.ThumbURL != nil || pb.ThumbRev != nil {
		t.Errorf("unrendered plain page = %v %v", pb.ThumbURL, pb.ThumbRev)
	}
	decode[pageBody](t, alice.do(http.MethodDelete, "/api/v1/pages/"+board.ID, nil), http.StatusNoContent)
	if b := get(board.ID); b.ThumbURL != nil || b.ThumbRev != nil {
		t.Errorf("trashed live page = %v %v", b.ThumbURL, b.ThumbRev)
	}
}

func TestFrameURLNamesItsVersionAndShell(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	type frame struct {
		URL     string
		Version int
		Shell   *bool
	}
	const pure = `<div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`
	for html, want := range map[string]bool{pure: true, pure + "<script>x()</script>": false, "<p>x</p>": false} {
		p := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "T"}, "files", map[string]string{"index.html": html}), http.StatusCreated)
		got := decode[frame](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/frame-url", nil), http.StatusOK)
		if got.Version != 1 || got.Shell == nil || *got.Shell != want || got.URL == "" {
			t.Errorf("%q = %+v, want version 1 and shell %v", html, got, want)
		}
		detail := decode[frame](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil), http.StatusOK)
		if detail.Version != 1 || detail.Shell == nil || *detail.Shell != want {
			t.Errorf("%q page detail = %+v, want version 1 and shell %v", html, detail, want)
		}
	}
}

func TestPageWithoutThumbnailOmitsThumbRev(t *testing.T) {
	b, err := json.Marshal(pageJSON{ID: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "thumb_rev") {
		t.Errorf("installed Android apps cannot read a null thumb_rev: %s", b)
	}
}

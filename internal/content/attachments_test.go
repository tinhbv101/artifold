package content

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

type attFixture struct {
	h                       http.Handler
	ps                      *pages.Service
	key                     []byte
	now                     time.Time
	owner, viewer, stranger auth.User
	guest                   auth.User
	page                    pages.Page
	pdf, txt                pages.Attachment
	linkGen, siteGen        int64
	users                   *auth.Store
}

func newAttFixture(t *testing.T) *attFixture {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, nil, time.Now)
	mk := func(email string) auth.User {
		if err := users.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := users.UpsertUser(ctx, email, strings.Split(email, "@")[0], "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f := &attFixture{ps: ps, users: users, key: []byte("k"), now: time.Now(), owner: mk("owner@x.com"), viewer: mk("viewer@x.com"), stranger: mk("stranger@x.com")}
	f.page, err = ps.Create(ctx, f.owner, "p", []pages.File{{Path: "index.html", Data: []byte("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.SetShare(ctx, f.owner, f.page.ID, f.viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	f.guest, err = users.UpsertUser(ctx, "guest@y.com", "Khách", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.InviteGuest(ctx, f.owner, f.page.ID, f.guest.Email, "comment", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if f.pdf, err = ps.AddAttachment(ctx, f.owner, f.page.ID, "báo cáo \"q1\".pdf", bytes.NewReader([]byte("%PDF-1.4\n%%EOF\n"))); err != nil {
		t.Fatal(err)
	}
	if f.txt, err = ps.AddAttachment(ctx, f.owner, f.page.ID, "notes.txt", strings.NewReader("xin chào")); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.EnablePublicLink(ctx, f.owner, f.page.ID); err != nil {
		t.Fatal(err)
	}
	if f.linkGen, err = ps.PublicLinkGen(ctx, f.page.ID); err != nil {
		t.Fatal(err)
	}
	nav := []pages.SiteNav{{PageID: f.page.ID}}
	pub := true
	slug, title := "so-tay", "Sổ tay"
	st, err := ps.WriteSite(ctx, f.owner, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &pub})
	if err != nil {
		t.Fatal(err)
	}
	f.siteGen = st.Gen
	f.h = NewHandler(f.key, ps.FileOnDisk, nil, nil, nil, ps.PublicGenValid, func() time.Time { return f.now }, WithAttachments(ps))
	return f
}

func (f *attFixture) member(uid int64) string { return f.attTok(uid, f.pdf.ID, true) }

func (f *attFixture) attTok(uid, id int64, comments bool) string {
	return SignAttachment(f.key, AttachmentToken{PageID: f.page.ID, AttID: id, UserID: uid, Comments: comments, Exp: f.now.Add(time.Minute)})
}

func (f *attFixture) pageTok(uid int64) string {
	return Sign(f.key, Token{PageID: f.page.ID, Version: 1, Exp: f.now.Add(time.Minute), UserID: uid})
}

func (f *attFixture) public(gen int64) string {
	return Sign(f.key, Token{PageID: f.page.ID, Version: 1, Exp: f.now.Add(time.Minute), Public: true, LinkGen: gen})
}

func attPath(tok string, id int64, rest string) string {
	return "/t/" + tok + "/_att/" + itoa(id) + rest
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestAttachmentDownloadAuthz(t *testing.T) {
	f := newAttFixture(t)
	ctx := context.Background()
	render := Sign(f.key, Token{PageID: f.page.ID, Version: 1, Exp: f.now.Add(time.Minute), Render: true, RenderFor: f.owner.ID})
	expired := Sign(f.key, Token{PageID: f.page.ID, Version: 1, Exp: f.now.Add(-time.Second), UserID: f.viewer.ID})
	cases := []struct {
		name, tok string
		want      int
	}{
		{"member viewer", f.member(f.viewer.ID), 200},
		{"owner", f.member(f.owner.ID), 200},
		{"invited guest", f.member(f.guest.ID), 200},
		{"stranger", f.member(f.stranger.ID), 404},
		{"expired", expired, 403},
		{"render token", render, 403},
		{"public link, owner has not opted in", f.public(f.linkGen), 404},
		{"site, owner has not opted in", f.public(f.siteGen), 404},
	}
	for _, c := range cases {
		if rec := serve(f.h, "GET", attPath(c.tok, f.pdf.ID, "")); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, rec.Code, c.want)
		}
	}
	if err := f.ps.SetAttachmentsPublic(ctx, f.owner, f.page.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		gen  int64
		want int
	}{{"public link", f.linkGen, 200}, {"site", f.siteGen, 200}, {"stale gen", f.linkGen + 1000, 403}} {
		if rec := serve(f.h, "GET", attPath(f.public(c.gen), f.pdf.ID, "")); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, rec.Code, c.want)
		}
	}
	if err := f.ps.DisablePublicLink(ctx, f.owner, f.page.ID); err != nil {
		t.Fatal(err)
	}
	if rec := serve(f.h, "GET", attPath(f.public(f.linkGen), f.pdf.ID, "")); rec.Code != 403 {
		t.Errorf("public link turned off: %d", rec.Code)
	}
	other, err := f.ps.Create(ctx, f.owner, "q", []pages.File{{Path: "index.html", Data: []byte("q")}})
	if err != nil {
		t.Fatal(err)
	}
	cross := SignAttachment(f.key, AttachmentToken{PageID: other.ID, AttID: f.pdf.ID, UserID: f.owner.ID, Exp: f.now.Add(time.Minute)})
	if rec := serve(f.h, "GET", attPath(cross, f.pdf.ID, "")); rec.Code != 404 {
		t.Errorf("token for another page: %d", rec.Code)
	}
	if rec := serve(f.h, "GET", "/t/"+f.member(f.owner.ID)+"/_att/abc"); rec.Code != 403 {
		t.Errorf("bad id: %d", rec.Code)
	}
	if rec := serve(f.h, "GET", attPath(f.member(f.owner.ID), f.txt.ID, "")); rec.Code != 403 {
		t.Errorf("token for another attachment: %d", rec.Code)
	}
	if rec := serve(f.h, "GET", attPath(f.pageTok(f.owner.ID), f.pdf.ID, "")); rec.Code != 403 {
		t.Errorf("page frame token: %d", rec.Code)
	}
	if err := f.users.RemoveAllowed(ctx, f.viewer.Email); err != nil {
		t.Fatal(err)
	}
	if rec := serve(f.h, "GET", attPath(f.member(f.viewer.ID), f.pdf.ID, "")); rec.Code != 404 {
		t.Errorf("de-whitelisted viewer: %d", rec.Code)
	}
}

func TestAttachmentHeaders(t *testing.T) {
	f := newAttFixture(t)
	tok := f.member(f.viewer.ID)
	rec := serve(f.h, "GET", attPath(tok, f.pdf.ID, ""))
	h := rec.Header()
	if rec.Code != 200 || rec.Body.String() != "%PDF-1.4\n%%EOF\n" {
		t.Fatalf("download = %d %q", rec.Code, rec.Body.String())
	}
	if got := h.Get("Content-Type"); got != "application/pdf" {
		t.Errorf("Content-Type %q", got)
	}
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") || !strings.Contains(got, "filename*=utf-8''b%C3%A1o%20c%C3%A1o%20%22q1%22.pdf") {
		t.Errorf("Content-Disposition %q", got)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != wantCSP {
		t.Errorf("security headers %v", h)
	}
	if got := h.Get("Cache-Control"); !strings.Contains(got, "private") {
		t.Errorf("Cache-Control %q", got)
	}
	raw := serve(f.h, "GET", attPath(tok, f.pdf.ID, "/raw"))
	if raw.Code != 200 || raw.Header().Get("Content-Disposition") != "" || raw.Header().Get("Content-Type") != "application/pdf" {
		t.Errorf("viewer raw = %d %v", raw.Code, raw.Header())
	}
	txt := serve(f.h, "GET", attPath(f.attTok(f.viewer.ID, f.txt.ID, false), f.txt.ID, "/raw"))
	if ct := txt.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" || !strings.HasPrefix(txt.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("text raw must download: %q %q", ct, txt.Header().Get("Content-Disposition"))
	}
	view := serve(f.h, "GET", attPath(tok, f.pdf.ID, "/view"))
	body := view.Body.String()
	if view.Code != 200 || view.Header().Get("Content-Type") != "text/html; charset=utf-8" || !strings.Contains(body, `src="_rt/attach-viewer@1.js"`) ||
		!strings.Contains(body, "báo cáo &#34;q1&#34;.pdf") || !strings.Contains(body, `data-comments="1"`) {
		t.Errorf("viewer shell = %d %q", view.Code, body)
	}
	policy := view.Header().Get("Content-Security-Policy")
	for _, want := range []string{wantCSP + ";", "default-src 'none'", "script-src 'self';", "style-src 'self';", "connect-src 'self';", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(policy+";", want) {
			t.Errorf("viewer policy lacks %q: %s", want, policy)
		}
	}
	if strings.Contains(policy, "unsafe") || strings.Contains(policy, "*") || strings.Contains(policy, "http") {
		t.Errorf("viewer policy is too wide: %s", policy)
	}
	if v := serve(f.h, "GET", attPath(f.attTok(f.viewer.ID, f.txt.ID, true), f.txt.ID, "/view")); v.Code != 404 {
		t.Errorf("viewer for text = %d", v.Code)
	}
	ranged := httptest.NewRequest("GET", attPath(tok, f.pdf.ID, "/raw"), nil)
	ranged.Header.Set("Range", "bytes=0-3")
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, ranged)
	if rr.Code != http.StatusPartialContent || rr.Body.String() != "%PDF" {
		t.Errorf("range = %d %q", rr.Code, rr.Body.String())
	}
	if rec := serve(f.h, "POST", attPath(tok, f.pdf.ID, "")); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST download = %d", rec.Code)
	}
}

func postJSON(h http.Handler, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAttachmentCommentsOverContentHost(t *testing.T) {
	f := newAttFixture(t)
	ctx := context.Background()
	tok := f.member(f.viewer.ID)
	rec := postJSON(f.h, attPath(tok, f.pdf.ID, "/comments"), `{"page":1,"x":0.1,"y":0.1,"w":0.2,"h":0.2,"body":"chỗ này","user_id":999,"author":"Giả mạo"}`)
	if rec.Code != 201 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body.String())
	}
	var c struct {
		ID     int64  `json:"id"`
		Author string `json:"author"`
		Mine   bool   `json:"mine"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || c.Author != "viewer" || !c.Mine {
		t.Fatalf("stamped = %+v %v", c, err)
	}
	stored, err := f.ps.AttachmentComments(ctx, f.owner.ID, f.page.ID, f.pdf.ID)
	if err != nil || len(stored) != 1 || stored[0].UserID != f.viewer.ID {
		t.Fatalf("stored = %+v %v", stored, err)
	}
	list := serve(f.h, "GET", attPath(f.member(f.owner.ID), f.pdf.ID, "/comments"))
	if list.Code != 200 || !strings.Contains(list.Body.String(), "chỗ này") || list.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("list = %d %s", list.Code, list.Body.String())
	}
	if err := f.ps.SetAttachmentsPublic(ctx, f.owner, f.page.ID, true); err != nil {
		t.Fatal(err)
	}
	pub := f.public(f.linkGen)
	if r := serve(f.h, "GET", attPath(pub, f.pdf.ID, "/comments")); r.Code != 403 || strings.Contains(r.Body.String(), "chỗ này") {
		t.Errorf("public list = %d %s", r.Code, r.Body.String())
	}
	if r := postJSON(f.h, attPath(pub, f.pdf.ID, "/comments"), `{"page":1,"w":0.1,"h":0.1,"body":"x"}`); r.Code != 403 {
		t.Errorf("public add = %d", r.Code)
	}
	if v := serve(f.h, "GET", attPath(pub, f.pdf.ID, "/view")); v.Code != 200 || !strings.Contains(v.Body.String(), `data-comments="0"`) {
		t.Errorf("public viewer shell = %d", v.Code)
	}
	if r := postJSON(f.h, attPath(f.member(f.stranger.ID), f.pdf.ID, "/comments"), `{"page":1,"w":0.1,"h":0.1,"body":"x"}`); r.Code != 404 {
		t.Errorf("stranger add = %d", r.Code)
	}
	if r := postJSON(f.h, attPath(tok, f.pdf.ID, "/comments"), `{"page":1,"w":0,"h":0.1,"body":"x"}`); r.Code != 400 {
		t.Errorf("bad pin = %d", r.Code)
	}
	if r := postJSON(f.h, attPath(tok, f.pdf.ID, "/comments"), strings.Repeat("x", 70<<10)); r.Code != 400 && r.Code != 413 {
		t.Errorf("huge body = %d", r.Code)
	}
	del := postJSON(f.h, attPath(f.member(f.owner.ID), f.pdf.ID, "/comments/"+itoa(c.ID)+"/delete"), "")
	if del.Code != 204 {
		t.Errorf("owner delete = %d %s", del.Code, del.Body.String())
	}
}

func TestAttachmentTokenScope(t *testing.T) {
	f := newAttFixture(t)
	tok := f.member(f.viewer.ID)
	if rt := serve(f.h, "GET", attPath(tok, f.pdf.ID, "/_rt/attach-viewer@1.js")); rt.Code != 200 || !strings.HasPrefix(rt.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("viewer runtime = %d %q", rt.Code, rt.Header().Get("Content-Type"))
	}
	if rt := serve(f.h, "GET", attPath(tok, f.pdf.ID, "/_rt/nope.js")); rt.Code != 404 {
		t.Errorf("unknown runtime = %d", rt.Code)
	}
	for _, p := range []string{"/index.html", "/", "/_rt/attach-viewer@1.js", "/_data/x", "/_thumb.jpg"} {
		if rec := serve(f.h, "GET", "/t/"+tok+p); rec.Code != 403 {
			t.Errorf("attachment token on %s = %d", p, rec.Code)
		}
	}
	if _, err := Verify(f.key, tok, f.now); err == nil {
		t.Error("attachment token parses as a content token")
	}
	if _, err := VerifyLive(f.key, tok, f.now); err == nil {
		t.Error("attachment token parses as a live token")
	}
	if _, err := VerifyAttachment(f.key, f.pageTok(f.viewer.ID), f.now); err == nil {
		t.Error("content token parses as an attachment token")
	}
	if _, err := VerifyAttachment(f.key, f.attTok(f.viewer.ID, f.pdf.ID, true), f.now.Add(2*time.Minute)); err == nil {
		t.Error("expired attachment token accepted")
	}
	body := `{"page":1,"x":0.1,"y":0.1,"w":0.2,"h":0.2,"body":"x"}`
	if r := postJSON(f.h, attPath(f.pageTok(f.viewer.ID), f.pdf.ID, "/comments"), body); r.Code != 403 {
		t.Errorf("page frame token posts a comment: %d", r.Code)
	}
	dl := f.attTok(f.viewer.ID, f.pdf.ID, false)
	if r := postJSON(f.h, attPath(dl, f.pdf.ID, "/comments"), body); r.Code != 403 {
		t.Errorf("download-only token posts a comment: %d", r.Code)
	}
	if r := serve(f.h, "GET", attPath(dl, f.pdf.ID, "/comments")); r.Code != 403 {
		t.Errorf("download-only token lists comments: %d", r.Code)
	}
	if v := serve(f.h, "GET", attPath(dl, f.pdf.ID, "/view")); v.Code != 200 || !strings.Contains(v.Body.String(), `data-comments="0"`) {
		t.Errorf("download-only viewer = %d", v.Code)
	}
	other := f.attTok(f.viewer.ID, f.txt.ID, true)
	if r := postJSON(f.h, attPath(other, f.pdf.ID, "/comments"), body); r.Code != 403 {
		t.Errorf("token for another attachment posts: %d", r.Code)
	}
}

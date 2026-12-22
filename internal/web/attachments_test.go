package web

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func attachmentBody(t *testing.T, name string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(data)
	mw.Close()
	return &b, mw.FormDataContentType()
}

func (c client) upload(path, name string, data []byte, hx bool) *httptest.ResponseRecorder {
	body, ct := attachmentBody(c.t, name, data)
	if hx {
		return c.do(http.MethodPost, path, body, ct, true, "HX-Request", "true")
	}
	return c.do(http.MethodPost, path, body, ct, true)
}

var attachmentLink = regexp.MustCompile(`/a/[^/"]+/attachments/(\d+)/download`)

func TestAttachmentsPanel(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "editor@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	p := owner.create("Page")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.ps.SetShare(ctx, owner.user, p.ID, editor.user.Email, pages.RoleEdit))
	must(e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView))
	base := "/a/" + p.ID + "/attachments"

	if v := viewer.get("/a/" + p.ID).Body.String(); !strings.Contains(v, `hx-get="`+base+`"`) {
		t.Fatal("view page does not load the attachment panel")
	}
	w := editor.upload(base, "<b>báo cáo<i>.pdf", []byte("%PDF-1.4\n%%EOF\n"), true)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "&lt;b&gt;báo cáo&lt;i&gt;.pdf") || strings.Contains(body, "<b>báo") {
		t.Fatalf("upload = %d %s", w.Code, body)
	}
	if w := viewer.upload(base, "x.pdf", []byte("%PDF-1.4\n"), true); w.Code != http.StatusForbidden {
		t.Errorf("viewer upload = %d", w.Code)
	}
	if w := editor.upload(base, "x.html", []byte("<!doctype html><script>alert(1)</script>"), true); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "chỉ nhận") {
		t.Errorf("html upload = %d %s", w.Code, w.Body.String())
	}
	if w := editor.upload(base, "y.png", []byte("\x89PNG\r\n\x1a\n0000"), false); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+p.ID+"#attachments" {
		t.Errorf("form upload = %d %q", w.Code, w.Header().Get("Location"))
	}
	list := viewer.get(base, "HX-Request", "true")
	ids := attachmentLink.FindAllStringSubmatch(list.Body.String(), -1)
	if list.Code != 200 || len(ids) != 2 {
		t.Fatalf("viewer list = %d %v", list.Code, ids)
	}
	if strings.Contains(list.Body.String(), "/delete") || strings.Contains(list.Body.String(), `type="file"`) {
		t.Error("viewer sees delete or upload controls")
	}
	if w := stranger.get(base, "HX-Request", "true"); w.Code != http.StatusNotFound {
		t.Errorf("stranger list = %d", w.Code)
	}
	pdfID := ids[0][1]

	dl := viewer.get(base + "/" + pdfID + "/download")
	loc := dl.Header().Get("Location")
	if dl.Code != http.StatusFound || !strings.HasPrefix(loc, testCfg.ContentOrigin+"/t/") || !strings.HasSuffix(loc, "/_att/"+pdfID) {
		t.Fatalf("download = %d %q", dl.Code, loc)
	}
	tok, err := content.VerifyAttachment(testCfg.SigningKey, strings.Split(strings.TrimPrefix(loc, testCfg.ContentOrigin+"/t/"), "/")[0], time.Now())
	if err != nil || tok.UserID != viewer.user.ID || tok.PageID != p.ID || strconv.FormatInt(tok.AttID, 10) != pdfID || tok.Comments {
		t.Errorf("download token = %+v %v", tok, err)
	}
	if w := stranger.get(base + "/" + pdfID + "/download"); w.Code != http.StatusNotFound {
		t.Errorf("stranger download = %d", w.Code)
	}
	vw := viewer.get(base + "/" + pdfID)
	frame := regexp.MustCompile(`<iframe[^>]+src="` + regexp.QuoteMeta(testCfg.ContentOrigin) + `/t/([^"/]+)/_att/` + pdfID + `/view"`).FindStringSubmatch(vw.Body.String())
	if vw.Code != 200 || frame == nil {
		t.Fatalf("viewer page = %d %s", vw.Code, vw.Body.String())
	}
	if vt, err := content.VerifyAttachment(testCfg.SigningKey, frame[1], time.Now()); err != nil || !vt.Comments || vt.UserID != viewer.user.ID {
		t.Errorf("viewer token = %+v %v", vt, err)
	}
	if w := viewer.get(base + "/999"); w.Code != http.StatusNotFound {
		t.Errorf("missing attachment page = %d", w.Code)
	}
	del := func(c client, id string) int {
		return c.do(http.MethodPost, base+"/"+id+"/delete", nil, "", true, "HX-Request", "true").Code
	}
	if code := del(viewer, pdfID); code != http.StatusForbidden {
		t.Errorf("viewer delete = %d", code)
	}
	if code := owner.do(http.MethodPost, base+"/"+pdfID+"/delete", nil, "", false).Code; code != http.StatusForbidden {
		t.Errorf("delete without csrf = %d", code)
	}
	if code := del(owner, pdfID); code != 200 {
		t.Errorf("owner delete = %d", code)
	}
}

func TestAttachmentsPublicList(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor := e.login(t, "owner@x.com"), e.login(t, "editor@x.com")
	p := owner.create("Page")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.AddAttachment(ctx, owner.user, p.ID, "a.pdf", strings.NewReader("%PDF-1.4\n")); err != nil {
		t.Fatal(err)
	}
	token, err := e.ps.EnablePublicLink(ctx, owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v := anonGet(e.srv, "/p/"+token).Body.String(); !strings.Contains(v, `hx-get="/p/`+token+`/attachments"`) {
		t.Fatal("public page does not load the attachment list")
	}
	if w := anonGet(e.srv, "/p/"+token+"/attachments"); w.Code != 200 || strings.Contains(w.Body.String(), "a.pdf") {
		t.Errorf("public list before opt-in = %d %s", w.Code, w.Body.String())
	}
	toggle := func(c client, on string) int {
		return c.do(http.MethodPost, "/a/"+p.ID+"/attachments/public", strings.NewReader("on="+on), "application/x-www-form-urlencoded", true, "HX-Request", "true").Code
	}
	if code := toggle(editor, "1"); code != http.StatusForbidden {
		t.Errorf("editor toggle = %d", code)
	}
	if code := toggle(owner, "1"); code != 200 {
		t.Fatalf("owner toggle = %d", code)
	}
	w := anonGet(e.srv, "/p/"+token+"/attachments")
	m := regexp.MustCompile(`href="` + regexp.QuoteMeta(testCfg.ContentOrigin) + `/t/([^/"]+)/_att/\d+"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || m == nil {
		t.Fatalf("public list = %d %s", w.Code, w.Body.String())
	}
	tok, err := content.Verify(testCfg.SigningKey, m[1], time.Now())
	if err != nil || !tok.Public || tok.UserID != 0 || tok.LinkGen == 0 {
		t.Errorf("public token = %+v %v", tok, err)
	}
	if w := anonGet(e.srv, "/p/nope/attachments"); w.Code == 200 && strings.Contains(w.Body.String(), "a.pdf") {
		t.Error("bad token lists attachments")
	}
}

type endlessPDF struct{ sent bool }

func (r *endlessPDF) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "%PDF-1.4\n"), nil
	}
	clear(p)
	return len(p), nil
}

func TestAttachmentUploadStreamingCap(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Page")
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		fw, _ := mw.CreateFormFile("file", "big.pdf")
		_, err := io.CopyN(fw, &endlessPDF{}, pages.MaxAttachmentBytes+(2<<20))
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	w := owner.do(http.MethodPost, "/a/"+p.ID+"/attachments", pr, mw.FormDataContentType(), true, "HX-Request", "true")
	pr.Close()
	if w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("oversized upload = %d %s", w.Code, w.Body.String())
	}
	list, err := e.ps.ListAttachments(context.Background(), owner.user, p.ID)
	if err != nil || len(list) != 0 {
		t.Errorf("stored = %v %v", list, err)
	}
}

func TestAttachmentActivityLink(t *testing.T) {
	n := notify.Item{Note: notify.Note{PageID: "p1", Kind: "mention", Ref: "f7"}}
	if got := activityHref(n); got != "/a/p1/attachments/7" {
		t.Errorf("href = %q", got)
	}
}

func TestAttachmentsForGuests(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	p := owner.create("Trang khách")
	a, err := e.ps.AddAttachment(ctx, owner.user, p.ID, "a.pdf", strings.NewReader("%PDF-1.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	base := "/a/" + p.ID + "/attachments"
	id := strconv.FormatInt(a.ID, 10)
	if w := g.get(base, "HX-Request", "true"); w.Code != 200 || !strings.Contains(w.Body.String(), "a.pdf") || strings.Contains(w.Body.String(), `type="file"`) {
		t.Errorf("guest panel = %d", w.Code)
	}
	if w := g.get(base + "/" + id + "/download"); w.Code != http.StatusFound {
		t.Errorf("guest download = %d", w.Code)
	}
	if w := g.get(base + "/" + id); w.Code != 200 {
		t.Errorf("guest viewer = %d", w.Code)
	}
	if w := g.upload(base, "x.pdf", []byte("%PDF-1.4\n"), true); w.Code != http.StatusNotFound {
		t.Errorf("guest upload = %d", w.Code)
	}
	if code := g.do(http.MethodPost, base+"/"+id+"/delete", nil, "", true, "HX-Request", "true").Code; code != http.StatusNotFound {
		t.Errorf("guest delete = %d", code)
	}
}

func TestAttachmentsOnPublishedSite(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	p := owner.create("Trang site")
	if _, err := e.ps.AddAttachment(ctx, owner.user, p.ID, "tai-lieu.pdf", strings.NewReader("%PDF-1.4\n")); err != nil {
		t.Fatal(err)
	}
	slug, title, pub := "so-tay", "Sổ tay", true
	nav := []pages.SiteNav{{PageID: p.ID}}
	st, err := e.ps.WriteSite(ctx, owner.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Nav: &nav, Published: &pub})
	if err != nil {
		t.Fatal(err)
	}
	if body := anonGet(e.srv, "/s/so-tay/").Body.String(); strings.Contains(body, "tai-lieu.pdf") {
		t.Error("site lists attachments before the owner allows it")
	}
	if err := e.ps.SetAttachmentsPublic(ctx, owner.user, p.ID, true); err != nil {
		t.Fatal(err)
	}
	body := anonGet(e.srv, "/s/so-tay/").Body.String()
	m := regexp.MustCompile(`href="` + regexp.QuoteMeta(testCfg.ContentOrigin) + `/t/([^/"]+)/_att/\d+"`).FindStringSubmatch(body)
	if m == nil || !strings.Contains(body, "tai-lieu.pdf") {
		t.Fatalf("site page = %s", body)
	}
	tok, err := content.Verify(testCfg.SigningKey, m[1], time.Now())
	if err != nil || !tok.Public || tok.LinkGen != st.Gen || tok.PageID != p.ID {
		t.Errorf("site attachment token = %+v %v", tok, err)
	}
}

func TestUploadersSeeThatFilesArePublic(t *testing.T) {
	e := newTestEnv(t)
	owner, editor, viewer := e.login(t, "owner@example.com"), e.login(t, "editor@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Trang")
	ctx := context.Background()
	for c, r := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, c, r); err != nil {
			t.Fatal(err)
		}
	}
	const note = "Tệp trên trang này đang công khai"
	sees := func(c client) bool { return strings.Contains(c.get("/a/"+p.ID+"/attachments").Body.String(), note) }
	if sees(editor) || sees(owner) {
		t.Error("private files are called public")
	}
	if err := e.ps.SetAttachmentsPublic(ctx, owner.user, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if !sees(editor) || !sees(owner) || sees(viewer) {
		t.Errorf("public note: editor %v owner %v viewer %v", sees(editor), sees(owner), sees(viewer))
	}
}

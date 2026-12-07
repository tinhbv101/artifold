package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/pages"
)

var deleteComment = regexp.MustCompile(`action="/a/[^"]+/comments/(\d+)/delete"`)

func TestComments(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	p := owner.create("Page")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/a/" + p.ID + "/comments"
	hx := func(c client, path string, v url.Values) *httptest.ResponseRecorder {
		return c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	}

	w := hx(viewer, base, url.Values{"body": {`<script>alert(1)</script> hi`}})
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt; hi") || strings.Contains(body, "<script>alert") {
		t.Fatalf("add: %d %s", w.Code, body)
	}
	if !strings.Contains(body, "viewer@x.com") || len(deleteComment.FindAllString(body, -1)) != 1 {
		t.Errorf("viewer should see one delete button on own comment: %s", body)
	}
	if w := hx(viewer, base, url.Values{"body": {"  "}}); w.Code != http.StatusBadRequest {
		t.Errorf("empty comment = %d", w.Code)
	}
	if w := hx(stranger, base, url.Values{"body": {"x"}}); w.Code != http.StatusNotFound {
		t.Errorf("stranger comment = %d", w.Code)
	}
	if w := owner.do(http.MethodPost, base, strings.NewReader("body=x"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("comment without csrf = %d", w.Code)
	}

	// A plain form post (no JS) lands back on the page.
	w = owner.form(base, url.Values{"body": {"owner note"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+p.ID+"#comments" {
		t.Fatalf("form add: %d %q", w.Code, w.Header().Get("Location"))
	}
	view := viewer.get("/a/" + p.ID).Body.String()
	if !strings.Contains(view, "owner note") || !strings.Contains(view, `id="comments"`) {
		t.Fatal("view page lacks comments")
	}
	ids := deleteComment.FindAllStringSubmatch(owner.get("/a/"+p.ID).Body.String(), -1)
	if len(ids) != 2 {
		t.Fatalf("owner delete buttons = %v", ids)
	}
	viewerID, ownerID := ids[0][1], ids[1][1]
	if w := hx(viewer, base+"/"+ownerID+"/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("viewer deletes owner's comment = %d", w.Code)
	}
	if w := hx(stranger, base+"/"+viewerID+"/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("stranger delete = %d", w.Code)
	}
	if w := hx(viewer, base+"/x/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("bad id delete = %d", w.Code)
	}
	w = hx(owner, base+"/"+viewerID+"/delete", url.Values{})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "alert(1)") || !strings.Contains(w.Body.String(), "owner note") {
		t.Fatalf("owner delete: %d %s", w.Code, w.Body)
	}
}

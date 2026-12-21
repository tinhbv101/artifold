package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestCommentReactionRoute(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	p := owner.create("Page")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/a/" + p.ID + "/comments"
	owner.form(base, url.Values{"body": {"owner note"}})
	cid := regexp.MustCompile(`/comments/(\d+)/react"`).FindStringSubmatch(viewer.get("/a/" + p.ID).Body.String())
	if cid == nil {
		t.Fatal("no reaction form")
	}
	w := viewer.do(http.MethodPost, base+"/"+cid[1]+"/react", strings.NewReader(url.Values{"emoji": {"🎉"}}.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `aria-pressed="true"`) || !strings.Contains(w.Body.String(), "🎉 1") {
		t.Fatalf("react: %d %s", w.Code, w.Body)
	}
	w = viewer.do(http.MethodPost, base+"/"+cid[1]+"/react", strings.NewReader(url.Values{"emoji": {"x"}}.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	if w.Code != http.StatusBadRequest {
		t.Errorf("bad emoji = %d", w.Code)
	}
}

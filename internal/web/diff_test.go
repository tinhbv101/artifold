package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestPlainDiff(t *testing.T) {
	fc := &fakeCapture{}
	e := newTestEnvWith(t, fc)
	owner, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	p := owner.create("Trang")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if w := owner.postVersion(p.ID, 1); w.Code != http.StatusSeeOther {
		t.Fatalf("v2: %d", w.Code)
	}
	base := "/a/" + p.ID
	dialog := viewer.get(base+"/versions", "HX-Request", "true").Body.String()
	if !strings.Contains(dialog, `hx-get="`+base+`/diff"`) || !strings.Contains(dialog, "So sánh") {
		t.Fatalf("versions dialog has no compare form:\n%s", dialog)
	}

	w := viewer.get(base+"/diff?from=1&to=2", "HX-Request", "true")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "index.html") || !strings.Contains(body, "&lt;h1&gt;hi&lt;/h1&gt;") ||
		!strings.Contains(body, base+"/diff/visual?from=1&to=2") {
		t.Fatalf("diff: %d %s", w.Code, body)
	}
	if w := stranger.get(base+"/diff?from=1&to=2", "HX-Request", "true"); w.Code != http.StatusNotFound {
		t.Errorf("stranger diff = %d", w.Code)
	}
	if w := owner.get(base+"/diff?from=abc&to=2", "HX-Request", "true"); w.Code != http.StatusBadRequest {
		t.Errorf("bad from = %d", w.Code)
	}

	if w := stranger.get(base + "/diff/visual?from=1&to=2"); w.Code != http.StatusNotFound {
		t.Errorf("stranger visual = %d", w.Code)
	}
	if w := viewer.get(base+"/diff/visual?from=1&to=2", "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
		t.Errorf("cross-site visual = %d", w.Code)
	}
	notPNG := viewer.get(base + "/diff/visual?from=1&to=current")
	if fc.n != 1 || notPNG.Code != http.StatusInternalServerError {
		t.Errorf("visual of a fake capture: %d captures, status %d", fc.n, notPNG.Code)
	}
}

func TestLiveDiff(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	b := owner.createBoard("Sơ đồ")
	if err := e.ps.SetShare(context.Background(), owner.user, b.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	sid := e.addSnapshot(t, b.ID, `[{"coll":"elements","id":"a","data":{"type":"text","x":0,"y":0,"text":"Ý tưởng cũ"},"seq":1}]`)
	base := "/a/" + b.ID
	dialog := viewer.get(base+"/history", "HX-Request", "true").Body.String()
	if !strings.Contains(dialog, `hx-get="`+base+`/diff"`) || !strings.Contains(dialog, `value="current"`) {
		t.Fatalf("history dialog has no compare form:\n%s", dialog)
	}
	w := viewer.get(fmt.Sprintf("%s/diff?from=%d&to=current", base, sid), "HX-Request", "true")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Ý tưởng cũ") || !strings.Contains(body, "Đã xoá") || strings.Contains(body, "/diff/visual") {
		t.Fatalf("live diff: %d %s", w.Code, body)
	}
	if w := viewer.get(base + "/diff/visual?from=1&to=1"); w.Code != http.StatusNotFound {
		t.Errorf("live visual = %d", w.Code)
	}
}

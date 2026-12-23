package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestReviewWeb(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, rev, viewer := e.login(t, "owner@x.com"), e.login(t, "rev@x.com"), e.login(t, "view@x.com")
	p := owner.create("Báo cáo quý")
	for _, c := range []client{rev, viewer} {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, c.user.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	body := owner.get("/a/" + p.ID).Body.String()
	for _, want := range []string{`id="review"`, "Nháp", `action="/a/` + p.ID + `/review"`, `value="rev@x.com"`} {
		if !strings.Contains(body, want) {
			t.Errorf("owner view lacks %q", want)
		}
	}
	if w := viewer.form("/a/"+p.ID+"/review", url.Values{"reviewers": {"rev@x.com"}}); w.Code != http.StatusForbidden {
		t.Errorf("viewer request = %d", w.Code)
	}
	w := owner.form("/a/"+p.ID+"/review", url.Values{"reviewers": {"rev@x.com"}, "note": {"Nhờ xem"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+p.ID+"#review" {
		t.Fatalf("request = %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	body = rev.get("/a/" + p.ID).Body.String()
	for _, want := range []string{"Chờ duyệt", `action="/a/` + p.ID + `/review/decide"`, "Nhờ xem", "owner@x.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("reviewer view lacks %q", want)
		}
	}
	rev.form("/settings/lang", url.Values{"lang": {"en"}})
	if en := rev.get("/a/" + p.ID).Body.String(); !strings.Contains(en, `value="approved" required> Approve</label>`) || !strings.Contains(en, `x-on:click="open">Review</button>`) {
		t.Error("the English decision does not offer Approve")
	}
	rev.form("/settings/lang", url.Values{"lang": {"vi"}})
	if strings.Contains(viewer.get("/a/"+p.ID).Body.String(), "/review/decide") {
		t.Error("non-reviewer sees the decide form")
	}
	if w := viewer.form("/a/"+p.ID+"/review/decide", url.Values{"decision": {"approved"}}); w.Code != http.StatusForbidden {
		t.Errorf("non-reviewer decide = %d", w.Code)
	}
	if w := rev.form("/a/"+p.ID+"/review/decide", url.Values{"decision": {"changes"}, "note": {"Thiếu số liệu"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("decide = %d %s", w.Code, w.Body)
	}
	if body := owner.get("/a/" + p.ID).Body.String(); !strings.Contains(body, "Cần sửa") || !strings.Contains(body, "Thiếu số liệu") {
		t.Error("owner view lacks the decision")
	}
	list := owner.get("/?tab=mine&review=changes").Body.String()
	if !strings.Contains(list, "/a/"+p.ID) || !strings.Contains(list, `name="review"`) || !strings.Contains(list, `<option value="changes" selected>`) {
		t.Error("review filter missing or wrong")
	}
	if strings.Contains(owner.get("/?tab=mine&review=approved").Body.String(), "/a/"+p.ID) {
		t.Error("approved filter lists a page that needs changes")
	}
	if w := owner.get("/?review=maybe"); w.Code != http.StatusBadRequest {
		t.Errorf("bad review filter = %d", w.Code)
	}
}

func TestReviewActivityLink(t *testing.T) {
	for _, kind := range []string{notify.KindReviewRequest, notify.KindReviewDecision} {
		n := notify.Item{Note: notify.Note{PageID: "p1", Kind: kind, Ref: "r3"}}
		if got := activityHref(n); got != "/a/p1#review" {
			t.Errorf("%s href = %q", kind, got)
		}
	}
}

func TestPageStats(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor, viewer := e.login(t, "owner@x.com"), e.login(t, "ed@x.com"), e.login(t, "view@x.com")
	p := owner.create("Số liệu")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	tok, err := e.ps.EnablePublicLink(ctx, owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	viewer.get("/a/" + p.ID)
	viewer.get("/a/" + p.ID)
	viewer.do(http.MethodHead, "/a/"+p.ID, nil, "", false)
	anon(e.srv, "/p/"+tok)
	anon(e.srv, "/p/"+tok)
	if err := e.views.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	s, err := e.views.PageStats(ctx, p.ID)
	if err != nil || s.Members != 1 || s.Public != 2 {
		t.Fatalf("stats = %+v, %v", s, err)
	}
	for _, c := range []client{editor, viewer} {
		w := c.get("/a/" + p.ID + "/stats")
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "Ai đã xem") {
			t.Errorf("%s stats = %d", c.user.Email, w.Code)
		}
	}
	if strings.Contains(viewer.get("/a/"+p.ID).Body.String(), "/stats") {
		t.Error("viewer sees the stats link")
	}
	w := owner.get("/a/" + p.ID + "/stats")
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("owner stats = %d %s", w.Code, body)
	}
	for _, want := range []string{"Lượt xem", "view@x.com", "Số liệu"} {
		if !strings.Contains(body, want) {
			t.Errorf("stats page lacks %q", want)
		}
	}
	if strings.Contains(body, "/p/"+tok) {
		t.Error("stats page shows the public token")
	}
	admin := e.login(t, "admin@example.com")
	if body := admin.get("/admin/status").Body.String(); !strings.Contains(body, "Trang được xem nhiều") || !strings.Contains(body, "Số liệu") || !strings.Contains(body, "Lượt xem") {
		t.Error("status page lacks top pages")
	}
}

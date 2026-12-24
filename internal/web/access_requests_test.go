package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

const missingPage = "00000000-0000-4000-8000-000000000000"

func (c client) askAccess(id, note string) *httptest.ResponseRecorder {
	return c.form("/a/"+id+"/access-requests", url.Values{"note": {note}})
}

func (c client) accessRequests(id string) []pages.AccessRequest {
	c.t.Helper()
	rs, err := c.ps.AccessRequests(context.Background(), c.user, id)
	if err != nil {
		c.t.Fatal(err)
	}
	return rs
}

func TestAskingNeverTellsWhetherThePageExists(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, bob := e.login(t, "owner@x.com"), e.login(t, "bob@x.com")
	hidden, refused, trashed, purged := owner.create("Lương tháng"), owner.create("Bị từ chối"), owner.create("Đã xoá"), owner.create("Đã xoá hẳn")
	for _, id := range []string{trashed.ID, purged.ID} {
		if err := e.ps.Delete(ctx, owner.user, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.Exec(`DELETE FROM pages WHERE id = ?`, purged.ID); err != nil {
		t.Fatal(err)
	}
	bob.askAccess(refused.ID, "")
	if err := e.ps.DecideAccess(ctx, owner.user, owner.accessRequests(refused.ID)[0].ID, pages.RoleNone); err != nil {
		t.Fatal(err)
	}
	ids := []string{missingPage, "khong-phai-ma", hidden.ID, refused.ID, trashed.ID, purged.ID}
	same := func(what string, call func(id string) *httptest.ResponseRecorder, status int) {
		t.Helper()
		var first string
		for _, id := range ids {
			w := call(id)
			if w.Code != status {
				t.Errorf("%s %s = %d", what, id, w.Code)
			}
			got := strings.ReplaceAll(fmt.Sprint(w.Code, w.Header(), w.Body), id, "ID")
			if first == "" {
				first = got
			} else if got != first {
				t.Errorf("%s %s differs from a missing page:\n%s\n%s", what, id, got, first)
			}
		}
	}
	screens := func(when string) {
		t.Helper()
		same(when+": screen", func(id string) *httptest.ResponseRecorder { return bob.get("/a/" + id) }, http.StatusNotFound)
		same(when+": screen of an old version", func(id string) *httptest.ResponseRecorder { return bob.get("/a/" + id + "?v=2") }, http.StatusNotFound)
		same(when+": sent", func(id string) *httptest.ResponseRecorder { return bob.askAccess(id, "cho mình xem") }, http.StatusSeeOther)
		same(when+": sent screen", func(id string) *httptest.ResponseRecorder { return bob.get("/a/" + id + "?asked=1") }, http.StatusNotFound)
		same(when+": long note", func(id string) *httptest.ResponseRecorder { return bob.askAccess(id, strings.Repeat("a", 501)) }, http.StatusBadRequest)
	}
	screens("fresh")
	screens("already asked")
	for i := range 20 {
		bob.askAccess(fmt.Sprintf("00000000-0000-4000-9000-%012d", i), "")
	}
	screens("over the limit")

	body := bob.get("/a/" + hidden.ID).Body.String()
	for _, want := range []string{"không tìm thấy trang", "Xin quyền xem", `action="/a/` + hidden.ID + `/access-requests"`, `maxlength="500"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen lacks %q", want)
		}
	}
	sent := bob.get("/a/" + hidden.ID + "?asked=1").Body.String()
	if !strings.Contains(sent, `role="status"`) || strings.Contains(sent, `name="note"`) {
		t.Error("the sent screen shows the form again or says nothing")
	}
	if got := bob.askAccess(hidden.ID, "").Header().Get("Location"); got != "/a/"+hidden.ID+"?asked=1" {
		t.Errorf("after sending = %q", got)
	}
}

func TestOnlyMembersMayAsk(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	p, open := owner.create("Mật"), owner.create("Mở")
	if err := e.ps.InviteGuest(ctx, owner.user, open.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.test")
	if w := guest.get("/a/" + p.ID); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Xin quyền") {
		t.Errorf("guest screen = %d", w.Code)
	}
	if w := guest.askAccess(p.ID, ""); w.Code != http.StatusNotFound {
		t.Errorf("guest asks = %d", w.Code)
	}
	if w := anonGet(e.srv, "/a/"+p.ID); w.Code != http.StatusSeeOther && w.Code != http.StatusFound || strings.Contains(w.Body.String(), "Xin quyền") {
		t.Errorf("visitor = %d", w.Code)
	}
	bob := e.login(t, "bob@x.com")
	for _, hdr := range [][]string{{"X-Requested-With", "fetch"}, {"HX-Request", "true"}} {
		if w := bob.get("/a/"+p.ID, hdr...); w.Code != http.StatusNotFound || strings.TrimSpace(w.Body.String()) != "không tìm thấy trang" {
			t.Errorf("%v = %d %s", hdr, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/a/" + p.ID + "/share", "/offline/a/" + p.ID} {
		if w := bob.get(path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Xin quyền") {
			t.Errorf("%s = %d", path, w.Code)
		}
	}
	if w := owner.get("/a/" + p.ID + "?v=9"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Xin quyền") {
		t.Errorf("a missing version of one's own page = %d", w.Code)
	}
	if err := e.ps.Delete(ctx, owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if w := owner.get("/a/" + p.ID); w.Code != http.StatusOK {
		t.Errorf("the owner's trashed page = %d", w.Code)
	}
}

func TestOwnerDecidesFromTheInboxAndTheShareDialog(t *testing.T) {
	e := newTestEnv(t)
	owner, bob, carol := e.login(t, "owner@x.com"), e.login(t, "bob@x.com"), e.login(t, "carol@x.com")
	p := owner.create("Kế hoạch")
	bob.askAccess(p.ID, `<script>alert(1)</script>`+"\ndòng hai")
	carol.askAccess(p.ID, "")
	rs := owner.accessRequests(p.ID)
	if len(rs) != 2 {
		t.Fatalf("requests = %+v", rs)
	}
	path := func(r pages.AccessRequest) string { return fmt.Sprintf("/a/%s/access-requests/%d", p.ID, r.ID) }
	for name, body := range map[string]string{"inbox": owner.get("/activity").Body.String(), "dialog": owner.get("/a/" + p.ID + "/share").Body.String()} {
		for _, want := range []string{path(rs[0]), path(rs[1]), "bob@x.com", "&lt;script&gt;alert(1)", "dòng hai"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
		if strings.Contains(body, "<script>alert") {
			t.Errorf("%s runs the note", name)
		}
	}
	if body := owner.get("/activity").Body.String(); !strings.Contains(body, fmt.Sprintf(`id="access-%d"`, rs[1].ID)) {
		t.Error("the inbox has no anchor for the notification")
	}
	if body := bob.get("/activity").Body.String(); strings.Contains(body, "/access-requests/") || strings.Contains(body, "Kế hoạch") {
		t.Error("the asker's inbox tells about the request")
	}
	if w := bob.form(path(rs[1]), url.Values{"role": {"edit"}}); w.Code != http.StatusNotFound {
		t.Errorf("the asker decides = %d", w.Code)
	}
	if w := owner.form(path(rs[1]), url.Values{"role": {"owner"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad role = %d", w.Code)
	}
	if w := owner.form(path(rs[1]), url.Values{"role": {"view"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/activity" {
		t.Errorf("approve from the inbox = %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := bob.get("/a/" + p.ID); w.Code != http.StatusOK {
		t.Errorf("bob after the approval = %d", w.Code)
	}
	w := owner.do(http.MethodPost, path(rs[0]), strings.NewReader("role=off"), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/access-requests/") || !strings.Contains(w.Body.String(), "bob@x.com") {
		t.Errorf("refuse from the dialog = %d %s", w.Code, w.Body)
	}
	if w := carol.get("/a/" + p.ID); w.Code != http.StatusNotFound {
		t.Errorf("carol after the refusal = %d", w.Code)
	}
	if w := owner.form(path(rs[0]), url.Values{"role": {"view"}}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "đã được xử lý") {
		t.Errorf("second decision = %d", w.Code)
	}
}

func TestAccessRequestNoteLinksToTheInbox(t *testing.T) {
	got := activityHref(notify.Item{Note: notify.Note{Kind: notify.KindAccessRequest, PageID: "p", Ref: "x5"}})
	if !reflect.DeepEqual(got, "/activity#access-5") {
		t.Errorf("href = %q", got)
	}
}

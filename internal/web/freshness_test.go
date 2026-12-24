package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestReviewDayOnThePageAndInTheList(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, an := e.login(t, "owner@x.com"), e.login(t, "an@x.com")
	p, other := owner.create("Quy trình"), owner.create("Trang khác")
	for _, id := range []string{p.ID, other.ID} {
		if err := e.ps.SetShare(ctx, owner.user, id, "an@x.com", pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	path, badge := "/a/"+p.ID, "Có thể đã cũ"
	if body := owner.get(path + "/freshness/edit").Body.String(); !strings.Contains(body, `value="an@x.com"`) || !strings.Contains(body, `value="owner@x.com"`) {
		t.Errorf("dialog = %s", body)
	}
	if w := an.get(path + "/freshness/edit"); w.Code != http.StatusForbidden {
		t.Errorf("a reader opens the dialog = %d", w.Code)
	}
	set := func(c client, v url.Values, want int) {
		t.Helper()
		if w := c.form(path+"/freshness", v); w.Code != want {
			t.Fatalf("set %v = %d %s", v, w.Code, w.Body)
		}
	}
	today := time.Now().Format(time.DateOnly)
	set(an, url.Values{"person": {"an@x.com"}, "every": {"1"}}, http.StatusForbidden)
	set(owner, url.Values{"person": {"an@x.com"}, "every": {"x"}}, http.StatusBadRequest)
	set(owner, url.Values{"person": {"an@x.com"}, "every": {"3"}, "day": {today}}, http.StatusSeeOther)
	if body := an.get(path).Body.String(); strings.Contains(body, badge) || !strings.Contains(body, `id="freshness"`) {
		t.Error("the day of an interval has not come, but the page says so, or the panel is missing")
	}
	set(owner, url.Values{"person": {"an@x.com"}, "every": {"day"}, "day": {today}}, http.StatusSeeOther)
	body := an.get(path).Body.String()
	if !strings.Contains(body, badge) || !strings.Contains(body, "Nội dung vẫn đúng") || strings.Contains(body, path+"/freshness/edit") {
		t.Errorf("the page for the person in charge = %s", body)
	}
	if list := an.get("/?tab=shared").Body.String(); strings.Count(list, `badge-clay">`+badge) != 1 {
		t.Error("the list does not show one badge")
	}
	if list := an.get("/?tab=shared&outdated=1").Body.String(); !strings.Contains(list, "Quy trình") || strings.Contains(list, "Trang khác") || !strings.Contains(list, `name="outdated" value="1" checked`) {
		t.Error("the filter does not work")
	}
	if w := an.form(path+"/freshness/confirm", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("confirm = %d", w.Code)
	}
	if strings.Contains(an.get(path).Body.String(), badge) {
		t.Error("still outdated after confirming")
	}
	if w := owner.form(path+"/freshness/clear", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("clear = %d", w.Code)
	}
	if strings.Contains(an.get(path).Body.String(), `id="freshness"`) {
		t.Error("the panel stays after clearing")
	}
}

func TestThePanelSaysWhenNobodyIsInCharge(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, ed := e.login(t, "owner@x.com"), e.login(t, "ed@x.com")
	p := owner.create("Quy trình")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, "ed@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetFreshness(ctx, owner.user, p.ID, pages.FreshnessPlan{Person: "owner@x.com", Months: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = 'owner@x.com'`); err != nil {
		t.Fatal(err)
	}
	if body := ed.get("/a/" + p.ID).Body.String(); !strings.Contains(body, "Chưa có ai phụ trách") || !strings.Contains(body, "/freshness/confirm") {
		t.Error("the panel hides that nobody is in charge")
	}
}

func TestReviewDayIsHiddenFromGuests(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	p := owner.create("Quy trình")
	if err := e.ps.SetFreshness(ctx, owner.user, p.ID, pages.FreshnessPlan{Person: "owner@x.com", Day: time.Now().Format(time.DateOnly)}); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.test")
	for _, path := range []string{"/a/" + p.ID, "/", "/?tab=shared&outdated=1"} {
		if body := guest.get(path).Body.String(); strings.Contains(body, "Có thể đã cũ</") || strings.Contains(body, `id="freshness"`) {
			t.Errorf("a guest sees the review day on %s", path)
		}
	}
	if w := guest.get("/broken-links"); w.Code != http.StatusNotFound {
		t.Errorf("a guest opens the broken links = %d", w.Code)
	}
}

func TestBrokenLinksScreen(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	if body := owner.get("/broken-links").Body.String(); !strings.Contains(body, "Không có liên kết hỏng") {
		t.Error("no empty state")
	}
	p, gone := owner.create("Mục lục"), owner.create("Trang bỏ")
	if err := e.ps.Delete(ctx, owner.user, gone.ID); err != nil {
		t.Fatal(err)
	}
	const missing = "00000000-0000-4000-8000-000000000001"
	if err := e.ps.SetRefs(ctx, p.ID, []string{gone.ID, missing}); err != nil {
		t.Fatal(err)
	}
	body := owner.get("/broken-links").Body.String()
	for _, want := range []string{"Mục lục", "Trang bỏ", "Trong thùng rác", "Không mở được", missing, "sau khi trang được lưu"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen lacks %q", want)
		}
	}
	if !strings.Contains(owner.get("/keys").Body.String(), `href="/broken-links"`) {
		t.Error("no way to the screen")
	}
}

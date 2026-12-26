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

func TestLockingOnThePageAndInTheList(t *testing.T) {
	e := newTestEnv(t)
	owner, an := e.login(t, "owner@x.com"), e.login(t, "an@x.com")
	p, other := owner.create("Quy trình"), owner.create("Trang khác")
	for _, id := range []string{p.ID, other.ID} {
		if err := e.ps.SetShare(context.Background(), owner.user, id, "an@x.com", pages.RoleEdit); err != nil {
			t.Fatal(err)
		}
	}
	path := "/a/" + p.ID
	bar, lock, unlock, rename, upload := `id="locked"`, `action="`+path+`/lock"`, `action="`+path+`/unlock"`, `action="`+path+`/rename"`, `action="`+path+`/versions"`
	shows := func(c client, want, without []string) {
		t.Helper()
		body := c.get(path).Body.String()
		for _, s := range want {
			if !strings.Contains(body, s) {
				t.Errorf("the page lacks %s", s)
			}
		}
		for _, s := range without {
			if strings.Contains(body, s) {
				t.Errorf("the page still has %s", s)
			}
		}
	}
	post := func(c client, action string, v url.Values, want int) {
		t.Helper()
		if w := c.form(path+"/"+action, v); w.Code != want {
			t.Fatalf("%s = %d %s", action, w.Code, w.Body)
		}
	}
	const closed = "<div data-while-open hidden>"
	shows(owner, []string{lock, rename, upload, "/editors-lock"}, []string{bar, unlock, closed})
	shows(an, []string{rename}, []string{bar, lock, unlock, "/editors-lock"})
	post(an, "lock", url.Values{}, http.StatusForbidden)
	post(an, "editors-lock", url.Values{"on": {"1"}}, http.StatusForbidden)
	post(owner, "editors-lock", url.Values{"on": {"1"}}, http.StatusSeeOther)
	shows(an, []string{lock}, []string{"/editors-lock"})

	post(owner, "lock", url.Values{}, http.StatusSeeOther)
	shows(owner, []string{bar, "owner@x.com", unlock, closed}, []string{lock})
	shows(an, []string{bar, "owner@x.com", closed}, []string{lock, unlock})
	post(an, "unlock", url.Values{}, http.StatusForbidden)
	if w := owner.form(path+"/rename", url.Values{"title": {"Khác"}}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "đã chốt") {
		t.Errorf("rename = %d", w.Code)
	}
	if body := owner.get(path + "/versions").Body.String(); strings.Contains(body, "/restore") {
		t.Error("the versions offer a restore")
	}
	if body := an.get(path + "/attachments").Body.String(); strings.Contains(body, `type="file"`) {
		t.Error("the attachments take a file")
	}
	if list := an.get("/?tab=shared").Body.String(); strings.Count(list, ">Đã chốt</span>") != 1 {
		t.Error("the list does not show one mark")
	}
	if list := an.get("/?tab=shared&locked=1").Body.String(); !strings.Contains(list, "Quy trình") || strings.Contains(list, "Trang khác") ||
		!strings.Contains(list, `name="locked" value="1" checked`) || !strings.Contains(list, "data-chip") {
		t.Error("the filter does not work")
	}

	post(owner, "unlock", url.Values{}, http.StatusSeeOther)
	post(an, "lock", url.Values{}, http.StatusSeeOther)
	shows(an, []string{bar, unlock}, []string{lock})
	post(an, "unlock", url.Values{}, http.StatusSeeOther)
	shows(owner, []string{rename, upload}, []string{bar, closed})
}

func TestAnOpenTabAsksForTheLock(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, an := e.login(t, "owner@x.com"), e.login(t, "an@x.com")
	p := owner.create("Quy trình")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, "an@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	outside := e.loginGuest(t, "guest@out.test")
	path := "/a/" + p.ID + "/lock"
	ask := func(c client) string {
		t.Helper()
		w := c.get(path)
		if w.Code != http.StatusOK {
			t.Fatalf("the lock = %d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	if s := ask(owner); strings.Contains(s, `id="locked"`) || !strings.Contains(s, `id="lock-menu" hx-swap-oob="innerHTML"`) || !strings.Contains(s, `action="`+path+`"`) {
		t.Errorf("an open page: %s", s)
	}
	if w := owner.form(path, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("lock = %d", w.Code)
	}
	if s := ask(owner); !strings.Contains(s, `id="locked"`) || !strings.Contains(s, "/unlock") || strings.Contains(s, "<html") {
		t.Errorf("the owner: %s", s)
	}
	if s := ask(an); !strings.Contains(s, "owner@x.com") || strings.Contains(s, "/unlock") {
		t.Errorf("an editor: %s", s)
	}
	if s := ask(outside); !strings.Contains(s, `id="locked"`) || strings.Contains(s, "owner@") {
		t.Errorf("someone outside: %s", s)
	}
	if w := owner.form("/a/"+p.ID+"/unlock", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("unlock = %d", w.Code)
	}
	if s := ask(an); strings.Contains(s, "<form") {
		t.Errorf("an editor who may not lock: %s", s)
	}
	if err := e.ps.SetEditorsLock(ctx, owner.user, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if s := ask(an); !strings.Contains(s, `action="`+path+`"`) || strings.Contains(s, "/editors-lock") {
		t.Errorf("an editor who may lock: %s", s)
	}
	if w := an.form(path, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("an editor locks = %d", w.Code)
	}
	if s := ask(an); !strings.Contains(s, `id="locked"`) || strings.Count(s, "/unlock") != 2 {
		t.Errorf("an editor with their own lock: %s", s)
	}
	if w := e.login(t, "la@x.com").get(path); w.Code != http.StatusNotFound {
		t.Errorf("someone without access = %d", w.Code)
	}
	tok, err := e.ps.EnablePublicLink(ctx, owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	link := "/p/" + tok
	if body := anon(e.srv, link).Body.String(); !strings.Contains(body, "Đã chốt") || strings.Contains(body, "owner@") {
		t.Error("a public visitor does not see that the page is locked, or sees by whom")
	}
	if w := owner.form("/a/"+p.ID+"/unlock", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("unlock = %d", w.Code)
	}
	if strings.Contains(anon(e.srv, link).Body.String(), "Đã chốt") {
		t.Error("a public visitor still sees the page as locked")
	}
}

func TestSwitchingTheLockTooOftenSaysSo(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Quy trình")
	code, body := http.StatusSeeOther, ""
	for n := 0; n < 40 && code == http.StatusSeeOther; n++ {
		w := owner.form("/a/"+p.ID+[]string{"/lock", "/unlock"}[n%2], url.Values{})
		code, body = w.Code, w.Body.String()
	}
	if code != http.StatusTooManyRequests || !strings.Contains(body, "quá nhanh") {
		t.Errorf("many turns = %d", code)
	}
}

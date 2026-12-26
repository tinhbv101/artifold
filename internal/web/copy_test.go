package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAGuestIsNotOfferedACopyAndCannotMakeOne(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Quy trình")
	if err := e.ps.InviteGuest(context.Background(), owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest, path := e.loginGuest(t, "guest@out.test"), "/a/"+p.ID+"/copy"
	for _, at := range []string{"/", "/a/" + p.ID} {
		if !strings.Contains(owner.get(at).Body.String(), path) || strings.Contains(guest.get(at).Body.String(), path) {
			t.Errorf("%s: a member is offered a copy and a guest is not: that is not so", at)
		}
	}
	if w := guest.get(path); w.Code != http.StatusNotFound {
		t.Errorf("a guest's dialog = %d", w.Code)
	}
	if w := guest.form(path, url.Values{"title": {"x"}}); w.Code != http.StatusNotFound {
		t.Errorf("a guest's copy = %d", w.Code)
	}
}

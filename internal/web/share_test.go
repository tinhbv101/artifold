package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func (c client) postVersion(id string, base int) *httptest.ResponseRecorder {
	c.t.Helper()
	body, ct := multipartBody(c.t, map[string]string{"base_version": strconv.Itoa(base)}, map[string]string{"index.html": "v"})
	return c.do(http.MethodPost, "/a/"+id+"/versions", body, ct, true)
}

func TestShareFlow(t *testing.T) {
	e := newTestEnv(t)
	owner, b, c := e.login(t, "owner@x.com"), e.login(t, "b@x.com"), e.login(t, "c@x.com")
	p := owner.create("Page")
	base := "/a/" + p.ID

	w := owner.form(base+"/shares", url.Values{"email": {"B@x.com "}, "role": {"edit"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "b@x.com") {
		t.Fatalf("share edit: %d %s", w.Code, w.Body)
	}
	if w := b.postVersion(p.ID, 1); w.Code != http.StatusSeeOther {
		t.Fatalf("editor version POST = %d: %s", w.Code, w.Body)
	}
	if w := owner.form(base+"/shares", url.Values{"email": {"b@x.com"}, "role": {"view"}}); w.Code != http.StatusOK {
		t.Fatalf("share view: %d %s", w.Code, w.Body)
	}
	if w := b.postVersion(p.ID, 2); w.Code != http.StatusForbidden {
		t.Fatalf("viewer version POST = %d", w.Code)
	}
	if w := owner.form(base+"/shares/delete", url.Values{"email": {"b@x.com"}}); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "b@x.com") {
		t.Fatalf("remove share: %d %s", w.Code, w.Body)
	}
	if w := b.get(base); w.Code != http.StatusNotFound {
		t.Fatalf("removed user view = %d", w.Code)
	}

	if w := owner.form(base+"/shares", url.Values{"email": {"c@x.com"}, "role": {"edit"}}); w.Code != http.StatusOK {
		t.Fatalf("share c: %d", w.Code)
	}
	tests := []struct {
		name string
		w    *httptest.ResponseRecorder
		want int
	}{
		{"owner opens dialog", owner.get(base + "/share"), http.StatusOK},
		{"editor opens dialog", c.get(base + "/share"), http.StatusForbidden},
		{"stranger opens dialog", b.get(base + "/share"), http.StatusNotFound},
		{"editor shares", c.form(base+"/shares", url.Values{"email": {"b@x.com"}, "role": {"view"}}), http.StatusForbidden},
		{"not whitelisted", owner.form(base+"/shares", url.Values{"email": {"nobody@x.com"}, "role": {"view"}}), http.StatusBadRequest},
		{"bad role", owner.form(base+"/shares", url.Values{"email": {"b@x.com"}, "role": {"owner"}}), http.StatusBadRequest},
	}
	for _, tt := range tests {
		if tt.w.Code != tt.want {
			t.Errorf("%s: code %d, want %d: %s", tt.name, tt.w.Code, tt.want, tt.w.Body)
		}
	}
}

func TestTeamAccess(t *testing.T) {
	e := newTestEnv(t)
	owner, third := e.login(t, "owner@x.com"), e.login(t, "third@x.com")
	p := owner.create("Team page")
	set := func(role string) int { return owner.form("/a/"+p.ID+"/team-access", url.Values{"role": {role}}).Code }

	if code := set("view"); code != http.StatusOK {
		t.Fatalf("team view = %d", code)
	}
	if !strings.Contains(third.get("/?tab=team").Body.String(), "/a/"+p.ID) {
		t.Fatal("page not in team tab")
	}
	if code := set("off"); code != http.StatusOK {
		t.Fatalf("team off = %d", code)
	}
	if w := third.get("/a/" + p.ID); w.Code != http.StatusNotFound {
		t.Fatalf("view after off = %d", w.Code)
	}
	if code := set("owner"); code != http.StatusBadRequest {
		t.Fatalf("bad role = %d", code)
	}
}

func TestEmailSuggestions(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	for i := range 12 {
		e.login(t, "team"+strconv.Itoa(i)+"@x.com")
	}
	e.login(t, `<b>"q"@x.com`)

	body := u.get("/emails?q=TEAM").Body.String()
	if n := strings.Count(body, "<option"); n != 10 {
		t.Fatalf("options = %d, want 10: %s", n, body)
	}
	body = u.get("/emails?q=q").Body.String()
	if strings.Contains(body, "<b>") || !strings.Contains(body, "&lt;b&gt;") {
		t.Fatalf("email not escaped: %s", body)
	}
	if w := (client{t: t, srv: e.srv}).get("/emails?q=a"); w.Code != http.StatusFound {
		t.Fatalf("anonymous code = %d", w.Code)
	}
}

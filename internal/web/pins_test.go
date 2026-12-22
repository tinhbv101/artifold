package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPins(t *testing.T) {
	e := newTestEnv(t)
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "s@x.com")
	old := owner.create("Old page")
	time.Sleep(1100 * time.Millisecond) // updated_at has second resolution
	owner.create("New page")
	pin := "/a/" + old.ID + "/pin"

	// cards skips the header, whose "New page" button would match too.
	cards := func(body string) string { _, after, _ := strings.Cut(body, `class="cards"`); return after }
	if body := cards(owner.get("/").Body.String()); strings.Index(body, "New page") > strings.Index(body, "Old page") {
		t.Fatal("unpinned list not newest first")
	}
	w := owner.do(http.MethodPost, pin, strings.NewReader("on=1"), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	if w.Code != http.StatusNoContent || w.Header().Get("HX-Trigger") != "refresh" {
		t.Fatalf("htmx pin: %d %q", w.Code, w.Header().Get("HX-Trigger"))
	}
	body := cards(owner.get("/").Body.String())
	if strings.Index(body, "Old page") > strings.Index(body, "New page") {
		t.Error("pinned page not first")
	}
	if !strings.Contains(body, `action="`+pin+`"`) || !strings.Contains(body, `aria-pressed="true"`) {
		t.Error("card has no pressed pin toggle")
	}
	if !strings.Contains(owner.get("/a/"+old.ID).Body.String(), "Bỏ ghim") {
		t.Error("view page has no unpin button")
	}

	w = owner.form(pin, url.Values{"on": {"0"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+old.ID {
		t.Fatalf("form unpin: %d %q", w.Code, w.Header().Get("Location"))
	}
	if strings.Contains(owner.get("/").Body.String(), `aria-pressed="true"`) {
		t.Error("still pinned after unpin")
	}
	if w := stranger.form(pin, url.Values{"on": {"1"}}); w.Code != http.StatusNotFound {
		t.Errorf("stranger pin = %d", w.Code)
	}
	if w := owner.do(http.MethodPost, pin, strings.NewReader("on=1"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("pin without csrf = %d", w.Code)
	}
	owner.form("/a/"+old.ID+"/delete", url.Values{})
	if body := owner.get("/?tab=trash").Body.String(); !strings.Contains(body, "Old page") || strings.Contains(body, "/pin") {
		t.Error("trash tab shows pin toggles")
	}
}

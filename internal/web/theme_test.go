package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestThemeIsSavedPerUserAndRenderedWithoutAFlash(t *testing.T) {
	e := newTestEnv(t)
	c, other := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")

	page := c.get("/keys").Body.String()
	for _, want := range []string{`data-theme="system"`, `content="light dark"`, `value="system" checked`, "Theo thiết bị"} {
		if !strings.Contains(page, want) {
			t.Errorf("default settings page lacks %q", want)
		}
	}
	if w := c.form("/settings/theme", url.Values{"theme": {"sepia"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown theme = %d", w.Code)
	}
	if w := c.form("/settings/theme", url.Values{"theme": {"dark"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	page = c.get("/keys").Body.String()
	for _, want := range []string{`data-theme="dark" class="dark"`, `name="color-scheme" content="dark"`, `value="dark" checked`} {
		if !strings.Contains(page, want) {
			t.Errorf("dark page lacks %q", want)
		}
	}
	if strings.Contains(other.get("/").Body.String(), `class="dark"`) {
		t.Error("one user's theme reached another")
	}
	if w := c.form("/settings/theme", url.Values{"theme": {"light"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save light = %d", w.Code)
	}
	if page = c.get("/").Body.String(); strings.Contains(page, `class="dark"`) || !strings.Contains(page, `name="color-scheme" content="light"`) {
		t.Error("light choice not rendered")
	}
}

func TestGuestsCanSaveATheme(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Board")
	if err := e.ps.InviteGuest(context.Background(), owner.user, p.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	if w := g.form("/settings/theme", url.Values{"theme": {"dark"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("guest saves a theme = %d", w.Code)
	}
	if !strings.Contains(g.get("/a/"+p.ID).Body.String(), `class="dark"`) {
		t.Error("guest page is not dark")
	}
}

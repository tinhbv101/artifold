package web

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/i18n"
)

func TestSettingsLanguageSwitchesTheUI(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "an@example.test")
	body := c.get("/keys").Body.String()
	for _, want := range []string{`<html lang="vi" data-theme="system">`, `action="/settings/lang"`, `value="vi" selected`, `value="en"`, "Hoạt động"} {
		if !strings.Contains(body, want) {
			t.Fatalf("vi settings page lacks %q", want)
		}
	}
	if w := c.form("/settings/lang", url.Values{"lang": {"fr"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("unsupported language = %d", w.Code)
	}
	if w := c.form("/settings/lang", url.Values{"lang": {"en"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	body = c.get("/keys", "Accept-Language", "vi").Body.String()
	for _, want := range []string{`<html lang="en" data-theme="system">`, `value="en" selected`, "Activity", "Sites"} {
		if !strings.Contains(body, want) {
			t.Fatalf("en settings page lacks %q", want)
		}
	}
	if strings.Contains(body, "Trang web") {
		t.Fatal("en page still shows Vietnamese nav")
	}
	list := c.get("/").Body.String()
	if !strings.Contains(list, "Search pages") || strings.Contains(list, "Tìm trang") {
		t.Fatal("page list not in English")
	}
}

func TestSignedOutPagesFollowAcceptLanguage(t *testing.T) {
	e := newTestEnv(t)
	get := func(lang string) string {
		r := httptest.NewRequest(http.MethodGet, "/login", nil)
		r.Host = "localhost:8080"
		if lang != "" {
			r.Header.Set("Accept-Language", lang)
		}
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, r)
		return w.Body.String()
	}
	r := httptest.NewRequest(http.MethodGet, "/login", nil)
	r.Host = "localhost:8080"
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	if !strings.Contains(w.Header().Get("Vary"), "Accept-Language") {
		t.Fatal("signed-out page lacks Vary: Accept-Language")
	}
	if b := get("en-US,en;q=0.9"); !strings.Contains(b, `<html lang="en">`) {
		t.Fatal("english browser did not get english")
	}
	if b := get(""); !strings.Contains(b, `<html lang="vi">`) {
		t.Fatal("default is not vietnamese")
	}
}

var tKey = regexp.MustCompile(`\{\{-?\s*t "([^"]+)"|\(t "([^"]+)"`)

func TestTemplateKeysExist(t *testing.T) {
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(templateFS, p)
		for _, m := range tKey.FindAllStringSubmatch(string(b), -1) {
			k := m[1] + m[2]
			if !i18n.Has(k) {
				t.Errorf("%s uses missing key %q", p, k)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEnglishLayoutLoadsTheScriptCatalog(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "an@example.test")
	if strings.Contains(c.get("/").Body.String(), "/i18n/en.js") {
		t.Fatal("vietnamese layout loads the english catalog")
	}
	c.form("/settings/lang", url.Values{"lang": {"en"}})
	if !strings.Contains(c.get("/").Body.String(), `<script src="/i18n/en.js?v=`) {
		t.Fatal("english layout lacks the catalog script")
	}
	w := c.get("/i18n/en.js")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `globalThis.TP_I18N=`) || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("catalog = %d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestBuiltinTemplateTitleFollowsTheLanguage(t *testing.T) {
	e := newTestEnv(t)
	c := e.login(t, "an@example.test")
	if err := e.store.SetLang(context.Background(), c.user.ID, "en"); err != nil {
		t.Fatal(err)
	}
	w := c.form("/pages/template", url.Values{"template": {"retro"}})
	if !strings.Contains(c.get(w.Header().Get("Location")).Body.String(), "<title>Retrospective · Artifold</title>") {
		t.Fatal("english user got a vietnamese default title")
	}
}

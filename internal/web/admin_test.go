package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAdminWhitelist(t *testing.T) {
	e := newTestEnv(t)
	admin, user := e.login(t, "admin@example.com"), e.login(t, "user@x.com")
	ctx := context.Background()

	for _, w := range []interface{ Result() *http.Response }{
		user.get("/admin/whitelist"),
		user.form("/admin/whitelist", url.Values{"email": {"evil@x.com"}}),
		user.form("/admin/whitelist/delete", url.Values{"email": {"admin@example.com"}}),
	} {
		if code := w.Result().StatusCode; code != http.StatusNotFound {
			t.Fatalf("non-admin code = %d", code)
		}
	}
	if ok, _ := e.store.IsAllowed(ctx, "evil@x.com"); ok {
		t.Fatal("non-admin added an email")
	}

	if w := admin.form("/admin/whitelist", url.Values{"email": {" New@X.com"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if ok, _ := e.store.IsAllowed(ctx, "new@x.com"); !ok {
		t.Fatal("new@x.com not allowed")
	}
	if !strings.Contains(admin.get("/admin/whitelist").Body.String(), "new@x.com") {
		t.Fatal("list misses new@x.com")
	}
	newcomer := e.login(t, "new@x.com")
	if w := admin.form("/admin/whitelist/delete", url.Values{"email": {"new@x.com"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := newcomer.get("/"); w.Code != http.StatusFound || w.Header().Get("Location") != "/login" {
		t.Fatalf("removed user: %d %q", w.Code, w.Header().Get("Location"))
	}

	tests := []struct {
		name, path, email, msg string
	}{
		{"remove admin", "/admin/whitelist/delete", "Admin@example.com", "admin email cannot be removed"},
		{"blank email", "/admin/whitelist", "  ", "enter an email address"},
	}
	for _, tt := range tests {
		w := admin.form(tt.path, url.Values{"email": {tt.email}})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tt.msg) {
			t.Errorf("%s: %d %s", tt.name, w.Code, w.Body)
		}
	}
}

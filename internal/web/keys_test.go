package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var plaintextKey = regexp.MustCompile(`tp_[0-9a-f]{8}_[A-Za-z0-9_-]{43}`)

func TestKeysPage(t *testing.T) {
	e := newTestEnv(t)
	u, other := e.login(t, "owner@x.com"), e.login(t, "other@x.com")
	ctx := context.Background()

	w := u.form("/keys", url.Values{"name": {"Laptop"}})
	body := w.Body.String()
	key := plaintextKey.FindString(body)
	if w.Code != http.StatusOK || key == "" {
		t.Fatalf("create: %d %s", w.Code, body)
	}
	cmd := `claude mcp add --transport http pages http://localhost:8080/mcp --header &#34;Authorization: Bearer ` + key + `&#34;`
	if !strings.Contains(body, cmd) {
		t.Fatalf("command missing from %s", body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", w.Header().Get("Cache-Control"))
	}
	list := u.get("/keys")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), key) || !strings.Contains(list.Body.String(), "Laptop") {
		t.Fatalf("list: %d plaintext shown or name missing", list.Code)
	}
	if w := u.form("/keys", url.Values{"name": {"  "}}); w.Code != http.StatusBadRequest {
		t.Fatalf("blank name = %d", w.Code)
	}

	keys, err := e.keys.List(ctx, u.user.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v, %v", keys, err)
	}
	revoke := "/keys/" + strconv.FormatInt(keys[0].ID, 10) + "/revoke"
	if w := other.form(revoke, url.Values{}); w.Code != http.StatusNotFound {
		t.Fatalf("other user revoke = %d", w.Code)
	}
	if _, err := e.keys.Verify(ctx, key); err != nil {
		t.Fatalf("key should still work: %v", err)
	}
	if w := u.form(revoke, url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/keys" {
		t.Fatalf("revoke: %d %q", w.Code, w.Header().Get("Location"))
	}
	if _, err := e.keys.Verify(ctx, key); err == nil {
		t.Fatal("revoked key still verifies")
	}
	if w := u.form("/keys/abc/revoke", url.Values{}); w.Code != http.StatusNotFound {
		t.Fatalf("bad id = %d", w.Code)
	}
}

func TestExtensionOnlyKey(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	w := u.form("/keys", url.Values{"name": {"Tiện ích"}, "scope": {"clips"}})
	key := plaintextKey.FindString(w.Body.String())
	if w.Code != http.StatusOK || key == "" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if _, err := e.keys.Verify(context.Background(), key); err == nil {
		t.Fatal("extension-only key works on MCP")
	}
	if !strings.Contains(u.get("/keys").Body.String(), "Chỉ tiện ích") {
		t.Error("list does not mark the extension-only key")
	}
	if strings.Contains(w.Body.String(), "claude mcp add") {
		t.Error("extension-only key offered as an MCP command")
	}
}

func TestReadOnlyKey(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	w := u.form("/keys", url.Values{"name": {"CI"}, "scope": {"read"}})
	key := plaintextKey.FindString(w.Body.String())
	if w.Code != http.StatusOK || key == "" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if _, scope, err := e.keys.Lookup(context.Background(), key); err != nil || scope != "read" {
		t.Fatalf("scope = %q %v", scope, err)
	}
	if !strings.Contains(u.get("/keys").Body.String(), "Chỉ đọc") {
		t.Error("list does not mark the read-only key")
	}
	if w := u.form("/keys", url.Values{"name": {"x"}, "scope": {"admin"}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown scope = %d", w.Code)
	}
	full := u.form("/keys", url.Values{"name": {"laptop"}})
	if k := plaintextKey.FindString(full.Body.String()); k == "" {
		t.Fatalf("default create: %s", full.Body)
	} else if _, scope, _ := e.keys.Lookup(context.Background(), k); scope != "full" {
		t.Errorf("default scope = %q", scope)
	}
}

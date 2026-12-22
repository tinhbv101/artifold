package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/notion"
	"teampages/internal/pages"
)

const (
	goodToken  = "secret-good-0123456789"
	blindToken = "secret-blind-0123456789" // accepted by Notion but cannot read any data source
)

var dsID = strings.Repeat("a", 32)

func notionJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fakeNotion answers the Notion endpoints livedata uses and returns its URL.
func fakeNotion(t *testing.T) string {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer secret-") {
			notionJSON(w, 401, map[string]string{"code": "unauthorized"})
			return
		}
		notionJSON(w, 200, map[string]any{"bot": map[string]any{"workspace_name": "Acme <i>"}})
	})
	mux.HandleFunc("GET /v1/data_sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		notionJSON(w, 200, map[string]any{"id": r.PathValue("id"), "title": []any{map[string]any{"plain_text": "Tasks <b>"}}})
	})
	mux.HandleFunc("GET /v1/databases/{id}", func(w http.ResponseWriter, r *http.Request) {
		notionJSON(w, 404, map[string]string{"code": "object_not_found"})
	})
	mux.HandleFunc("POST /v1/data_sources/{id}/query", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+blindToken {
			notionJSON(w, 404, map[string]string{"code": "object_not_found"})
			return
		}
		notionJSON(w, 200, map[string]any{"results": []any{}, "has_more": false})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func mustHave(t *testing.T, what string, w *httptest.ResponseRecorder, code int, has []string, lacks ...string) {
	t.Helper()
	body := w.Body.String()
	if w.Code != code {
		t.Fatalf("%s: code %d, want %d: %s", what, w.Code, code, body)
	}
	for _, s := range has {
		if !strings.Contains(body, s) {
			t.Errorf("%s: missing %q", what, s)
		}
	}
	for _, s := range lacks {
		if strings.Contains(body, s) {
			t.Errorf("%s: must not contain %q", what, s)
		}
	}
}

func TestNotionSettingsFlow(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@example.com")
	connected := "Đã kết nối với Acme &lt;i&gt;"

	mustHave(t, "settings page", u.get("/keys"), http.StatusOK,
		[]string{"<title>Cài đặt", "Khoá API", `name="token"`, `type="password"`, `autocomplete="off"`, "/settings/notion"},
		"Đã kết nối với")
	mustHave(t, "bad token", u.form("/settings/notion", url.Values{"token": {"nope-123"}}), http.StatusBadRequest,
		[]string{"Notion không chấp nhận mã này"}, "nope-123")

	mustHave(t, "connect", u.form("/settings/notion", url.Values{"token": {goodToken}}), http.StatusOK,
		[]string{connected, "Ngắt kết nối", `name="token"`}, goodToken, "<i>")
	mustHave(t, "settings connected", u.get("/keys"), http.StatusOK, []string{connected}, goodToken)

	p := u.create("Board")
	mustHave(t, "add source", u.form("/a/"+p.ID+"/data-sources", url.Values{"name": {"tasks"}, "notion": {dsID}}), http.StatusOK, nil)
	mustHave(t, "replace", u.form("/settings/notion", url.Values{"token": {blindToken}}), http.StatusOK,
		[]string{connected, "tasks (Tasks &lt;b&gt;)"}, blindToken, "<b>")

	mustHave(t, "disconnect", u.form("/settings/notion/delete", url.Values{}), http.StatusOK,
		[]string{`name="token"`}, "Connected to", "Disconnect")
	mustHave(t, "settings after disconnect", u.get("/keys"), http.StatusOK, nil, "Đã kết nối với")
	if w := u.do(http.MethodPost, "/settings/notion", strings.NewReader("token="+goodToken), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Fatalf("connect without CSRF = %d", w.Code)
	}
}

func TestDataSourcesDialog(t *testing.T) {
	e := newTestEnv(t)
	owner, editor, stranger := e.login(t, "owner@example.com"), e.login(t, "ed@example.com"), e.login(t, "s@example.com")
	viewer := e.login(t, "viewer@example.com")
	p := owner.create("Board")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "ed@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/a/" + p.ID + "/data-sources"
	add := url.Values{"name": {"tasks"}, "notion": {dsID}, "properties": {"Name\r\n\r\nPoints"}}

	mustHave(t, "owner not connected", owner.get(base), http.StatusOK,
		[]string{"Hãy kết nối Notion trong Cài đặt trước", `href="/keys"`}, `name="notion"`)
	mustHave(t, "add not connected", owner.form(base, add), http.StatusConflict, []string{"hãy kết nối Notion trong Cài đặt trước"})

	mustHave(t, "connect", owner.form("/settings/notion", url.Values{"token": {goodToken}}), http.StatusOK, nil)
	mustHave(t, "owner dialog", owner.get(base), http.StatusOK, []string{`name="name"`, `name="notion"`, `name="properties"`})
	mustHave(t, "add", owner.form(base, add), http.StatusOK,
		[]string{"tasks", "Tasks &lt;b&gt;", base + "/delete", `name="notion"`}, "<b>")
	mustHave(t, "bad name", owner.form(base, url.Values{"name": {"Bad Name"}, "notion": {dsID}}), http.StatusBadRequest,
		[]string{"tên nguồn"})
	mustHave(t, "duplicate", owner.form(base, add), http.StatusBadRequest, []string{"đã có nguồn tên"})

	mustHave(t, "editor dialog", editor.get(base), http.StatusOK,
		[]string{"tasks", "Tasks &lt;b&gt;"}, `name="notion"`, base+"/delete", "Connect Notion")
	mustHave(t, "editor add", editor.form(base, url.Values{"name": {"x"}, "notion": {dsID}}), http.StatusForbidden, nil)
	mustHave(t, "editor remove", editor.form(base+"/delete", url.Values{"name": {"tasks"}}), http.StatusForbidden, nil)
	mustHave(t, "viewer add", viewer.form(base, url.Values{"name": {"x"}, "notion": {dsID}}), http.StatusForbidden, nil)
	mustHave(t, "stranger dialog", stranger.get(base), http.StatusNotFound, nil)

	mustHave(t, "owner view menu", owner.get("/a/"+p.ID), http.StatusOK, []string{`hx-get="` + base + `"`, "Nguồn dữ liệu"})
	mustHave(t, "editor view menu", editor.get("/a/"+p.ID), http.StatusOK, nil, `hx-get="`+base+`"`)

	mustHave(t, "remove", owner.form(base+"/delete", url.Values{"name": {"tasks"}}), http.StatusOK, nil, "Tasks &lt;b&gt;")
	mustHave(t, "remove again", owner.form(base+"/delete", url.Values{"name": {"tasks"}}), http.StatusNotFound, nil)
}

func TestShareDialogDataNote(t *testing.T) {
	const note = "Dữ liệu Notion không hiện qua liên kết công khai"
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Board")

	mustHave(t, "no sources", owner.get("/a/"+p.ID+"/share"), http.StatusOK, nil, note)
	mustHave(t, "connect", owner.form("/settings/notion", url.Values{"token": {goodToken}}), http.StatusOK, nil)
	mustHave(t, "add", owner.form("/a/"+p.ID+"/data-sources", url.Values{"name": {"tasks"}, "notion": {dsID}}), http.StatusOK, nil)
	mustHave(t, "with source", owner.get("/a/"+p.ID+"/share"), http.StatusOK, []string{note})
	if err := e.ps.Delete(context.Background(), owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	mustHave(t, "trashed page", owner.get("/a/"+p.ID+"/share"), http.StatusOK, nil, note)
}

func TestSettingsShowsUnreadableToken(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@example.com")
	mustHave(t, "connect", u.form("/settings/notion", url.Values{"token": {goodToken}}), http.StatusOK, nil)
	// Sealed for another user, so the stored row no longer opens for this one.
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := sealer.Seal(u.user.ID+1, []byte(goodToken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE notion_connections SET token_enc = ? WHERE user_id = ?`, enc, u.user.ID); err != nil {
		t.Fatal(err)
	}
	mustHave(t, "settings", u.get("/keys"), http.StatusOK,
		[]string{"Hãy kết nối lại Notion: không đọc được mã đã lưu nữa"}, goodToken)
}

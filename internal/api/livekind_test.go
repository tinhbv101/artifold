package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

// testKinds adds the sheet, the design and a fake fourth live kind beside the board.
var testKinds = []live.Kind{live.Board, sheet.Kind, design.Kind, dashboard.Kind, {Name: "note", Marker: "_rt/note@1.js", Label: "Ghi chú"}}

// liveAccess names users generically; the API tests never show names.
type liveAccess struct{ *pages.Service }

func (liveAccess) UserName(context.Context, int64) (string, error) { return "user", nil }

// Any live kind, not just boards, gets no thumbnail before its live render.
func TestLiveKindHasNoThumb(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	p := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Ghi"}, "files",
		map[string]string{"index.html": `<script src="_rt/note@1.js"></script>`}), http.StatusCreated)
	if p.ThumbURL != nil {
		t.Fatalf("note thumb = %v", *p.ThumbURL)
	}
}

// A design page is live: no thumbnail before its live render, and no export_url.
func TestDesignPageJSON(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	p := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Mẫu"}, "files",
		map[string]string{"index.html": `<script src="_rt/design@1.js"></script>`}), http.StatusCreated)
	if p.ThumbURL != nil || p.ExportURL != nil {
		t.Fatalf("design thumb = %v, export = %v", p.ThumbURL, p.ExportURL)
	}
	if p.Kind != "design" {
		t.Fatalf("design kind = %q", p.Kind)
	}
	if plain := alice.createPage("Báo cáo"); plain.Kind != "" {
		t.Fatalf("plain kind = %q", plain.Kind)
	}
}

// Only sheets get an export_url, and it works with the bearer token alone.
func TestSheetExportURL(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	sh := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"title": "Chi phí"}, "files",
		map[string]string{"index.html": `<script src="_rt/sheet@1.js"></script>`}), http.StatusCreated)
	plain := alice.createPage("Báo cáo")
	if plain.ExportURL != nil {
		t.Errorf("plain page export_url = %q", *plain.ExportURL)
	}
	want := testCfg.AppOrigin + "/api/v1/pages/" + sh.ID + "/export.xlsx"
	if sh.ExportURL == nil || *sh.ExportURL != want {
		t.Fatalf("export_url = %v, want %s", sh.ExportURL, want)
	}
	got := decode[pageBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+sh.ID, nil), http.StatusOK)
	if got.ExportURL == nil || *got.ExportURL != want {
		t.Errorf("detail export_url = %v", got.ExportURL)
	}
	path := strings.TrimPrefix(want, testCfg.AppOrigin)
	w := alice.do(http.MethodGet, path, nil)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "PK") || !strings.Contains(w.Header().Get("Content-Disposition"), "filename*=") {
		t.Fatalf("export: %d %q", w.Code, w.Header())
	}
	decode[errBody](t, bob.do(http.MethodGet, path, nil), http.StatusNotFound)
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+plain.ID+"/export.xlsx", nil), http.StatusNotFound)
	decode[errBody](t, client{e: e}.do(http.MethodGet, path, nil), http.StatusUnauthorized)

	decode[pageBody](t, alice.do(http.MethodDelete, "/api/v1/pages/"+sh.ID, nil), http.StatusNoContent)
	if got := decode[pageBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+sh.ID, nil), http.StatusOK); got.ExportURL != nil {
		t.Errorf("trashed export_url = %q", *got.ExportURL)
	}
	decode[errBody](t, alice.do(http.MethodGet, path, nil), http.StatusNotFound)
}

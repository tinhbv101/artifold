package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestNewPageShowsTemplates(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	body := u.get("/new").Body.String()
	for _, want := range []string{"Trang trống", `action="/pages/template"`, `value="retro"`, "Họp nhìn lại", "Ngân sách", "Ứng dụng 3 màn hình", "<svg", "<rect"} {
		if !strings.Contains(body, want) {
			t.Errorf("new page lacks %q", want)
		}
	}
	if n := strings.Count(body, `name="template"`); n != len(templates.List()) {
		t.Errorf("template forms = %d", n)
	}
}

func TestCreateFromTemplate(t *testing.T) {
	e := newTestEnv(t)
	u := e.login(t, "owner@x.com")
	ctx := context.Background()
	tests := []struct {
		name, tpl, title, wantTitle, wantKind, seed string
	}{
		{"board", "retro", "", "Họp nhìn lại", "board", "board.json"},
		{"sheet with title", "ngan-sach", "Ngân sách quý 1", "Ngân sách quý 1", "sheet", "sheet.json"},
		{"design", "slide-5-trang", "", "Bài trình bày 5 trang", "design", "design.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := u.form("/pages/template", url.Values{"template": {tt.tpl}, "title": {tt.title}})
			loc := w.Header().Get("Location")
			if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/a/") {
				t.Fatalf("got %d %q %s", w.Code, loc, w.Body)
			}
			p, err := e.ps.Get(ctx, u.user, strings.TrimPrefix(loc, "/a/"))
			if err != nil {
				t.Fatal(err)
			}
			if p.Title != tt.wantTitle || p.LiveKind != tt.wantKind || p.CurrentVersion != 1 {
				t.Fatalf("page = %q %q v%d", p.Title, p.LiveKind, p.CurrentVersion)
			}
			files, err := e.ps.ReadFiles(ctx, u.user, p.ID, 1)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(files, func(f pages.File) bool { return f.Path == tt.seed && len(f.Data) > 0 }) {
				t.Fatalf("no %s in version 1", tt.seed)
			}
		})
	}
	if w := u.form("/pages/template", url.Values{"template": {"khong-co"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown template = %d", w.Code)
	}
	if w := u.form("/pages/template", url.Values{}); w.Code != http.StatusBadRequest {
		t.Fatalf("no template = %d", w.Code)
	}
}

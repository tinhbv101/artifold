package api

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestCreatePageFromTemplate(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	p := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"template": "so-do-er"}, "files", nil), http.StatusCreated)
	if p.Title != "Sơ đồ ER mẫu" || p.Version != 1 || p.Kind != "board" {
		t.Fatalf("page = %+v", p)
	}
	files, err := e.ps.ReadFiles(context.Background(), auth.User{ID: alice.id}, p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(files, func(f pages.File) bool { return f.Path == "board.json" }) {
		t.Fatalf("files = %v", files)
	}
	named := decode[pageBody](t, alice.upload("/api/v1/pages", map[string]string{"template": "theo-doi-cong-viec", "title": "Việc tuần này"}, "files", nil), http.StatusCreated)
	if named.Title != "Việc tuần này" || named.Kind != "sheet" {
		t.Fatalf("named = %+v", named)
	}
	for name, files := range map[string]map[string]string{"khong-co": nil, "retro": {"index.html": "<p>x</p>"}} {
		w := alice.upload("/api/v1/pages", map[string]string{"template": name}, "files", files)
		if w.Code != http.StatusBadRequest {
			t.Errorf("template %q: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestListTemplates(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	body := decode[struct {
		Templates []struct{ Name, Title, Description, Kind string }
	}](t, alice.do(http.MethodGet, "/api/v1/templates", nil), http.StatusOK)
	if len(body.Templates) != len(templates.List()) || body.Templates[0].Name != "retro" || body.Templates[0].Kind != "board" || body.Templates[0].Description == "" {
		t.Fatalf("templates = %+v", body.Templates)
	}
}

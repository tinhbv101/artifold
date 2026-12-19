package api

import (
	"net/http"
	"strconv"
	"testing"
)

type siteBody struct {
	ID        int64  `json:"id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Theme     string `json:"theme"`
	Accent    string `json:"accent"`
	Home      string `json:"home"`
	Published bool   `json:"published"`
	URL       string `json:"url"`
	Nav       []struct {
		PageID   string `json:"page_id"`
		Title    string `json:"title"`
		Label    string `json:"label"`
		Children []struct {
			PageID string `json:"page_id"`
		} `json:"children"`
	} `json:"nav"`
}

func TestSitesAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	a, b := alice.createPage("Giới thiệu"), alice.createPage("Quy trình")
	theirs := bob.createPage("Của Bob")

	decode[errBody](t, alice.do(http.MethodPost, "/api/v1/sites", map[string]any{"slug": "x", "title": "T"}), http.StatusBadRequest)
	s := decode[siteBody](t, alice.do(http.MethodPost, "/api/v1/sites", map[string]any{
		"slug": "so-tay", "title": "Sổ tay", "accent": "green", "published": true,
		"nav": []map[string]any{{"page_id": a.ID, "label": "Bắt đầu", "children": []map[string]any{{"page_id": b.ID}}}},
	}), http.StatusCreated)
	if s.ID == 0 || !s.Published || s.Accent != "green" || s.Home != a.ID || s.URL != "http://localhost:8080/s/so-tay/" ||
		len(s.Nav) != 1 || s.Nav[0].Label != "Bắt đầu" || s.Nav[0].Title != "Giới thiệu" || len(s.Nav[0].Children) != 1 {
		t.Fatalf("created = %+v", s)
	}
	path := "/api/v1/sites/" + strconv.FormatInt(s.ID, 10)
	decode[errBody](t, bob.do(http.MethodGet, path, nil), http.StatusNotFound)
	decode[errBody](t, bob.do(http.MethodPatch, path, map[string]any{"title": "x"}), http.StatusNotFound)
	decode[errBody](t, bob.do(http.MethodDelete, path, nil), http.StatusNotFound)
	decode[errBody](t, alice.do(http.MethodPatch, path, map[string]any{"nav": []map[string]any{{"page_id": theirs.ID}}}), http.StatusBadRequest)

	got := decode[siteBody](t, alice.do(http.MethodPatch, path, map[string]any{"published": false, "theme": "dark"}), http.StatusOK)
	if got.Published || got.Theme != "dark" || len(got.Nav) != 1 {
		t.Fatalf("patched = %+v", got)
	}
	list := decode[struct{ Sites []siteBody }](t, alice.do(http.MethodGet, "/api/v1/sites", nil), http.StatusOK).Sites
	if len(list) != 1 || list[0].ID != s.ID {
		t.Fatalf("list = %+v", list)
	}
	if l := decode[struct{ Sites []siteBody }](t, bob.do(http.MethodGet, "/api/v1/sites", nil), http.StatusOK).Sites; len(l) != 0 {
		t.Errorf("bob sees %+v", l)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, path, nil), http.StatusNoContent)
	decode[errBody](t, alice.do(http.MethodGet, path, nil), http.StatusNotFound)
}

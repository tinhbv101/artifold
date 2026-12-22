package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestAPIDocsPageIsPublicAndRendersTheSpec(t *testing.T) {
	e := newTestEnv(t)
	anon := client{t: t, srv: e.srv}
	w := anon.get("/docs/api")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{
		`id="tag-Pages"`,
		"/api/v1/pages/{id}/comments",
		"curl -X POST https://artifold.example/api/v1/pages/ID/comments",
		`-H &#34;Authorization: Bearer $ARTIFOLD_TOKEN&#34;`,
		`-d &#39;{&#34;body&#34;:&#34;Đã xem, ổn rồi.&#34;}&#39;`,
		"-F &#34;files=@index.html&#34;",
		`id="schema-Page"`,
		`href="#schema-Page"`,
		"Chỉ đọc",
		`href="/api/v1/openapi.json"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("docs page lacks %q", want)
		}
	}
	if strings.Contains(body, "localhost:8080/api") {
		t.Error("examples use the real host instead of the placeholder")
	}
	if strings.Index(body, `id="tag-Auth"`) > strings.Index(body, `id="tag-Pages"`) {
		t.Error("tags are not in spec order")
	}
}

func TestAPIDocsFollowTheMembersLanguage(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	if err := e.store.SetLang(t.Context(), owner.user.ID, "en"); err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/docs/api").Body.String(); !strings.Contains(body, `lang="en"`) || strings.Contains(body, "Xác thực") {
		t.Error("an English member gets Vietnamese API docs")
	}
}

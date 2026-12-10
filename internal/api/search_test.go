package api

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestListSnippet(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	hit, plain := alice.createPage("Notes"), alice.createPage("Đi khám guide")
	if err := e.ps.SearchIndex().Put(context.Background(), hit.ID, "Notes", "before <b> the khám buồng after"); err != nil {
		t.Fatal(err)
	}
	w := alice.do(http.MethodGet, "/api/v1/pages?q=kh%C3%A1m", nil)
	if w.Code != http.StatusOK || strings.ContainsAny(w.Body.String(), "\x02\x03") {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	type item struct {
		ID           string
		Snippet      *string `json:"snippet"`
		SnippetMatch []int   `json:"snippet_match"`
	}
	got := decode[struct{ Pages []item }](t, w, http.StatusOK).Pages
	if len(got) != 2 || got[0].ID != plain.ID || got[1].ID != hit.ID {
		t.Fatalf("pages = %+v", got)
	}
	if got[0].Snippet != nil || got[0].SnippetMatch != nil {
		t.Errorf("title-only hit has snippet fields: %s", w.Body.String())
	}
	s, m := got[1].Snippet, got[1].SnippetMatch
	if s == nil || *s != "before <b> the khám buồng after" || !reflect.DeepEqual(m, []int{15, 20}) || (*s)[m[0]:m[1]] != "khám" {
		t.Errorf("snippet = %v %v", s, m)
	}
	if list := alice.do(http.MethodGet, "/api/v1/pages", nil).Body.String(); strings.Contains(list, "snippet") {
		t.Errorf("plain list has snippet fields: %s", list)
	}
}

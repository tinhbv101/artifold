package api

import (
	"context"
	"encoding/json"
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

func TestPageListHasFileAndCommentMatchesOnlyWithAQuery(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	id := alice.createPage("Kế hoạch").ID
	u, err := e.store.UserByID(ctx, alice.id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.AddComment(ctx, u, id, "hỏi về zebra"); err != nil {
		t.Fatal(err)
	}
	type body struct {
		Pages   []pageBody       `json:"pages"`
		Matches []map[string]any `json:"matches"`
	}
	get := func(c client, q string) (body, bool) {
		t.Helper()
		raw := decode[map[string]json.RawMessage](t, c.do(http.MethodGet, "/api/v1/pages?"+q, nil), http.StatusOK)
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var out body
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		_, has := raw["matches"]
		return out, has
	}
	got, _ := get(alice, "tab=mine&q=zebra")
	if len(got.Matches) != 1 || len(got.Pages) != 0 {
		t.Fatalf("list = %+v", got)
	}
	m := got.Matches[0]
	if m["kind"] != "comment" || m["page_id"] != id || m["page_title"] != "Kế hoạch" || m["snippet"] != "hỏi về zebra" || !strings.HasSuffix(m["url"].(string), "/a/"+id+"#comments") || !strings.HasPrefix(m["url"].(string), "http") {
		t.Errorf("match = %+v", m)
	}
	for _, q := range []string{"tab=mine", "tab=mine&q=giraffe", "tab=trash&q=zebra"} {
		if _, has := get(alice, q); has {
			t.Errorf("%s has the matches field", q)
		}
	}
	if _, has := get(bob, "tab=all&q=zebra"); has {
		t.Error("a stranger gets matches")
	}
}

package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestListSnippetMarked(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Notes")
	body := `see <script>alert(1)</script> & the zebra plan`
	if err := e.ps.SearchIndex().Put(context.Background(), p.ID, "Notes", body); err != nil {
		t.Fatal(err)
	}
	for _, hdr := range [][]string{nil, {"HX-Request", "true"}} {
		w := owner.get("/?tab=mine&q=zebra", hdr...)
		got := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(got, "/a/"+p.ID) {
			t.Fatalf("code %d, page missing", w.Code)
		}
		if !strings.Contains(got, "see &lt;script&gt;alert(1)&lt;/script&gt; &amp; the <mark>zebra</mark> plan") {
			t.Errorf("escaped, marked snippet missing in %q", got)
		}
		if strings.Contains(got, "<script>alert") {
			t.Error("raw script from snippet reached the page")
		}
	}
	if got := owner.get("/?tab=mine").Body.String(); strings.Contains(got, "<mark>") {
		t.Error("plain list shows a snippet")
	}
}

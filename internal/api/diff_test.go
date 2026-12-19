package api

import (
	"net/http"
	"testing"

	"teampages/internal/pagediff"
)

func TestPageDiff(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	p := alice.createPage("Diff")
	decode[pageBody](t, alice.upload("/api/v1/pages/"+p.ID+"/versions", map[string]string{"base_version": "1"}, "files",
		map[string]string{"index.html": "<h1>chào</h1>"}), http.StatusOK)

	got := decode[pagediff.Result](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/diff?from=1&to=current", nil), http.StatusOK)
	if got.Kind != "plain" || got.To != "2" || len(got.Files) != 1 || got.Files[0].Path != "index.html" || len(got.Files[0].Hunks) != 1 {
		t.Fatalf("diff = %+v", got)
	}
	decode[errBody](t, bob.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/diff?from=1&to=2", nil), http.StatusNotFound)
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID+"/diff?from=x&to=2", nil), http.StatusBadRequest)
	if w := (client{e: e}).do(http.MethodGet, "/api/v1/pages/"+p.ID+"/diff?from=1&to=2", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", w.Code)
	}
}

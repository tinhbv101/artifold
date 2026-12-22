package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPageTreeAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	root, child := alice.createPage("Gốc"), alice.createPage("Con")
	base := "/api/v1/pages/" + child.ID

	decode[errBody](t, bob.do(http.MethodPut, base+"/parent", map[string]any{"parent_id": root.ID}), http.StatusNotFound)
	if r := alice.do(http.MethodPut, base+"/parent", map[string]any{"parent_id": root.ID}); r.Code != http.StatusNoContent {
		t.Fatalf("set parent = %d", r.Code)
	}
	type node struct {
		ID       string `json:"id"`
		ParentID string `json:"parent_id"`
		Depth    int    `json:"depth"`
	}
	tree := decode[struct {
		Nodes []node `json:"nodes"`
	}](t, alice.do(http.MethodGet, "/api/v1/tree", nil), http.StatusOK)
	if len(tree.Nodes) != 2 || tree.Nodes[1].ID != child.ID || tree.Nodes[1].ParentID != root.ID || tree.Nodes[1].Depth != 1 {
		t.Fatalf("tree = %+v", tree)
	}
	list := decode[struct {
		Pages []struct {
			ID string `json:"id"`
		} `json:"pages"`
	}](t, alice.do(http.MethodGet, "/api/v1/pages?tab=all&parent="+root.ID, nil), http.StatusOK)
	if len(list.Pages) != 1 || list.Pages[0].ID != child.ID {
		t.Fatalf("children = %+v", list)
	}

	if r := alice.do(http.MethodPut, "/api/v1/pages/"+root.ID+"/shares", map[string]any{"email": "bob@x.com", "role": "viewer"}); r.Code >= 300 {
		t.Fatalf("share = %d", r.Code)
	}
	grows := decode[struct {
		Error string `json:"error"`
		Users int    `json:"added_users"`
		Pages int    `json:"added_pages"`
		Hash  string `json:"confirm"`
	}](t, alice.do(http.MethodPut, base+"/inherit", map[string]any{"inherit": true}), http.StatusConflict)
	if grows.Users != 1 || grows.Pages != 1 || grows.Error == "" {
		t.Fatalf("unconfirmed inherit = %+v", grows)
	}
	decode[errBody](t, bob.do(http.MethodGet, base, nil), http.StatusNotFound)
	if r := alice.do(http.MethodPut, base+"/inherit", map[string]any{"inherit": true, "confirm": "1"}); r.Code != http.StatusConflict {
		t.Fatalf("guessed confirm = %d", r.Code)
	}
	if r := alice.do(http.MethodPut, base+"/inherit", map[string]any{"inherit": true, "confirm": grows.Hash}); r.Code != http.StatusNoContent {
		t.Fatalf("confirmed inherit = %d", r.Code)
	}
	crumbs := decode[struct {
		Ancestors []struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Hidden bool   `json:"hidden"`
		} `json:"ancestors"`
	}](t, bob.do(http.MethodGet, base+"/breadcrumb", nil), http.StatusOK)
	if len(crumbs.Ancestors) != 1 || crumbs.Ancestors[0].ID != root.ID {
		t.Fatalf("breadcrumb = %+v", crumbs)
	}
	decode[errBody](t, alice.do(http.MethodPut, "/api/v1/pages/"+root.ID+"/parent", map[string]any{"parent_id": child.ID}), http.StatusBadRequest)
	decode[errBody](t, alice.do(http.MethodPut, base+"/parent", map[string]any{"position": 0}), http.StatusBadRequest)
}

func TestRestoreAndWorkspaceAskOverTheAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	parent, child := alice.createPage("Cha"), alice.createPage("Con")
	type grown struct {
		Users int    `json:"added_users"`
		Hash  string `json:"confirm"`
	}
	for _, w := range []*httptest.ResponseRecorder{
		alice.do(http.MethodPut, "/api/v1/pages/"+child.ID+"/parent", map[string]any{"parent_id": parent.ID}),
		alice.do(http.MethodPut, "/api/v1/pages/"+child.ID+"/inherit", map[string]any{"inherit": true}),
		alice.do(http.MethodPut, "/api/v1/pages/"+parent.ID+"/shares", map[string]any{"email": "bob@x.com", "role": "viewer"}),
		alice.do(http.MethodDelete, "/api/v1/pages/"+parent.ID, nil),
	} {
		if w.Code >= 300 {
			t.Fatalf("setup = %d %s", w.Code, w.Body)
		}
	}
	decode[errBody](t, bob.do(http.MethodGet, "/api/v1/pages/"+child.ID, nil), http.StatusNotFound)
	g := decode[grown](t, alice.do(http.MethodPost, "/api/v1/pages/"+parent.ID+"/restore", nil), http.StatusConflict)
	if g.Users != 1 || g.Hash == "" {
		t.Fatalf("restore = %+v", g)
	}
	if w := alice.do(http.MethodPost, "/api/v1/pages/"+parent.ID+"/restore", map[string]string{"confirm": g.Hash}); w.Code != http.StatusOK {
		t.Fatalf("confirmed restore = %d %s", w.Code, w.Body)
	}
	if w := bob.do(http.MethodGet, "/api/v1/pages/"+child.ID, nil); w.Code != http.StatusOK {
		t.Fatalf("after restore = %d", w.Code)
	}
}

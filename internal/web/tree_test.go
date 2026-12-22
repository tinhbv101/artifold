package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func (c client) fetchForm(path string, v url.Values) *http.Response {
	c.t.Helper()
	v.Set("csrf", auth.CSRFToken(testCfg.SigningKey, c.sess))
	return c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", false, "X-Requested-With", "fetch").Result()
}

func TestPageTreeWeb(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, other := e.login(t, "owner@x.com"), e.login(t, "other@x.com")
	root, child := owner.create("Sổ tay"), owner.create("Quy trình")

	if r := owner.fetchForm("/a/"+child.ID+"/parent", url.Values{"parent": {root.ID}}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("set parent = %d", r.StatusCode)
	}
	view := owner.get("/a/" + child.ID).Body.String()
	for _, want := range []string{`aria-label="Đường dẫn trang"`, `href="/a/` + root.ID + `"`, "Sổ tay", "Trang con mới", "Di chuyển", `data-tree-panel`} {
		if !strings.Contains(view, want) {
			t.Errorf("view misses %q", want)
		}
	}
	tree := owner.get("/tree?current=" + child.ID).Body.String()
	for _, want := range []string{`role="tree"`, `role="treeitem"`, `aria-level="2"`, `aria-current="page"`, "Quy trình", `aria-expanded="true"`} {
		if !strings.Contains(tree, want) {
			t.Errorf("tree misses %q: %s", want, tree)
		}
	}
	if list := owner.get("/?tab=all").Body.String(); !strings.Contains(list, "data-tree-panel") {
		t.Error("list has no tree panel")
	}
	move := owner.get("/a/" + root.ID + "/move").Body.String()
	if !strings.Contains(move, "Kế thừa quyền từ trang cha") || strings.Contains(move, `value="`+child.ID+`"`) {
		t.Errorf("move dialog offers the page's own subpage or lacks the inherit switch: %s", move)
	}
	if w := owner.get("/a/" + child.ID + "/move"); !strings.Contains(w.Body.String(), `value="`+root.ID+`" selected`) {
		t.Errorf("move dialog does not preselect the parent: %s", w.Body)
	}
	if w := other.get("/a/" + child.ID + "/move"); w.Code != http.StatusNotFound {
		t.Errorf("stranger move dialog = %d", w.Code)
	}

	if err := e.ps.SetShare(ctx, owner.user, root.ID, other.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	r := owner.fetchForm("/a/"+child.ID+"/inherit", url.Values{"on": {"1"}})
	var grows struct {
		Users int    `json:"added_users"`
		Pages int    `json:"added_pages"`
		Error string `json:"error"`
		Hash  string `json:"confirm"`
	}
	if r.StatusCode != http.StatusConflict || json.NewDecoder(r.Body).Decode(&grows) != nil || grows.Users != 1 || grows.Pages != 1 {
		t.Fatalf("unconfirmed inherit = %d %+v", r.StatusCode, grows)
	}
	if w := other.get("/a/" + child.ID); w.Code != http.StatusNotFound {
		t.Fatalf("other opens child before confirm: %d", w.Code)
	}
	if r := owner.fetchForm("/a/"+child.ID+"/inherit", url.Values{"on": {"1"}, "confirm": {"1"}}); r.StatusCode != http.StatusConflict {
		t.Fatalf("guessed confirm = %d", r.StatusCode)
	}
	if r := owner.fetchForm("/a/"+child.ID+"/inherit", url.Values{"on": {"1"}, "confirm": {grows.Hash}}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("confirmed inherit = %d", r.StatusCode)
	}
	if w := other.get("/a/" + child.ID); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Di chuyển") {
		t.Fatalf("other view = %d (and must not get the move action)", w.Code)
	}
	if r := other.fetchForm("/a/"+child.ID+"/parent", url.Values{"parent": {""}}); r.StatusCode != http.StatusForbidden {
		t.Errorf("viewer reparent = %d", r.StatusCode)
	}

	newPage := owner.get("/new?parent=" + root.ID).Body.String()
	if !strings.Contains(newPage, `name="parent" value="`+root.ID+`"`) {
		t.Fatalf("new page form has no parent field")
	}
	w := owner.form("/pages/template", url.Values{"template": {templates.List()[0].Name}, "parent": {root.ID}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create child: %d %s", w.Code, w.Body)
	}
	made, err := e.ps.Get(ctx, owner.user, strings.TrimPrefix(w.Header().Get("Location"), "/a/"))
	if err != nil || made.ParentID != root.ID {
		t.Fatalf("new child parent = %q, %v", made.ParentID, err)
	}

	body, ct := multipartBody(t, map[string]string{"title": "Tải lên", "parent": root.ID}, map[string]string{"index.html": "<p>x</p>"})
	up := owner.do(http.MethodPost, "/pages", body, ct, true)
	uploaded, err := e.ps.Get(ctx, owner.user, strings.TrimPrefix(up.Header().Get("Location"), "/a/"))
	if err != nil || uploaded.ParentID != root.ID {
		t.Fatalf("uploaded child parent = %q, %v (%d %s)", uploaded.ParentID, err, up.Code, up.Body)
	}
	order := owner.get("/a/" + uploaded.ID + "/move").Body.String()
	if !strings.Contains(order, `name="position"`) || !strings.Contains(order, "Trước “Quy trình”") {
		t.Errorf("move dialog has no sibling order choice: %s", order)
	}
	if r := owner.fetchForm("/a/"+uploaded.ID+"/parent", url.Values{"parent": {root.ID}, "position": {"0"}}); r.StatusCode != http.StatusNoContent {
		t.Fatalf("reorder = %d", r.StatusCode)
	}
	kids, err := e.ps.List(ctx, owner.user, pages.ListFilter{Tab: pages.TabAll, Parent: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kids {
		if k.ID == uploaded.ID && k.Position != 0 {
			t.Errorf("uploaded child position = %d, want 0", k.Position)
		}
	}

	if err := e.ps.InviteGuest(ctx, owner.user, child.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	gv := g.get("/a/" + child.ID)
	if gv.Code != http.StatusOK {
		t.Fatalf("guest view = %d", gv.Code)
	}
	if body := gv.Body.String(); strings.Contains(body, root.ID) || strings.Contains(body, "Sổ tay") || strings.Contains(body, "data-tree-panel") || strings.Contains(body, "Trang con mới") {
		t.Error("guest view leaks the parent or offers tree actions")
	}
	if w := g.get("/tree?current=" + child.ID); w.Code != http.StatusNotFound {
		t.Errorf("guest tree = %d", w.Code)
	}
	if r := g.fetchForm("/a/"+child.ID+"/parent", url.Values{"parent": {""}}); r.StatusCode != http.StatusNotFound {
		t.Errorf("guest reparent = %d", r.StatusCode)
	}
}

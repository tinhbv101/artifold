package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestListFiltersAndViews(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, other := e.login(t, "owner@x.com"), e.login(t, "other@x.com")
	tagged, plain := owner.create("Tagged plan"), owner.create("Plain memo")
	if _, err := e.ps.SetTags(ctx, owner.user, tagged.ID, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	f, err := e.ps.CreateFolder(ctx, owner.user, "Dự án", 0)
	if err != nil {
		t.Fatal(err)
	}

	body := owner.get("/?tab=all&tag=ops").Body.String()
	if !strings.Contains(body, "/a/"+tagged.ID) || strings.Contains(body, "/a/"+plain.ID) {
		t.Errorf("tag filter rows wrong")
	}
	for _, want := range []string{`name="tag"`, `<option value="ops" selected>`, `name="kind"`, `name="folder"`, "Dự án", `name="updated_from"`, `name="owner"`} {
		if !strings.Contains(body, want) {
			t.Errorf("filter bar lacks %q", want)
		}
	}
	if w := owner.get("/?kind=video"); w.Code != http.StatusBadRequest {
		t.Errorf("bad kind = %d", w.Code)
	}

	w := owner.form("/views", url.Values{"name": {"Việc ops"}, "query": {"tab=all&tag=ops"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/?tab=all&tag=ops" {
		t.Fatalf("save view = %d %q", w.Code, w.Header().Get("Location"))
	}
	vs, err := e.ps.Views(ctx, owner.user)
	if err != nil || len(vs) != 1 {
		t.Fatalf("views = %+v, %v", vs, err)
	}
	if body := owner.get("/").Body.String(); !strings.Contains(body, `href="/?tab=all&amp;tag=ops"`) || !strings.Contains(body, "Việc ops") {
		t.Error("saved view chip missing")
	}
	del := "/views/" + strconv.FormatInt(vs[0].ID, 10) + "/delete"
	if w := other.form(del, url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("other delete view = %d", w.Code)
	}
	if w := owner.form(del, url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("delete view = %d", w.Code)
	}

	if w := other.form("/folders", url.Values{"name": {"Của khác"}}); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/?folder=") {
		t.Errorf("create folder = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := other.form("/folders/"+strconv.FormatInt(f.ID, 10)+"/delete", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("non-creator folder delete = %d", w.Code)
	}
	fpath := "/folders/" + strconv.FormatInt(f.ID, 10)
	if w := other.form(fpath+"/rename", url.Values{"name": {"Tên lạ"}}); w.Code != http.StatusForbidden {
		t.Errorf("non-creator folder rename = %d", w.Code)
	}
	if body := owner.get("/?folder=" + strconv.FormatInt(f.ID, 10)).Body.String(); !strings.Contains(body, `action="`+fpath+`/rename"`) {
		t.Error("no rename form for the folder's creator")
	}
	if w := owner.form(fpath+"/rename", url.Values{"name": {"Tên mới"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/?folder="+strconv.FormatInt(f.ID, 10) {
		t.Errorf("folder rename = %d %q", w.Code, w.Header().Get("Location"))
	}
	admin := e.login(t, "admin@example.com")
	if w := admin.form(fpath+"/rename", url.Values{"name": {"Admin đổi"}}); w.Code != http.StatusSeeOther {
		t.Errorf("admin folder rename = %d", w.Code)
	}
	if w := admin.form(fpath+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("admin folder delete = %d", w.Code)
	}
}

func TestPageTagsAndFolderForms(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor, viewer := e.login(t, "owner@x.com"), e.login(t, "ed@x.com"), e.login(t, "v@x.com")
	p := owner.create("Plan")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, "ed@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner.user, p.ID, "v@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	f, err := e.ps.CreateFolder(ctx, owner.user, "Kho", 0)
	if err != nil {
		t.Fatal(err)
	}
	if w := editor.form("/a/"+p.ID+"/tags", url.Values{"tags": {"Ops, q4 ,"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+p.ID {
		t.Fatalf("editor tags = %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := viewer.form("/a/"+p.ID+"/tags", url.Values{"tags": {"x"}}); w.Code != http.StatusForbidden {
		t.Errorf("viewer tags = %d", w.Code)
	}
	fid := strconv.FormatInt(f.ID, 10)
	if w := editor.form("/a/"+p.ID+"/folder", url.Values{"folder": {fid}}); w.Code != http.StatusForbidden {
		t.Errorf("editor move = %d", w.Code)
	}
	if w := owner.form("/a/"+p.ID+"/folder", url.Values{"folder": {fid}}); w.Code != http.StatusSeeOther {
		t.Errorf("owner move = %d", w.Code)
	}
	body := owner.get("/a/" + p.ID).Body.String()
	for _, want := range []string{`value="ops, q4"`, `<option value="` + fid + `" selected>`} {
		if !strings.Contains(body, want) {
			t.Errorf("view page lacks %q", want)
		}
	}
	if body := viewer.get("/a/" + p.ID).Body.String(); strings.Contains(body, `action="/a/`+p.ID+`/tags"`) || !strings.Contains(body, "#ops") {
		t.Error("viewer sees the tag form or misses the tags")
	}
}

func TestQuickSwitcher(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, other := e.login(t, "owner@x.com"), e.login(t, "other@x.com")
	a, b := owner.create("Alpha report"), owner.create("Beta report")
	secret := other.create("Secret report")
	owner.get("/a/" + a.ID)
	time.Sleep(2 * time.Millisecond)
	owner.get("/a/" + b.ID)
	quick := func(c client, q string) []quickItem {
		t.Helper()
		w := c.get("/quick?q=" + url.QueryEscape(q))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("quick %q = %d %v", q, w.Code, w.Header())
		}
		var out struct{ Pages []quickItem }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Pages
	}
	got := quick(owner, "")
	if len(got) != 2 || got[0].ID != b.ID || got[1].ID != a.ID || !got[0].Recent || got[0].URL != "/a/"+b.ID {
		t.Fatalf("recent = %+v", got)
	}
	c := owner.create("Report gamma")
	got = quick(owner, "report")
	if len(got) != 3 || got[0].ID != b.ID || got[1].ID != a.ID || got[2].ID != c.ID || got[2].Recent {
		t.Errorf("search = %+v", got)
	}
	for _, it := range quick(owner, "secret") {
		if it.ID == secret.ID {
			t.Error("quick switcher leaked a page the user cannot view")
		}
	}
	if err := e.ps.Delete(ctx, owner.user, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := quick(owner, ""); len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("recent after trash = %+v", got)
	}
}

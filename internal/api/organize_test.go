package api

import (
	"net/http"
	"reflect"
	"strconv"
	"testing"
	"time"
)

type orgPage struct {
	ID       string
	Tags     []string `json:"tags"`
	FolderID *int64   `json:"folder_id"`
}

type folderBody struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ParentID  *int64 `json:"parent_id"`
	CanManage bool   `json:"can_manage"`
}

func TestTagsAndFoldersAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	p := alice.createPage("Plan")
	other := alice.createPage("Other")

	got := decode[orgPage](t, alice.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil), http.StatusOK)
	if got.Tags == nil || len(got.Tags) != 0 || got.FolderID != nil {
		t.Fatalf("fresh page = %+v", got)
	}
	got = decode[orgPage](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/tags", map[string]any{"tags": []string{"Ops", "q4"}}), http.StatusOK)
	if !reflect.DeepEqual(got.Tags, []string{"ops", "q4"}) {
		t.Fatalf("tags = %v", got.Tags)
	}
	decode[errBody](t, bob.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/tags", map[string]any{"tags": []string{"x"}}), http.StatusNotFound)

	f := decode[folderBody](t, alice.do(http.MethodPost, "/api/v1/folders", map[string]any{"name": "Dự án"}), http.StatusCreated)
	child := decode[folderBody](t, bob.do(http.MethodPost, "/api/v1/folders", map[string]any{"name": "Con", "parent_id": f.ID}), http.StatusCreated)
	if child.ParentID == nil || *child.ParentID != f.ID || !child.CanManage {
		t.Fatalf("child = %+v", child)
	}
	list := decode[struct{ Folders []folderBody }](t, bob.do(http.MethodGet, "/api/v1/folders", nil), http.StatusOK).Folders
	if len(list) != 2 || list[0].ParentID != nil || list[0].CanManage || !list[1].CanManage {
		t.Fatalf("folders = %+v", list)
	}
	decode[errBody](t, bob.do(http.MethodPatch, "/api/v1/folders/"+strconv.FormatInt(f.ID, 10), map[string]any{"name": "x"}), http.StatusForbidden)
	decode[struct{}](t, alice.do(http.MethodPatch, "/api/v1/folders/"+strconv.FormatInt(f.ID, 10), map[string]any{"name": "Mới"}), http.StatusNoContent)

	got = decode[orgPage](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/folder", map[string]any{"folder_id": child.ID}), http.StatusOK)
	if got.FolderID == nil || *got.FolderID != child.ID {
		t.Fatalf("moved = %+v", got)
	}
	ids := func(path string) []string {
		var out []string
		for _, x := range decode[struct{ Pages []orgPage }](t, alice.do(http.MethodGet, path, nil), http.StatusOK).Pages {
			out = append(out, x.ID)
		}
		return out
	}
	if got := ids("/api/v1/pages?folder=" + strconv.FormatInt(f.ID, 10)); !reflect.DeepEqual(got, []string{p.ID}) {
		t.Errorf("folder filter = %v", got)
	}
	if got := ids("/api/v1/pages?tab=all&tag=ops"); !reflect.DeepEqual(got, []string{p.ID}) {
		t.Errorf("tag filter = %v", got)
	}
	if got := ids("/api/v1/pages?kind=plain&owner=alice@x.com"); len(got) != 2 {
		t.Errorf("kind+owner filter = %v", got)
	}
	decode[errBody](t, alice.do(http.MethodGet, "/api/v1/pages?kind=video", nil), http.StatusBadRequest)
	got = decode[orgPage](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/folder", map[string]any{"folder_id": nil}), http.StatusOK)
	if got.FolderID != nil {
		t.Errorf("unfiled = %+v", got)
	}

	tags := decode[struct {
		Tags []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		}
	}](t, bob.do(http.MethodGet, "/api/v1/tags", nil), http.StatusOK).Tags
	if len(tags) != 0 {
		t.Errorf("bob sees private tags: %+v", tags)
	}
	decode[struct{}](t, bob.do(http.MethodDelete, "/api/v1/folders/"+strconv.FormatInt(f.ID, 10), nil), http.StatusForbidden)
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/folders/"+strconv.FormatInt(f.ID, 10), nil), http.StatusNoContent)
	_ = other
}

func TestViewsAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	type view struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Query string `json:"query"`
	}
	v := decode[view](t, alice.do(http.MethodPost, "/api/v1/views", map[string]any{"name": "Bảng", "query": "tab=all&kind=board"}), http.StatusCreated)
	if v.Query != "kind=board&tab=all" {
		t.Fatalf("view = %+v", v)
	}
	decode[errBody](t, alice.do(http.MethodPost, "/api/v1/views", map[string]any{"name": "x", "query": "kind=video"}), http.StatusBadRequest)
	if got := decode[struct{ Views []view }](t, bob.do(http.MethodGet, "/api/v1/views", nil), http.StatusOK).Views; len(got) != 0 {
		t.Errorf("bob views = %+v", got)
	}
	decode[errBody](t, bob.do(http.MethodDelete, "/api/v1/views/"+strconv.FormatInt(v.ID, 10), nil), http.StatusNotFound)
	if got := decode[struct{ Views []view }](t, alice.do(http.MethodGet, "/api/v1/views", nil), http.StatusOK).Views; len(got) != 1 || got[0] != v {
		t.Errorf("alice views = %+v", got)
	}
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/views/"+strconv.FormatInt(v.ID, 10), nil), http.StatusNoContent)
}

func TestRecentAPI(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@x.com")
	a, b := alice.createPage("A"), alice.createPage("B")
	alice.do(http.MethodGet, "/api/v1/pages/"+a.ID, nil)
	time.Sleep(2 * time.Millisecond)
	alice.do(http.MethodGet, "/api/v1/pages/"+b.ID, nil)
	got := decode[struct{ Pages []orgPage }](t, alice.do(http.MethodGet, "/api/v1/pages/recent", nil), http.StatusOK).Pages
	if len(got) != 2 || got[0].ID != b.ID || got[1].ID != a.ID {
		t.Errorf("recent = %+v", got)
	}
}

func TestOwnersAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	alice.createPage("Private")
	got := decode[struct {
		Owners []struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		}
	}](t, bob.do(http.MethodGet, "/api/v1/owners", nil), http.StatusOK).Owners
	if got == nil || len(got) != 0 {
		t.Errorf("bob owners = %+v", got)
	}
	got = decode[struct {
		Owners []struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		}
	}](t, alice.do(http.MethodGet, "/api/v1/owners", nil), http.StatusOK).Owners
	if len(got) != 1 || got[0].Email != "alice@x.com" {
		t.Errorf("alice owners = %+v", got)
	}
}

package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestTeamTemplatesSaveListCreateDelete(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, viewer, other := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "other@x.com")
	p, err := e.ps.Create(ctx, owner.user, "Biên bản", []pages.File{{Path: "index.html", Data: []byte("<h1>Dự án {{tên}}</h1>")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(owner.get("/a/"+p.ID).Body.String(), `hx-get="/a/`+p.ID+`/save-template"`) {
		t.Error("editor has no Lưu làm mẫu")
	}
	if strings.Contains(viewer.get("/a/"+p.ID).Body.String(), "/save-template") {
		t.Error("viewer sees Lưu làm mẫu")
	}
	dlg := owner.get("/a/" + p.ID + "/save-template").Body.String()
	for _, want := range []string{`hx-post="/a/` + p.ID + `/save-template"`, `name="name"`, `value="Biên bản"`, `name="description"`, `name="workspace"`, "Cả đội"} {
		if !strings.Contains(dlg, want) {
			t.Errorf("dialog lacks %q", want)
		}
	}
	if w := viewer.form("/a/"+p.ID+"/save-template", url.Values{"name": {"X"}}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer save = %d", w.Code)
	}
	w := owner.form("/a/"+p.ID+"/save-template", url.Values{"name": {"Mẫu biên bản"}, "description": {"Cho họp tuần"}, "workspace": {"0"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Đã lưu mẫu") {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}

	gallery := other.get("/new").Body.String()
	for _, want := range []string{"Mẫu của nhóm", "Mẫu biên bản", "Cho họp tuần", `value="team-1"`, `name="ph" value="tên"`, `name="val"`} {
		if !strings.Contains(gallery, want) {
			t.Errorf("gallery lacks %q", want)
		}
	}
	if strings.Index(gallery, `id="team-templates"`) < strings.Index(gallery, "Họp nhìn lại") {
		t.Error("team templates come before the built-in ones")
	}
	if strings.Contains(gallery, `action="/templates/1/delete"`) {
		t.Error("another member may not delete it")
	}

	w = other.form("/pages/template", url.Values{"template": {"team-1"}, "title": {""}, "ph": {"tên"}, "val": {"<Alpha>"}})
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/a/") {
		t.Fatalf("create = %d %q %s", w.Code, loc, w.Body)
	}
	files, err := e.ps.ReadFiles(ctx, other.user, strings.TrimPrefix(loc, "/a/"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(files[0].Data); got != "<h1>Dự án &lt;Alpha&gt;</h1>" {
		t.Fatalf("index.html = %s", got)
	}

	if w := other.form("/templates/1/delete", url.Values{}); w.Code != http.StatusForbidden {
		t.Fatalf("other delete = %d", w.Code)
	}
	if !strings.Contains(owner.get("/new").Body.String(), `action="/templates/1/delete"`) {
		t.Error("the author sees no delete button")
	}
	if w := owner.form("/templates/1/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("author delete = %d", w.Code)
	}
	if strings.Contains(owner.get("/new").Body.String(), "Mẫu biên bản") {
		t.Error("deleted template still listed")
	}
}

func TestSaveTemplateDialogKeepsWorkspacePagesInTheirWorkspace(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, owner := e.login(t, "admin@example.com"), e.login(t, "owner@x.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Nhóm A")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, ws.ID, owner.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, owner.user, "Biên bản", []pages.File{{Path: "index.html", Data: []byte("<h1>x</h1>")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.MoveToWorkspace(ctx, owner.user, p.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	dlg := owner.get("/a/" + p.ID + "/save-template").Body.String()
	if strings.Contains(dlg, "Cả đội") || !strings.Contains(dlg, "Không gian Nhóm A") {
		t.Errorf("dialog for a workspace page: %s", dlg)
	}
	if w := owner.form("/a/"+p.ID+"/save-template", url.Values{"name": {"X"}, "workspace": {"0"}}); w.Code != http.StatusForbidden {
		t.Errorf("team-wide save of a workspace page = %d", w.Code)
	}
}

func TestSaveTemplateDialogTeamScopeOnlyForTheOwner(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, editor := e.login(t, "owner@x.com"), e.login(t, "editor@x.com")
	p, err := e.ps.Create(ctx, owner.user, "Biên bản", []pages.File{{Path: "index.html", Data: []byte("<h1>x</h1>")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if dlg := editor.get("/a/" + p.ID + "/save-template").Body.String(); strings.Contains(dlg, "Cả đội") {
		t.Error("editor offered team scope")
	}
	if dlg := owner.get("/a/" + p.ID + "/save-template").Body.String(); !strings.Contains(dlg, "Cả đội") {
		t.Error("owner not offered team scope")
	}
	if w := editor.form("/a/"+p.ID+"/save-template", url.Values{"name": {"X"}, "workspace": {"0"}}); w.Code != http.StatusForbidden {
		t.Errorf("editor team save = %d", w.Code)
	}
}

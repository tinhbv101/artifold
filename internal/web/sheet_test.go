package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/pages"
)

const sheetShell = `<!DOCTYPE html><link rel="stylesheet" href="_rt/sheet@1.css"><div id="sheet"></div><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script><script src="_rt/sheet-edit@1.js" defer></script><script src="_rt/sheet-extras@1.js" defer></script><script src="_rt/sheet@1.js" defer></script>`

func (c client) createSheet(title string) pages.Page {
	c.t.Helper()
	p, err := c.ps.Create(context.Background(), c.user, title, []pages.File{{Path: "index.html", Data: []byte(sheetShell)}})
	if err != nil {
		c.t.Fatal(err)
	}
	return p
}

func TestExportNeedsView(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	viewer := e.login(t, "viewer@example.com")
	stranger := e.login(t, "stranger@example.com")
	sh := owner.createSheet("Chi phí Q4")
	if err := e.ps.SetShare(context.Background(), owner.user, sh.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	board, plain := owner.createBoard("Sơ đồ"), owner.create("Báo cáo")

	if w := stranger.get("/a/" + sh.ID + "/export.xlsx"); w.Code != http.StatusNotFound {
		t.Errorf("stranger: %d, want 404", w.Code)
	}
	for _, p := range []pages.Page{board, plain} {
		if w := owner.get("/a/" + p.ID + "/export.xlsx"); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p.Title, w.Code)
		}
	}
	w := viewer.get("/a/" + sh.ID + "/export.xlsx")
	if w.Code != http.StatusOK {
		t.Fatalf("viewer: %d %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Errorf("content type %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''Chi%20ph%C3%AD%20Q4.xlsx") {
		t.Errorf("content disposition %q", cd)
	}
	if !strings.HasPrefix(w.Body.String(), "PK") {
		t.Error("body is not a zip")
	}
}

func TestSheetViewBadgeAndExportLink(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	sh, board := owner.createSheet("Chi phí"), owner.createBoard("Sơ đồ")
	body := owner.get("/a/" + sh.ID).Body.String()
	for _, want := range []string{"Bảng tính", "Tải .xlsx", `href="/a/` + sh.ID + `/export.xlsx"`} {
		if !strings.Contains(body, want) {
			t.Errorf("sheet view lacks %q", want)
		}
	}
	if body := owner.get("/a/" + board.ID).Body.String(); strings.Contains(body, "Tải .xlsx") {
		t.Error("board view offers .xlsx")
	}
	if n := strings.Count(owner.get("/").Body.String(), "Bảng tính"); n != 1 {
		t.Errorf("list: sheet badge count = %d, want 1", n)
	}
}

func TestTrashedSheetHasNoExport(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	sh := owner.createSheet("Chi phí")
	if err := e.ps.Delete(context.Background(), owner.user, sh.ID); err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/a/" + sh.ID).Body.String(); strings.Contains(body, "Tải .xlsx") {
		t.Error("trashed sheet offers .xlsx")
	}
	if w := owner.get("/a/" + sh.ID + "/export.xlsx"); w.Code != http.StatusNotFound {
		t.Errorf("trashed export: %d, want 404", w.Code)
	}
}

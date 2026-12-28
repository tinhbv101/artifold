package web

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

// testKinds adds the sheet, the design and a fake fourth live kind beside the board.
var testKinds = []live.Kind{live.Board, sheet.Kind, design.Kind, livedb.Kind, dashboard.Kind, tasks.Kind, doc.Kind, {Name: "note", Marker: "_rt/note@1.js", Label: "Ghi chú"}}

// Badge, blank thumbnail, phone layout and data-live follow the kind's registry entry.
func TestLiveKindFollowsRegistry(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	note, err := e.ps.Create(context.Background(), owner.user, "Ghi", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/note@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	owner.create("Báo cáo")
	body := owner.get("/").Body.String()
	if strings.Count(body, "Ghi chú") != 1 || strings.Contains(body, "Bảng trắng") || strings.Count(body, "peek-blank") != 1 {
		t.Error("list: note badge or blank thumbnail wrong")
	}
	body = owner.get("/a/" + note.ID).Body.String()
	for _, want := range []string{"Ghi chú", "data-live", "board-frame", "viewport-fit=cover"} {
		if !strings.Contains(body, want) {
			t.Errorf("note view lacks %q", want)
		}
	}
	if strings.Contains(body, "Bảng trắng") {
		t.Error("note view has the board badge")
	}
}

const designShell = `<!DOCTYPE html><link rel="stylesheet" href="_rt/design@1.css"><div id="design"></div><script src="_rt/live@1.js" defer></script><script src="_rt/design-edit@1.js" defer></script><script src="_rt/design-comments@1.js" defer></script><script src="_rt/design-text@1.js" defer></script><script src="_rt/design@1.js" defer></script>`

func TestDesignBadgeAndBlankThumb(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	d, err := e.ps.Create(context.Background(), owner.user, "Mẫu", []pages.File{{Path: "index.html", Data: []byte(designShell)}})
	if err != nil {
		t.Fatal(err)
	}
	owner.create("Báo cáo")
	for _, hdr := range [][]string{nil, {"HX-Request", "true"}} {
		body := owner.get("/", hdr...).Body.String()
		if strings.Count(body, "Thiết kế") != 1 || strings.Count(body, "peek-blank") != 1 {
			t.Errorf("hx=%v: design badge or blank thumbnail wrong", hdr != nil)
		}
	}
	body := owner.get("/a/" + d.ID).Body.String()
	for _, want := range []string{"Thiết kế", "data-live"} {
		if !strings.Contains(body, want) {
			t.Errorf("design view lacks %q", want)
		}
	}
	if strings.Contains(body, "Tải .xlsx") {
		t.Error("design view offers .xlsx")
	}
}

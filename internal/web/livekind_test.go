package web

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

// testKinds adds the sheet and a fake third live kind beside the board.
var testKinds = []live.Kind{live.Board, sheet.Kind, {Name: "note", Marker: "_rt/note@1.js", Label: "Ghi chú"}}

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

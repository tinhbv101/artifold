package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/live"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestFrameURLSaysWhenAVersionLosesTheBridge(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@example.com")
	files := templates.Shell(live.Board.Name, "Tài liệu", nil)
	p, err := e.ps.Create(ctx, owner.user, "Tài liệu", files)
	if err != nil {
		t.Fatal(err)
	}
	shell := func() bool {
		var out struct {
			URL   string
			Shell *bool
		}
		body := owner.get("/a/" + p.ID + "/frame-url?own=1").Body.String()
		if json.Unmarshal([]byte(body), &out) != nil || out.URL == "" || out.Shell == nil {
			t.Fatalf("frame-url = %s", body)
		}
		return *out.Shell
	}
	bridged := func() bool { return strings.Contains(owner.get("/a/"+p.ID).Body.String(), "data-ai-frame") }
	if !shell() || !bridged() {
		t.Fatal("a pure document has no bridge")
	}
	if _, err := e.ps.NewVersion(ctx, owner.user, p.ID, 1, []pages.File{{Path: "index.html", Data: append(files[0].Data, "<script>x()</script>"...)}}, nil); err != nil {
		t.Fatal(err)
	}
	if shell() || bridged() {
		t.Error("a scripted version keeps the bridge")
	}
	if body := owner.get("/a/"+p.ID+"/frame-url?embed=1", "X-Requested-With", "fetch").Body.String(); strings.Contains(body, "shell") {
		t.Errorf("an embed answers for its own page: %s", body)
	}
}

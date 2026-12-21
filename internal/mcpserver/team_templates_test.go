package mcpserver

import (
	"context"
	"strings"
	"testing"
)

func TestTeamTemplatesListAndPublish(t *testing.T) {
	e := newEnv(t)
	author, key := e.user(t, "a@example.com")
	_, otherKey := e.user(t, "b@example.com")
	cs := e.session(t, key)
	var src PublishOut
	mustCall(t, cs, "publish", map[string]any{"template": "mind-map", "title": "Sơ đồ {{chủ đề}}"}, &src)
	var b BoardReadOut
	mustCall(t, cs, "board_read", BoardReadIn{ID: src.ID}, &b)
	var w BoardWriteOut
	mustCall(t, cs, "board_write", map[string]any{"id": src.ID, "ops": []map[string]any{
		{"op": "set", "coll": "elements", "id": "z1", "data": map[string]any{"type": "shape", "x": 0, "y": 0, "text": "Chủ đề: {{chủ đề}}"}},
	}}, &w)
	tt, err := e.team.Save(context.Background(), author, src.ID, "Sơ đồ nhóm", "Mẫu chung", 0)
	if err != nil {
		t.Fatal(err)
	}

	other := e.session(t, otherKey)
	var list TemplatesOut
	mustCall(t, other, "templates", map[string]any{}, &list)
	if len(list.TeamTemplates) != 1 || list.TeamTemplates[0].Name != tt.Name || list.TeamTemplates[0].Kind != "board" ||
		strings.Join(list.TeamTemplates[0].Placeholders, ",") != "chủ đề" || list.TeamTemplates[0].CanDelete {
		t.Fatalf("team templates = %+v", list.TeamTemplates)
	}
	if list.Templates[0].Name != "retro" {
		t.Fatalf("built-ins first: %+v", list.Templates[0])
	}

	var p PublishOut
	mustCall(t, other, "publish", map[string]any{"template": tt.Name, "values": map[string]string{"chủ đề": "Tuyển dụng"}}, &p)
	var nb BoardReadOut
	mustCall(t, other, "board_read", BoardReadIn{ID: p.ID}, &nb)
	found := false
	for _, el := range nb.Elements {
		if el["id"] == "z1" && el["text"] == "Chủ đề: Tuyển dụng" {
			found = true
		}
	}
	if !found || len(nb.Elements) != len(b.Elements)+1 {
		t.Fatalf("new board has %d elements (want %d), z1 filled %v", len(nb.Elements), len(b.Elements)+1, found)
	}
	if msg := call(t, other, "publish", map[string]any{"template": tt.Name, "files": []FileIn{{Path: "index.html", Content: "<p>x</p>"}}}, nil); !strings.Contains(msg, "mẫu") {
		t.Errorf("template plus files = %q", msg)
	}
	if msg := call(t, other, "publish", map[string]any{"template": "team-999"}, nil); msg == "" {
		t.Error("unknown team template accepted")
	}
}

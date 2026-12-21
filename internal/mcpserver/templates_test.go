package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/templates"
)

func TestPublishFromTemplate(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)

	var list TemplatesOut
	mustCall(t, cs, "templates", map[string]any{}, &list)
	if len(list.Templates) != len(templates.List()) || list.Templates[0].Name != "retro" || list.Templates[0].Kind != "board" {
		t.Fatalf("templates = %+v", list.Templates)
	}

	var p PublishOut
	mustCall(t, cs, "publish", map[string]any{"template": "mind-map"}, &p)
	var b BoardReadOut
	mustCall(t, cs, "board_read", BoardReadIn{ID: p.ID}, &b)
	if p.Version != 1 || len(b.Elements) < 10 || b.Meta["title"] != "Sơ đồ tư duy" {
		t.Fatalf("publish = %+v, board has %d elements, meta %v", p, len(b.Elements), b.Meta)
	}
	var pages ListOut
	mustCall(t, cs, "list", ListIn{}, &pages)
	if len(pages.Pages) != 1 || pages.Pages[0].Title != "Sơ đồ tư duy" {
		t.Fatalf("list = %+v", pages.Pages)
	}

	var s PublishOut
	mustCall(t, cs, "publish", map[string]any{"template": "ngan-sach", "title": "Ngân sách tháng 3"}, &s)
	var sr SheetReadOut
	mustCall(t, cs, "sheet_read", SheetReadIn{ID: s.ID}, &sr)
	if sr.Title != "Ngân sách tháng 3" || sr.Tab != "Ngân sách" {
		t.Fatalf("sheet = %q %q", sr.Title, sr.Tab)
	}

	var d PublishOut
	mustCall(t, cs, "publish", map[string]any{"template": "bien-ban-hop"}, &d)
	var dr DocReadOut
	mustCall(t, cs, "doc_read", DocReadIn{ID: d.ID}, &dr)
	if dr.Title != "Biên bản họp" || !strings.HasPrefix(dr.Markdown, "# Biên bản họp\n") {
		t.Fatalf("doc = %q %q", dr.Title, dr.Markdown)
	}

	for _, args := range []map[string]any{
		{"template": "khong-co"},
		{"template": "retro", "files": []FileIn{{Path: "index.html", Content: "<p>x</p>"}}},
	} {
		if msg := call(t, cs, "publish", args, nil); !strings.Contains(msg, "mẫu") {
			t.Errorf("publish %v = %q", args, msg)
		}
	}
}

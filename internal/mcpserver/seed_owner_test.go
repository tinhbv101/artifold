package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMCP_EditorsSeedSetsNothingOwnerOnly(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "o@example.com")
	_, edKey := e.user(t, "e@example.com")
	os, es := e.session(t, oKey), e.session(t, edKey)
	for kind, c := range map[string]struct{ marker, file, seed, protected string }{
		"form":      {"form", "form.json", `{"title":"Khảo sát","public":true,"fields":[{"type":"text","label":"Tên"}]}`, `"public"`},
		"sheet":     {"sheet", "sheet.json", `[{"set":"A1","input":5},{"protect":{"range":"A1:A2"}}]`, `"protections"`},
		"dashboard": {"dashboard", "dashboard.json", `{"settings":{"public":1},"cards":[{"type":"text","x":0,"y":0,"w":3,"h":2,"title":"Tổng"}]}`, `"settings"`},
	} {
		var pub PublishOut
		mustCall(t, os, "publish", PublishIn{Title: "Trang", Files: site("<p>trang</p>")}, &pub)
		mustCall(t, os, "share", ShareIn{ID: pub.ID, Email: "e@example.com", Role: "edit"}, nil)
		files := append(site(`<script src="_rt/`+c.marker+`@1.js"></script>`), FileIn{Path: c.file, Content: c.seed})
		mustCall(t, es, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: files}, nil)
		mustCall(t, os, kind+"_read", map[string]any{"id": pub.ID}, nil)
		_, recs, err := e.live.Snapshot(context.Background(), pub.ID)
		b, _ := json.Marshal(recs)
		if err != nil || len(recs) == 0 || strings.Contains(string(b), c.protected) {
			t.Errorf("%s = %s %v (owner %d)", kind, b, err, owner.ID)
		}
	}
}

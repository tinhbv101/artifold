package live

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

type auditCall struct {
	actor          int64
	action, pageID string
	details        map[string]any
}

func TestAuditHooks(t *testing.T) {
	e := newHTTPEnv(t)
	c := context.Background()
	var calls []auditCall
	e.srv.OnAudit(func(_ context.Context, actor int64, action, pageID string, details map[string]any) {
		calls = append(calls, auditCall{actor, action, pageID, details})
	})
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":1}}]`)
	e.clock.add(time.Minute)
	e.write(t, `[{"op":"set","coll":"elements","id":"a","data":{"v":2}}]`)
	snaps := e.snapshots(t)
	if _, err := e.srv.Restore(c, e.viewer.ID, e.page.ID, snaps[0].ID); err == nil {
		t.Fatal("viewer restored")
	}
	_, err := e.srv.Restore(c, e.editor.ID, e.page.ID, snaps[0].ID)
	must(t, err)
	id, err := e.srv.LibraryAdd(c, e.editor.ID, "Hình", json.RawMessage(libShapes))
	must(t, err)
	if err := e.srv.LibraryDelete(c, e.viewer.ID, id); err == nil {
		t.Fatal("viewer deleted another's item")
	}
	must(t, e.srv.LibraryDelete(c, e.editor.ID, id))
	want := []auditCall{
		{e.editor.ID, "history_restore", e.page.ID, map[string]any{"snapshot": snaps[0].ID}},
		{e.editor.ID, "library_add", "", map[string]any{"id": id, "name": "Hình"}},
		{e.editor.ID, "library_delete", "", map[string]any{"id": id}},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls:\n%v\nwant:\n%v", calls, want)
	}
}

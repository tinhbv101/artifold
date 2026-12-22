package mcpserver

import (
	"strings"
	"testing"
)

func TestMCP_UpdateAndRestoreKeepTheDataKind(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Trang", Files: site(dashboardShell)}, &pub)
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site(dbShell)}, nil)
	dbWrite(t, cs, pub.ID, DBOp{AddRow: &DBRowIn{Title: "Một"}})
	if msg := call(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 2, Files: site(dashboardShell)}, nil); !strings.Contains(msg, "tạo trang mới") {
		t.Errorf("update to another kind = %q", msg)
	}
	if msg := call(t, cs, "restore_version", RestoreVersionIn{ID: pub.ID, Version: 1}, nil); !strings.Contains(msg, "tạo trang mới") {
		t.Errorf("restore of another kind = %q", msg)
	}
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 2, Files: site("<p>trang thường</p>")}, nil)
	if msg := call(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 3, Files: site(dashboardShell)}, nil); !strings.Contains(msg, "tạo trang mới") {
		t.Errorf("update through a plain page = %q", msg)
	}
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 3, Files: site(dbShell)}, nil)
	if rows := dbRead(t, cs, pub.ID).Rows; len(rows) == 0 {
		t.Error("the data is lost after going through a plain page")
	}
}

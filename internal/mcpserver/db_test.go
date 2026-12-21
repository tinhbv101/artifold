package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

const dbShell = `<link rel="stylesheet" href="_rt/db@1.css"><script src="_rt/live@1.js" defer></script><script src="_rt/sheet-engine@1.js" defer></script>` +
	`<script src="_rt/doc-edit@1.js" defer></script><script src="_rt/db-edit@1.js" defer></script><script src="_rt/db-body@1.js" defer></script><script src="_rt/db-ui@1.js" defer></script><script src="_rt/db@1.js" defer></script><div id="db"></div>`

func dbRead(t *testing.T, cs *mcp.ClientSession, id string) DBReadOut {
	t.Helper()
	var out DBReadOut
	mustCall(t, cs, "db_read", DBReadIn{ID: id, Body: true}, &out)
	return out
}

func dbWrite(t *testing.T, cs *mcp.ClientSession, id string, ops ...DBOp) DBWriteOut {
	t.Helper()
	var out DBWriteOut
	mustCall(t, cs, "db_write", DBWriteIn{ID: id, Ops: ops}, &out)
	return out
}

func TestDBReadWrite(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	e.user(t, "stranger@example.com")
	os, vs := e.session(t, oKey), e.session(t, vKey)
	var projects, tasks PublishOut
	mustCall(t, os, "publish", PublishIn{Title: "Dự án", Files: append(site(dbShell),
		FileIn{Path: "db.json", Content: `{"props":[{"name":"Chi phí","type":"number"}],"rows":[{"title":"Web","values":{"Chi phí":10}},{"title":"App","values":{"Chi phí":5}}]}`})}, &projects)
	mustCall(t, os, "publish", PublishIn{Title: "Việc", Files: site(dbShell)}, &tasks)
	if err := e.pages.SetShare(context.Background(), owner, tasks.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}

	out := dbWrite(t, os, tasks.ID,
		DBOp{AddProp: &DBPropIn{Name: "Trạng thái", Type: "select", Options: []string{"Mới", "Xong"}}},
		DBOp{AddProp: &DBPropIn{Name: "Người", Type: "person"}},
		DBOp{AddProp: &DBPropIn{Name: "Dự án", Type: "relation", Target: projects.ID}},
		DBOp{AddProp: &DBPropIn{Name: "Tổng chi", Type: "rollup", Rollup: &DBRollupIn{Relation: "Dự án", Prop: "Chi phí", Fn: "sum"}}},
		DBOp{AddRow: &DBRowIn{Title: "Viết báo cáo", Values: map[string]any{"Trạng thái": "Xong", "Người": []string{"viewer@example.com"}, "Dự án": []string{"Web", "App"}},
			Body: "# Ghi chú\n\nXem **kỹ**"}},
	)
	if len(out.IDs) != 5 {
		t.Fatalf("ids = %v", out.IDs)
	}
	row := out.IDs[4]
	rd := dbRead(t, os, tasks.ID)
	if len(rd.Props) != 4 || len(rd.Rows) != 1 || len(rd.Views) != 1 {
		t.Fatalf("read = %+v", rd)
	}
	r := rd.Rows[0]
	if r.ID != row || r.Title != "Viết báo cáo" || r.Values["Trạng thái"] != "Xong" || r.Values["Người"] != memberName(rd.Members, "viewer@example.com") ||
		r.Values["Dự án"] != "Web, App" || r.Values["Tổng chi"] != "15" || !strings.Contains(r.Body, "# Ghi chú") || !strings.Contains(r.Body, "**kỹ**") {
		t.Fatalf("row = %+v", r)
	}
	if v := dbRead(t, vs, tasks.ID).Rows[0].Values; v["Dự án"] != "Không có quyền" || v["Tổng chi"] != "Không có quyền" {
		t.Fatalf("viewer values = %v", v)
	}

	dbWrite(t, os, tasks.ID, DBOp{UpdateRow: &DBRowUpdate{ID: row, Values: map[string]any{"Trạng thái": "", "Dự án": []string{"Web"}}, Body: ptr("Mới")}})
	r = dbRead(t, os, tasks.ID).Rows[0]
	if r.Values["Trạng thái"] != "" || r.Values["Tổng chi"] != "10" || strings.TrimSpace(r.Body) != "Mới" {
		t.Fatalf("updated row = %+v", r)
	}

	for name, op := range map[string]DBOp{
		"stranger person": {AddRow: &DBRowIn{Title: "x", Values: map[string]any{"Người": []string{"stranger@example.com"}}}},
		"unknown prop":    {AddRow: &DBRowIn{Title: "x", Values: map[string]any{"Không có": 1}}},
		"rollup value":    {AddRow: &DBRowIn{Title: "x", Values: map[string]any{"Tổng chi": 1}}},
		"bad target":      {AddProp: &DBPropIn{Name: "Khác", Type: "relation", Target: "0f8fad5b-d9cb-469f-a165-70867728950e"}},
	} {
		if msg := call(t, os, "db_write", DBWriteIn{ID: tasks.ID, Ops: []DBOp{op}}, nil); msg == "" {
			t.Errorf("%s: no error", name)
		}
	}
	if msg := call(t, vs, "db_write", DBWriteIn{ID: tasks.ID, Ops: []DBOp{{DeleteRow: row}}}, nil); msg == "" {
		t.Error("viewer wrote")
	}
	dbWrite(t, os, tasks.ID, DBOp{DeleteRow: row})
	if rd := dbRead(t, os, tasks.ID); len(rd.Rows) != 0 {
		t.Fatalf("rows after delete = %+v", rd.Rows)
	}
}

func memberName(ms []TaskMember, email string) string {
	for _, m := range ms {
		if m.Email == email {
			return m.Name
		}
	}
	return ""
}

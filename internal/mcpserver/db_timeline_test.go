package mcpserver

import (
	"strings"
	"testing"
)

func TestDBWriteTimelineViewAndSelfDependencies(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Lộ trình", Files: site(dbShell)}, &pub)
	out := dbWrite(t, cs, pub.ID,
		DBOp{AddProp: &DBPropIn{Name: "Bắt đầu", Type: "date"}},
		DBOp{AddProp: &DBPropIn{Name: "Kết thúc", Type: "date"}},
		DBOp{AddProp: &DBPropIn{Name: "Chờ", Type: "relation", Target: pub.ID}},
		DBOp{AddRow: &DBRowIn{Title: "Thiết kế", Values: map[string]any{"Bắt đầu": "2026-12-01", "Kết thúc": "2026-12-05"}}},
		DBOp{AddRow: &DBRowIn{Title: "Làm", Values: map[string]any{"Bắt đầu": "2026-12-06", "Kết thúc": "2026-12-12", "Chờ": []string{"Thiết kế"}}}},
		DBOp{AddView: &DBViewIn{Name: "Tiến độ", Type: "timeline", Date: "Bắt đầu", End: "Kết thúc", Deps: "Chờ"}},
	)
	start, end, deps, design, build, view := out.IDs[0], out.IDs[1], out.IDs[2], out.IDs[3], out.IDs[4], out.IDs[5]
	rd := dbRead(t, cs, pub.ID)
	var got DBViewOut
	for _, v := range rd.Views {
		if v.ID == view {
			got = v
		}
	}
	if got.Type != "timeline" || got.Date != start || got.End != end || got.Deps != deps {
		t.Fatalf("view = %+v (views %+v)", got, rd.Views)
	}
	for _, r := range rd.Rows {
		if r.ID == build && r.Values["Chờ"] != "Thiết kế" {
			t.Fatalf("build row = %+v", r)
		}
	}
	if msg := call(t, cs, "db_write", DBWriteIn{ID: pub.ID, Ops: []DBOp{{UpdateRow: &DBRowUpdate{ID: design, Values: map[string]any{"Chờ": []string{build}}}}}}, nil); !strings.Contains(msg, "vòng lặp") {
		t.Fatalf("a dependency cycle = %q", msg)
	}
	dbWrite(t, cs, pub.ID, DBOp{UpdateView: &DBViewUpdate{ID: view, End: ptr("")}}, DBOp{UpdateRow: &DBRowUpdate{ID: design, Values: map[string]any{"Kết thúc": "2026-12-04"}}})
	for _, v := range dbRead(t, cs, pub.ID).Views {
		if v.ID == view && v.End != "" {
			t.Fatalf("end not cleared: %+v", v)
		}
	}
	if msg := call(t, cs, "db_write", DBWriteIn{ID: pub.ID, Ops: []DBOp{{AddView: &DBViewIn{Name: "X", Type: "timeline", Deps: "Bắt đầu"}}}}, nil); msg == "" {
		t.Fatal("a date property accepted as dependencies")
	}
}

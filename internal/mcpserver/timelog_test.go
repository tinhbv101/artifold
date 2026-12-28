package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/timelog"
)

func TestMCP_TimeLog(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, keyA := e.user(t, "a@example.com")
	editor, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	p, err := e.pages.Create(ctx, owner, "Bảng", templates.Shell(tasks.Kind.Name, "Bảng", []byte(`{"columns":[{"title":"Cần làm"}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.pages.SetShare(ctx, owner, p.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.boards.Update(ctx, owner.ID, p.ID, tasks.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "cards", ID: "k", Data: []byte(`{"column":"col1","at":"a0","title":"Việc"}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	hours, day, note := 1.5, "2026-01-05", "bí mật"
	var out TimeLogWriteOut
	mustCall(t, b, "time_log_write", TimeLogWriteIn{Action: "add", Body: timelog.Body{PageID: p.ID, CardID: "k", Hours: &hours, Day: &day, Note: &note}}, &out)
	if out.Entry == nil || out.Entry.Hours != 1.5 || out.Entry.CardTitle != "Việc" {
		t.Fatalf("added = %+v", out)
	}
	id := out.Entry.ID
	var own TimeLogOut
	mustCall(t, b, "time_log", TimeLogIn{Week: day}, &own)
	if own.Own == nil || own.Board != nil || own.Own.Total != 1.5 || len(own.Own.Entries) != 1 {
		t.Errorf("own = %+v", own)
	}
	own = TimeLogOut{}
	mustCall(t, a, "time_log", TimeLogIn{Week: day, PageID: p.ID}, &own)
	if own.Board == nil || own.Own != nil || own.Board.Total != 1.5 || own.Board.People[0].Entries[0].Note != note {
		t.Errorf("the owner's view = %+v", own)
	}
	if msg := call(t, b, "time_log", TimeLogIn{Week: day, PageID: p.ID}, nil); !strings.Contains(msg, "not found") {
		t.Errorf("an editor reads the board: %q", msg)
	}
	for _, in := range []TimeLogWriteIn{{Action: "delete", ID: id}, {Action: "change", ID: id, Body: timelog.Body{Hours: &hours}}} {
		if msg := call(t, a, "time_log_write", in, nil); !strings.Contains(msg, "not found") || strings.Contains(msg, note) {
			t.Errorf("the owner writes %+v: %q", in, msg)
		}
	}
	for _, in := range []TimeLogWriteIn{{}, {Action: "x"}, {Action: "change"}, {Action: "delete"}, {Action: "stop"}, {Action: "discard"}, {Action: "add"}} {
		if msg := call(t, b, "time_log_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	out = TimeLogWriteOut{}
	mustCall(t, b, "time_log_write", TimeLogWriteIn{Action: "start", Body: timelog.Body{PageID: p.ID, CardID: "k"}}, &out)
	if out.Clock == nil || !out.Clock.NeedsHours {
		t.Fatalf("started = %+v", out)
	}
	clock := out.Clock.ID
	out = TimeLogWriteOut{}
	mustCall(t, b, "time_log_write", TimeLogWriteIn{Action: "stop", Body: timelog.Body{Hours: &hours}}, &out)
	if out.Entry == nil || out.Entry.ID != clock {
		t.Errorf("stopped = %+v", out)
	}
	three := 3.0
	if msg := call(t, b, "time_log_write", TimeLogWriteIn{Action: "stop", ID: clock, Body: timelog.Body{Hours: &three}}, nil); !strings.Contains(msg, "1.5") {
		t.Errorf("stopped again with other hours: %q", msg)
	}
	boss, keyC := e.user(t, "boss@example.com")
	boss.IsAdmin = true
	req := pages.HandoverRequest{From: owner.ID, To: boss.Email, Keep: pages.RoleEdit}
	plan, err := e.pages.PlanHandover(ctx, boss, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Confirm = plan.Hash
	if _, err := e.pages.HandOver(ctx, boss, req); err != nil {
		t.Fatal(err)
	}
	own = TimeLogOut{}
	mustCall(t, e.session(t, keyC), "time_log", TimeLogIn{Week: day, PageID: p.ID}, &own)
	if own.Board == nil || own.Board.Total != 0 || len(own.Board.People) != 0 {
		t.Errorf("an administrator who took the board = %+v", own.Board)
	}
	mustCall(t, b, "time_log_write", TimeLogWriteIn{Action: "delete", ID: id}, &TimeLogWriteOut{})
	read := e.session(t, e.scopedKey(t, "b@example.com", apikey.ScopeRead))
	mustCall(t, read, "time_log", TimeLogIn{}, &TimeLogOut{})
	if msg := call(t, read, "time_log_write", TimeLogWriteIn{Action: "delete", ID: clock}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key writes: %q", msg)
	}
}

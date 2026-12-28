package mcpserver

import (
	"strings"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/timeoff"
)

func TestMCP_TimeOff(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var out timeoff.Listing
	mustCall(t, a, "time_off_write", TimeOffWriteIn{Body: timeoff.Body{From: "2090-01-04", To: "2090-01-05", Part: "afternoon"}}, &out)
	if len(out.Items) != 1 || out.Items[0].Part != "afternoon" || out.Items[0].Email != "a@example.com" {
		t.Fatalf("added = %+v", out)
	}
	id := out.Items[0].ID
	out = timeoff.Listing{}
	mustCall(t, b, "time_off", TimeOffIn{From: "2090-01-01"}, &out)
	if len(out.Items) != 1 || out.Items[0].CanEdit {
		t.Errorf("another member reads %+v", out)
	}
	for _, in := range []TimeOffWriteIn{{ID: id, Delete: true}, {ID: id, Body: timeoff.Body{To: "2090-01-04"}}, {Body: timeoff.Body{Person: "a@example.com", From: "2090-01-04", To: "2090-01-04"}},
		{Holiday: "Lễ", Body: timeoff.Body{From: "2090-01-04", To: "2090-01-04"}}, {Holiday: "Lễ", ID: 1, Delete: true}} {
		if msg := call(t, b, "time_off_write", in, nil); !strings.Contains(msg, "administrator") {
			t.Errorf("another member writes %+v: %q", in, msg)
		}
	}
	for _, in := range []TimeOffWriteIn{{Delete: true}, {}, {ID: 99, Delete: true}, {ID: id, Delete: true, Body: timeoff.Body{To: "2090-01-04"}}, {Holiday: "Lễ", ID: 1, Body: timeoff.Body{To: "2090-01-04"}}} {
		if msg := call(t, a, "time_off_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	_, keyAdmin := e.user(t, "admin@example.com")
	admin := e.session(t, keyAdmin)
	mustCall(t, admin, "time_off_write", TimeOffWriteIn{Holiday: "Lễ", Body: timeoff.Body{From: "2090-01-07", To: "2090-01-07"}}, &timeoff.Listing{})
	out = timeoff.Listing{}
	mustCall(t, b, "time_off", TimeOffIn{From: "2090-01-07"}, &out)
	if len(out.Items) != 0 || len(out.Holidays) != 1 {
		t.Fatalf("holidays = %+v", out)
	}
	mustCall(t, admin, "time_off_write", TimeOffWriteIn{Holiday: "Lễ", ID: out.Holidays[0].ID, Delete: true}, &timeoff.Listing{})
	mustCall(t, admin, "time_off_write", TimeOffWriteIn{ID: id, Delete: true}, &timeoff.Listing{})
	var notes struct{ Items []struct{ Kind, Ref string } }
	mustCall(t, a, "notifications", struct{}{}, &notes)
	if len(notes.Items) != 1 || !strings.Contains(notes.Items[0].Ref, "ngày vắng") {
		t.Errorf("notifications = %+v", notes)
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "time_off", TimeOffIn{}, &timeoff.Listing{})
	if msg := call(t, read, "time_off_write", TimeOffWriteIn{ID: id, Delete: true}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key writes: %q", msg)
	}
}
